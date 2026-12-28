// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"syscall"

	"github.com/alecthomas/kingpin/v2"
	"k8s.io/utils/ptr"

	"github.com/sustainable-computing-io/kepler/config"
	"github.com/sustainable-computing-io/kepler/internal/containerruntime"
	"github.com/sustainable-computing-io/kepler/internal/device"
	"github.com/sustainable-computing-io/kepler/internal/device/gpu"
	"github.com/sustainable-computing-io/kepler/internal/device/gpu/nvidia"
	"github.com/sustainable-computing-io/kepler/internal/device/gpu/nvidia/fakeworkload"
	"github.com/sustainable-computing-io/kepler/internal/exporter/prometheus"
	"github.com/sustainable-computing-io/kepler/internal/exporter/stdout"
	"github.com/sustainable-computing-io/kepler/internal/k8s/pod"
	"github.com/sustainable-computing-io/kepler/internal/logger"
	"github.com/sustainable-computing-io/kepler/internal/monitor"
	"github.com/sustainable-computing-io/kepler/internal/platform/redfish"
	"github.com/sustainable-computing-io/kepler/internal/resource"
	"github.com/sustainable-computing-io/kepler/internal/server"
	"github.com/sustainable-computing-io/kepler/internal/service"
	"github.com/sustainable-computing-io/kepler/internal/version"
)

const (
	fakeGPUIdlePower            = 40 * device.Watt
	fakeGPULoadPower            = 225 * device.Watt
	keplerFakeGPUWorkloadDirEnv = "KEPLER_FAKE_GPU_WORKLOAD_DIR"
)

func main() {
	// parse args and config and exit with error if there is an error
	cfg, err := parseArgsAndConfig()
	if err != nil {
		os.Exit(1)
	}

	// Configure logger - use stderr if stdout exporter is enabled to prevent output interleaving
	logOut := os.Stdout
	if *cfg.Exporter.Stdout.Enabled {
		logOut = os.Stderr
	}
	logger := logger.New(cfg.Log.Level, cfg.Log.Format, logOut)

	logVersionInfo(logger)
	printConfigInfo(logger, cfg)

	cfg.ApplyCpuMeterDeprecations(logger)
	cfg.LogUnknownFields(logger)

	services, err := createServices(logger, cfg)
	if err != nil {
		logger.Error("failed to create services", "error", err)
		os.Exit(1)
	}

	sh := service.NewSignalHandler(syscall.SIGINT, syscall.SIGTERM)
	services = append(services, sh)

	if err = service.Init(logger, services); err != nil {
		logger.Error("failed to initialize services", "error", err)
		os.Exit(1)
	}

	logger.Info("Starting Kepler")

	if err := service.Run(context.Background(), logger, services); err != nil {
		logger.Error("Kepler terminated with an error", "error", err)
		os.Exit(1)
	}
	logger.Info("Graceful shutdown completed")
}

func logVersionInfo(logger *slog.Logger) {
	v := version.Info()
	logger.Info("Kepler version information",
		"version", v.Version,
		"buildTime", v.BuildTime,
		"gitBranch", v.GitBranch,
		"gitCommit", v.GitCommit,
		"goVersion", v.GoVersion,
		"goOS", v.GoOS,
		"goArch", v.GoArch,
	)
}

func parseArgsAndConfig() (*config.Config, error) {
	const appName = "kepler"
	app := kingpin.New(appName, "Power consumption monitoring exporter for Prometheus.")

	configFile := app.Flag("config.file", "Path to YAML configuration file").String()
	updateConfig := config.RegisterFlags(app)
	kingpin.MustParse(app.Parse(os.Args[1:]))

	logger := logger.New("info", "text", os.Stdout)
	cfg := config.DefaultConfig()
	if *configFile != "" {
		logger.Info("Loading configuration file", "path", *configFile)
		loadedCfg, err := config.FromFile(*configFile)
		if err != nil {
			logger.Error("Error loading config file", "error", err.Error())
			return nil, err
		}
		// Replace default config with loaded config
		cfg = loadedCfg
		logger.Info("Completed loading of configuration file", "path", *configFile)
	}

	// Apply command line flags (these override config file settings)
	if err := updateConfig(cfg); err != nil {
		logger.Error("Error applying command line flags", "error", err.Error())
		return nil, err
	}

	return cfg, nil
}

func printConfigInfo(logger *slog.Logger, cfg *config.Config) {
	if !logger.Enabled(context.Background(), slog.LevelInfo) || cfg.Log.Format == "json" {
		return
	}

	fmt.Printf(`
Configuration
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
%s
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
`, cfg)
}

func createServices(logger *slog.Logger, cfg *config.Config) ([]service.Service, error) {
	logger.Debug("Creating all services")
	cpuPowerMeter, err := device.CreateCPUMeter(logger, cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create CPU power meter: %w", err)
	}

	// GPU meters are optional - returns empty slice if not available
	gpuMeters := createGPUMeters(logger, cfg)

	// Inject configured idle power into GPU meters that support it
	if cfg.Experimental != nil && cfg.Experimental.GPU.IdlePower > 0 {
		for _, m := range gpuMeters {
			if c, ok := m.(gpu.IdlePowerConfigurable); ok {
				c.SetIdlePower(cfg.Experimental.GPU.IdlePower)
				logger.Info("configured GPU idle power",
					"watts", cfg.Experimental.GPU.IdlePower)
			}
		}
	}

	// Inject configured DCGM endpoint for MIG power attribution
	if cfg.Experimental != nil && cfg.Experimental.GPU.DCGMEndpoint != "" {
		for _, m := range gpuMeters {
			if c, ok := m.(gpu.DCGMEndpointConfigurable); ok {
				c.SetDCGMEndpoint(cfg.Experimental.GPU.DCGMEndpoint)
			}
		}
	}

	// Inject configured DCGM metrics cache TTL for MIG power attribution
	if cfg.Experimental != nil && cfg.Experimental.GPU.MetricsCacheTTL != nil {
		for _, m := range gpuMeters {
			if c, ok := m.(gpu.DCGMMetricsCacheTTLConfigurable); ok {
				c.SetDCGMMetricsCacheTTL(*cfg.Experimental.GPU.MetricsCacheTTL)
			}
		}
	}

	var services []service.Service

	var podInformer pod.Informer
	if *cfg.Kube.Enabled {
		podInformer = createPodInformer(cfg, logger)
		services = append(services, podInformer)
	}
	resourceOpts := []resource.OptionFn{
		resource.WithLogger(logger),
		resource.WithProcFSPath(cfg.Host.ProcFS),
		resource.WithPodInformer(podInformer),
	}
	if ptr.Deref(cfg.Container.Runtime.Enabled, false) {
		resolver, err := containerruntime.NewDockerResolver(cfg.Container.Runtime.Endpoint,
			containerruntime.WithLogger(logger))
		if err != nil {
			return nil, fmt.Errorf("failed to create container runtime resolver: %w", err)
		}
		services = append(services, resolver)
		resourceOpts = append(resourceOpts, resource.WithContainerNameResolver(resolver))
	}
	if podInformer != nil && cfg.Kube.PodName != "" {
		// "/" only means kepler's own cgroup in a private cgroup namespace; in the host
		// namespace it is the host root cgroup, and its processes are not kepler's
		if private, err := resource.InPrivateCgroupNamespace(resource.SelfCgroupFile); err != nil {
			logger.Warn("Not attributing kepler's own processes to its container", "error", err)
		} else if !private {
			logger.Info("Kepler runs in the host cgroup namespace, its processes are attributed through their cgroup path")
		} else {
			resourceOpts = append(resourceOpts, resource.WithSelfContainer(resource.SelfContainer{
				Namespace:     cfg.Kube.PodNamespace,
				PodName:       cfg.Kube.PodName,
				ContainerName: cfg.Kube.ContainerName,
			}))
		}
	}
	resourceInformer, err := resource.NewInformer(resourceOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource informer: %w", err)
	}

	// Build monitor options
	pmOpts := []monitor.OptionFn{
		monitor.WithLogger(logger),
		monitor.WithResourceInformer(resourceInformer),
		monitor.WithInterval(cfg.Monitor.Interval),
		monitor.WithMaxStaleness(cfg.Monitor.Staleness),
		monitor.WithMaxTerminated(cfg.Monitor.MaxTerminated),
		monitor.WithMinTerminatedEnergyThreshold(monitor.Energy(cfg.Monitor.MinTerminatedEnergyThreshold) * monitor.Joule),
	}
	if len(gpuMeters) > 0 {
		pmOpts = append(pmOpts, monitor.WithGPUPowerMeters(gpuMeters))
	}

	pm := monitor.NewPowerMonitor(cpuPowerMeter, pmOpts...)

	// Create Redfish service if enabled (experimental feature)

	apiServer := server.NewAPIServer(
		server.WithLogger(logger),
		server.WithListenAddress(cfg.Web.ListenAddresses),
		server.WithWebConfig(cfg.Web.Config),
	)

	services = append(services,
		resourceInformer,
		cpuPowerMeter,
		apiServer,
		pm,
	)

	// Add GPU meters to services for lifecycle management (Init/Shutdown)
	for _, m := range gpuMeters {
		services = append(services, m)
	}

	// Add Redfish service if enabled
	var redfishService *redfish.Service
	if cfg.IsFeatureEnabled(config.ExperimentalRedfishFeature) {
		rs, err := createRedfishService(logger, cfg)
		if err != nil {
			logger.Warn("Redfish service unavailable, continuing without platform power monitoring",
				"error", err)
		} else {
			services = append(services, rs)
			redfishService = rs
		}
	}

	// Add Prometheus exporter if enabled
	if cfg.IsFeatureEnabled(config.PrometheusFeature) {
		promExporter, err := createPrometheusExporter(logger, cfg, apiServer, pm, redfishService)
		if err != nil {
			return nil, fmt.Errorf("failed to create Prometheus exporter: %w", err)
		}
		services = append(services, promExporter)
	}

	// Add pprof if enabled
	if cfg.IsFeatureEnabled(config.PprofFeature) {
		pprof := server.NewPprof(apiServer)
		services = append(services, pprof)
	}

	// Add stdout exporter if enabled
	if cfg.IsFeatureEnabled(config.StdoutFeature) {
		stdoutExporter := stdout.NewExporter(pm,
			stdout.WithLogger(logger),
			stdout.WithInterval(cfg.Exporter.Stdout.Interval),
		)
		services = append(services, stdoutExporter)
	}

	// created last so that it observes every other service
	services = append(services, server.NewProbe(logger, apiServer, services))

	return services, nil
}

func createPodInformer(cfg *config.Config, logger *slog.Logger) pod.Informer {
	if cfg.Kube.PodInformer.Mode == config.PodInformerModeAPIServer {
		logger.Info("using API server pod informer")
		return pod.NewInformer(
			pod.WithLogger(logger),
			pod.WithKubeConfig(cfg.Kube.Config),
			pod.WithNodeName(cfg.Kube.Node),
		)
	}

	// Default: kubelet-based informer
	logger.Info("using kubelet pod informer",
		"pollInterval", cfg.Kube.PodInformer.PollInterval)
	return pod.NewKubeletInformer(
		pod.WithLogger(logger),
		pod.WithNodeName(cfg.Kube.Node),
		pod.WithKubeConfig(cfg.Kube.Config),
		pod.WithPollInterval(cfg.Kube.PodInformer.PollInterval),
	)
}

func createRedfishService(logger *slog.Logger, cfg *config.Config) (*redfish.Service, error) {
	return redfish.NewService(cfg.Experimental.Platform.Redfish, logger, redfish.WithStaleness(cfg.Monitor.Staleness))
}

func createPrometheusExporter(
	logger *slog.Logger, cfg *config.Config,
	apiServer *server.APIServer, pm *monitor.PowerMonitor,
	rs *redfish.Service,
) (*prometheus.Exporter, error) {
	logger.Debug("Creating Prometheus exporter")

	// Use metrics level from configuration (already parsed)
	metricsLevel := cfg.Exporter.Prometheus.MetricsLevel

	var collectorOpts []prometheus.OptionFn
	collectorOpts = append(collectorOpts,
		prometheus.WithLogger(logger),
		prometheus.WithProcFSPath(cfg.Host.ProcFS),
		prometheus.WithNodeName(cfg.Kube.Node),
		prometheus.WithMetricsLevel(metricsLevel),
	)

	// Add platform data provider if Redfish service is available
	if rs != nil {
		collectorOpts = append(collectorOpts, prometheus.WithPlatformDataProvider(rs))
	}

	collectors, err := prometheus.CreateCollectors(pm, collectorOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create Prometheus collectors: %w", err)
	}

	debugCollectors := cfg.Exporter.Prometheus.DebugCollectors

	promExporter := prometheus.NewExporter(
		pm,
		apiServer,
		prometheus.WithLogger(logger),
		prometheus.WithCollectors(collectors),
		prometheus.WithDebugCollectors(debugCollectors),
	)

	return promExporter, nil
}

// createGPUMeters discovers and initializes GPU power meters for all vendors.
// Uses the registry pattern to support multiple GPU vendors (NVIDIA, AMD, Intel).
// Returns empty slice if GPU is not enabled or no GPUs are available (soft-fail).
func createGPUMeters(logger *slog.Logger, cfg *config.Config) []gpu.GPUPowerMeter {
	if fake := cfg.Dev.FakeGPUMeter; ptr.Deref(fake.Enabled, false) {
		return createFakeGPUMeter(logger, fake.DeviceCount, fake.SharingMode, cfg.Host.ProcFS)
	}

	if !cfg.IsFeatureEnabled(config.ExperimentalGPUFeature) {
		return nil
	}

	// DiscoverAll probes all registered GPU backends and returns initialized meters
	meters := gpu.DiscoverAll(logger)
	if len(meters) == 0 {
		logger.Info("no GPUs discovered on this node")
		return nil
	}

	// Log all discovered GPUs
	for _, m := range meters {
		logger.Info("GPU discovered",
			"vendor", m.Vendor(),
			"devices", len(m.Devices()))
	}

	return meters
}

// createFakeGPUMeter creates a GPU meter backed by FakeNVMLBackend for
// development and testing. Not for production use.
func createFakeGPUMeter(logger *slog.Logger, deviceCount int, sharingMode, procfsPath string) []gpu.GPUPowerMeter {
	if deviceCount <= 0 {
		logger.Error("invalid fake GPU device count", "deviceCount", deviceCount)
		return nil
	}

	var mode nvidia.ComputeMode
	switch sharingMode {
	case "exclusive":
		mode = nvidia.ComputeModeExclusiveProcess
	case "time-slicing":
		mode = nvidia.ComputeModeDefault
	default:
		logger.Error("invalid fake GPU sharing mode", "sharingMode", sharingMode)
		return nil
	}

	logger.Warn("using FAKE NVML backend (dev/testing mode)",
		"deviceCount", deviceCount,
		"sharingMode", sharingMode)

	devices := make([]*nvidia.FakeNVMLDevice, deviceCount)
	for i := range devices {
		devices[i] = &nvidia.FakeNVMLDevice{
			Idx:         i,
			DeviceUUID:  fmt.Sprintf("FAKE-GPU-%04d", i),
			DeviceName:  "Fake NVIDIA GPU",
			DevicePower: fakeGPUIdlePower,
			IdlePower:   fakeGPUIdlePower,
			LoadPower:   fakeGPULoadPower,
			Mode:        mode,
		}
	}
	devices[0].UtilizationTemplate = []gpu.ProcessUtilization{
		{ComputeUtil: 80},
		{ComputeUtil: 20},
	}
	finder, err := fakeworkload.New(procfsPath, os.Getenv(keplerFakeGPUWorkloadDirEnv))
	if err != nil {
		logger.Error("failed to create fake GPU process finder", "procfs", procfsPath, "error", err)
	} else {
		devices[0].PIDSource = finder
	}

	backend := nvidia.NewFakeNVMLBackend(devices...)
	collector, err := nvidia.NewGPUPowerCollector(logger, nvidia.WithNVMLBackend(backend))
	if err != nil {
		logger.Error("failed to create GPU collector with fake backend", "error", err)
		return nil
	}

	// Init must be called before returning, matching the real path (gpu.Discover
	// calls Init before returning the meter). This ensures Devices() is populated
	// when the monitor logs GPU meter info during its own Init.
	if err := collector.Init(); err != nil {
		logger.Error("failed to initialize fake GPU collector", "error", err)
		return nil
	}

	return []gpu.GPUPowerMeter{collector}
}
