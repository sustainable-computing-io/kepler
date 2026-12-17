// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alecthomas/kingpin/v2"
	"gopkg.in/yaml.v3"

	"k8s.io/utils/ptr"
)

// Feature represents an experimental feature identifier
type Feature string

const (
	// ExperimentalHwmonFeature represents the hwmon power monitoring feature
	ExperimentalHwmonFeature Feature = "hwmon"

	// ExperimentalRedfishFeature represents the Redfish BMC power monitoring feature
	ExperimentalRedfishFeature Feature = "redfish"

	// PrometheusFeature represents the Prometheus exporter feature
	PrometheusFeature Feature = "prometheus"

	// StdoutFeature represents the stdout exporter feature
	StdoutFeature Feature = "stdout"

	// PprofFeature represents the pprof debug endpoints feature
	PprofFeature Feature = "pprof"

	// ExperimentalGPUFeature represents GPU power monitoring (experimental)
	ExperimentalGPUFeature Feature = "gpu"
)

// Config represents the complete application configuration
type (
	Log struct {
		Level  string `yaml:"level"`
		Format string `yaml:"format"`
	}
	Host struct {
		SysFS  string `yaml:"sysfs"`
		ProcFS string `yaml:"procfs"`
	}

	// Cpu configuration controls how CPU power meters are selected.
	// PreferredMeters lists backends in preference order. The first backend
	// that initializes successfully and reports zones is used.
	Cpu struct {
		PreferredMeters []string `yaml:"preferredMeters"`
	}

	// Rapl configuration
	Rapl struct {
		Zones []string `yaml:"zones"`
	}

	// ChipPairingRule defines how voltage and current sensors should be paired for a specific chip.
	// This allows users to override hardcoded chip rules or add new chips via configuration.
	ChipPairingRule struct {
		// Name is the chip driver name (from hwmon "name" file), e.g., "ina3221", "ltc2945"
		Name string `yaml:"name"`
		// Pairings maps voltage sensor index to current sensor index for explicit pairings
		// Key: voltage sensor index (in{N}), Value: current sensor index (curr{N})
		// Example: {1: 1, 2: 2} means in1↔curr1 and in2↔curr2
		Pairings map[int]int `yaml:"pairings,omitempty"`
		// SkipVoltages lists voltage indices to skip (shunt voltages, aux inputs, etc.)
		SkipVoltages []int `yaml:"skipVoltages,omitempty"`
		// SkipCurrents lists current indices to skip (current-only channels, per-phase, etc.)
		SkipCurrents []int `yaml:"skipCurrents,omitempty"`
		// UseSameIndex indicates this chip uses same-index pairing (in{N} ↔ curr{N})
		// If true, Pairings map is ignored and same-index matching is used
		UseSameIndex bool `yaml:"useSameIndex,omitempty"`
	}

	// Hwmon configuration (Set in Experimental)
	Hwmon struct {
		ForceEnabled *bool    `yaml:"forceEnabled"` // Force hwmon as the power meter, skipping RAPL auto-detection
		Zones        []string `yaml:"zones"`
		// ChipRules allows users to override or add chip pairing rules via configuration.
		// Rules defined here take precedence over hardcoded defaults.
		ChipRules []ChipPairingRule `yaml:"chipRules,omitempty"`
	}

	// Development mode settings; disabled by default
	Dev struct {
		FakeCpuMeter struct {
			Enabled *bool    `yaml:"enabled"`
			Zones   []string `yaml:"zones"`
		} `yaml:"fake-cpu-meter"`
		FakeGPUMeter struct {
			Enabled     *bool  `yaml:"enabled"`
			DeviceCount int    `yaml:"deviceCount"` // number of fake GPUs (default: 1)
			SharingMode string `yaml:"sharingMode"` // "exclusive" or "time-slicing" (default: "time-slicing")
		} `yaml:"fake-gpu-meter"`
	}
	Web struct {
		Config          string   `yaml:"configFile"`
		ListenAddresses []string `yaml:"listenAddresses"`
	}

	Monitor struct {
		Interval  time.Duration `yaml:"interval"`  // Interval for monitoring resources
		Staleness time.Duration `yaml:"staleness"` // Time after which calculated values are considered stale

		// MaxTerminated controls terminated workload tracking behavior:
		// <0: Any negative value indicates to track unlimited terminated workloads (no capacity limit)
		// =0: Disable terminated workload tracking completely
		// >0: Track top N terminated workloads by energy consumption
		MaxTerminated int `yaml:"maxTerminated"`

		// MinTerminatedEnergyThreshold sets the minimum energy consumption threshold for terminated workloads
		// Only terminated workloads with energy consumption above this threshold will be tracked
		// Value is in joules (e.g., 10 = 10 joules)
		// TODO: Add support for parsing energy units like "10J", "500mJ", "2kJ"
		MinTerminatedEnergyThreshold int64 `yaml:"minTerminatedEnergyThreshold"`
	}

	// Exporter configuration
	StdoutExporter struct {
		Enabled  *bool         `yaml:"enabled"`
		Interval time.Duration `yaml:"interval"`
	}

	PrometheusExporter struct {
		Enabled         *bool    `yaml:"enabled"`
		DebugCollectors []string `yaml:"debugCollectors"`
		MetricsLevel    Level    `yaml:"metricsLevel"`
	}

	Exporter struct {
		Stdout     StdoutExporter     `yaml:"stdout"`
		Prometheus PrometheusExporter `yaml:"prometheus"`
	}

	// Debug configuration
	PprofDebug struct {
		Enabled *bool `yaml:"enabled"`
	}

	Debug struct {
		Pprof PprofDebug `yaml:"pprof"`
	}

	PodInformer struct {
		Mode         string        `yaml:"mode"`         // "kubelet" (default, in-cluster only) or "apiserver"
		PollInterval time.Duration `yaml:"pollInterval"` // Poll interval for kubelet mode (default: 15s; 0s uses the default, negatives are rejected)
	}

	Kube struct {
		Enabled     *bool       `yaml:"enabled"`
		Config      string      `yaml:"config"`
		Node        string      `yaml:"nodeName"`
		PodInformer PodInformer `yaml:"podInformer"`

		// Identity of the pod and container kepler runs in. Set together, they
		// let kepler attribute its own processes to its own container when it
		// runs in a private cgroup namespace (the unprivileged default).
		PodName       string `yaml:"podName"`
		PodNamespace  string `yaml:"podNamespace"`
		ContainerName string `yaml:"containerName"`
	}

	// Platform contains settings for platform power monitoring
	Platform struct {
		Redfish Redfish `yaml:"redfish"`
	}

	// Redfish contains settings for Redfish BMC power monitoring
	Redfish struct {
		Enabled     *bool         `yaml:"enabled"`
		NodeName    string        `yaml:"nodeName"`
		ConfigFile  string        `yaml:"configFile"`
		HTTPTimeout time.Duration `yaml:"httpTimeout"` // HTTP client timeout for BMC requests
	}

	// ExperimentalGPU contains GPU power monitoring settings
	ExperimentalGPU struct {
		// Enabled controls whether GPU power monitoring is enabled
		Enabled *bool `yaml:"enabled"`

		// IdlePower is the GPU idle power in Watts. When set (> 0), this value
		// is used instead of auto-detected idle power. Useful when Kepler cannot
		// observe true idle (e.g. GPUs always under load).
		// 0 means auto-detect (track minimum power when no compute processes are running).
		IdlePower float64 `yaml:"idlePower"`

		// DCGMEndpoint is the URL of the dcgm-exporter Prometheus metrics endpoint.
		// Required for MIG power attribution. If empty, auto-discovered via K8s API.
		// Example: "http://10.131.2.22:9400/metrics"
		DCGMEndpoint string `yaml:"dcgmEndpoint"`

		// MetricsCacheTTL controls how long dcgm-exporter metrics are cached for MIG
		// power attribution. If nil, the NVIDIA backend default is used. 0 disables caching.
		MetricsCacheTTL *time.Duration `yaml:"metricsCacheTTL,omitempty"`
	}

	// PrometheusPower configures the "prometheus" CPU meter, which is
	// selected by listing it in cpu.preferredMeters.
	PrometheusPower struct {
		BaseURL string `yaml:"baseURL"`
		Query   string `yaml:"query"`
	}

	// Experimental contains experimental features (no stability guarantees)
	Experimental struct {
		Platform        Platform        `yaml:"platform"`
		Hwmon           Hwmon           `yaml:"hwmon"`
		GPU             ExperimentalGPU `yaml:"gpu"`
		PrometheusPower PrometheusPower `yaml:"prometheus-power"`
	}

	Config struct {
		Log      Log      `yaml:"log"`
		Host     Host     `yaml:"host"`
		Monitor  Monitor  `yaml:"monitor"`
		Cpu      Cpu      `yaml:"cpu"`
		Rapl     Rapl     `yaml:"rapl"`
		Exporter Exporter `yaml:"exporter"`
		Web      Web      `yaml:"web"`
		Debug    Debug    `yaml:"debug"`
		Dev      Dev      `yaml:"dev"` // WARN: do not expose dev settings as flags
		Kube     Kube     `yaml:"kube"`

		// NOTE: Experimental field is a pointer on purpose to
		// use omitempty to suppress printing (String) Experimental configuration
		// when it is empty
		Experimental *Experimental `yaml:"experimental,omitempty"`

		// unknownFields holds the keys present in the config file that do not
		// map to any field above. They are dropped silently by the decoder, so
		// they are kept here to be reported at startup.
		unknownFields []string `yaml:"-"`
	}
)

// MetricsLevelValue is a custom kingpin.Value that parses metrics levels directly into metrics.Level
type MetricsLevelValue struct {
	level *Level
}

// NewMetricsLevelValue creates a new MetricsLevelValue with the given target
func NewMetricsLevelValue(target *Level) *MetricsLevelValue {
	return &MetricsLevelValue{level: target}
}

// Set implements kingpin.Value interface - parses and accumulates metrics levels
func (m *MetricsLevelValue) Set(value string) error {
	// Parse the single value into a level
	level, err := ParseLevel([]string{value})
	if err != nil {
		return err
	}

	// If this is the first value, initialize to 0 first to clear any default
	allLevels := MetricsLevelAll
	if *m.level == allLevels {
		*m.level = 0
	}

	// Accumulate the level using bitwise OR
	*m.level |= level
	return nil
}

// String implements kingpin.Value interface
func (m *MetricsLevelValue) String() string {
	return m.level.String()
}

// IsCumulative implements kingpin.Value interface to support multiple values
func (m *MetricsLevelValue) IsCumulative() bool {
	return true
}

type SkipValidation int

const (
	SkipHostValidation         SkipValidation = 1
	SkipExperimentalValidation SkipValidation = 2
)

const (
	// Flags
	LogLevelFlag  = "log.level"
	LogFormatFlag = "log.format"

	HostSysFSFlag  = "host.sysfs"
	HostProcFSFlag = "host.procfs"

	MonitorIntervalFlag      = "monitor.interval"
	MonitorStaleness         = "monitor.staleness" // not a flag
	MonitorMaxTerminatedFlag = "monitor.max-terminated"

	// CPU
	CpuPreferredMeters = "cpu.preferredMeters" // not a flag

	// RAPL
	RaplZones = "rapl.zones" // not a flag

	pprofEnabledFlag = "debug.pprof"

	WebConfigFlag        = "web.config-file"
	WebListenAddressFlag = "web.listen-address"

	// Exporters
	ExporterStdoutEnabledFlag  = "exporter.stdout"
	ExporterStdoutIntervalFlag = "exporter.stdout.interval"

	ExporterPrometheusEnabledFlag = "exporter.prometheus"
	// NOTE: not a flag
	ExporterPrometheusDebugCollectors = "exporter.prometheus.debug-collectors"
	ExporterPrometheusMetricsFlag     = "metrics"

	// kubernetes flags
	KubernetesFlag   = "kube.enable"
	KubeConfigFlag   = "kube.config"
	KubeNodeNameFlag = "kube.node-name"

	KubePodNameFlag       = "kube.pod-name"
	KubePodNamespaceFlag  = "kube.pod-namespace"
	KubeContainerNameFlag = "kube.container-name"

	KubePodInformerModeFlag         = "kube.pod-informer-mode"
	KubePodInformerPollIntervalFlag = "kube.pod-informer-poll-interval"

	// Experimental Platform flags
	ExperimentalPlatformRedfishEnabledFlag  = "experimental.platform.redfish.enabled"
	ExperimentalPlatformRedfishNodeNameFlag = "experimental.platform.redfish.node-name"
	ExperimentalPlatformRedfishConfigFlag   = "experimental.platform.redfish.config-file"

	// Experimental Hwmon flags
	ExperimentalHwmonForceEnabledFlag = "experimental.hwmon.force-enabled"
	ExperimentalHwmonZonesFlag        = "experimental.hwmon.zones"

	// Experimental GPU flags
	ExperimentalGPUEnabledFlag         = "experimental.gpu.enabled"
	ExperimentalGPUIdlePowerFlag       = "experimental.gpu.idle-power"
	ExperimentalGPUDCGMEndpointFlag    = "experimental.gpu.dcgm-endpoint"
	ExperimentalGPUMetricsCacheTTLFlag = "experimental.gpu.metrics-cache-ttl"

	defaultGPUMetricsCacheTTL = 2 * time.Second

	// Pod informer modes, the values kube.podInformer.mode and --kube.pod-informer-mode accept.
	PodInformerModeKubelet   = "kubelet"
	PodInformerModeAPIServer = "apiserver"

	// Defaults shared by DefaultConfig and the pod informer flags.
	defaultPodInformerMode = PodInformerModeKubelet
	// DefaultPodInformerPollInterval is also what the kubelet informer uses for a 0s interval.
	DefaultPodInformerPollInterval = 15 * time.Second

// WARN:  dev settings shouldn't be exposed as flags as flags are intended for end users
)

// DefaultConfig returns a Config with default values
func DefaultConfig() *Config {
	cfg := &Config{
		Log: Log{
			Level:  "info",
			Format: "text",
		},
		Host: Host{
			SysFS:  "/sys",
			ProcFS: "/proc",
		},
		Cpu: Cpu{
			PreferredMeters: []string{"rapl", "hwmon"},
		},
		Rapl: Rapl{
			Zones: []string{},
		},
		Monitor: Monitor{
			Interval:  5 * time.Second,
			Staleness: 500 * time.Millisecond,

			MaxTerminated:                500,
			MinTerminatedEnergyThreshold: 10, // 10 Joules
		},
		Exporter: Exporter{
			Stdout: StdoutExporter{
				Enabled:  ptr.To(false),
				Interval: 2 * time.Second,
			},
			Prometheus: PrometheusExporter{
				Enabled:         ptr.To(true),
				DebugCollectors: []string{"go"},
				MetricsLevel:    MetricsLevelAll,
			},
		},
		Debug: Debug{
			Pprof: PprofDebug{
				Enabled: ptr.To(false),
			},
		},
		Web: Web{
			ListenAddresses: []string{":28282"},
		},
		Kube: Kube{
			Enabled: ptr.To(false),
			PodInformer: PodInformer{
				Mode:         defaultPodInformerMode,
				PollInterval: DefaultPodInformerPollInterval,
			},
			ContainerName: "kepler",
		},

		// NOTE: Experimental config will be nil by default and only allocated when needed
		// to avoid printing the configs if experimental features are disabled
		// see use of `omitempty`
	}

	cfg.Dev.FakeCpuMeter.Enabled = ptr.To(false)
	cfg.Dev.FakeGPUMeter.Enabled = ptr.To(false)
	cfg.Dev.FakeGPUMeter.DeviceCount = 1
	cfg.Dev.FakeGPUMeter.SharingMode = "time-slicing"
	return cfg
}

// ApplyCpuMeterDeprecations translates legacy CPU-meter selectors into an
// effective cpu.preferredMeters value and logs a deprecation warning per
// translation.
//
// Legacy selectors:
//   - experimental.hwmon.forceEnabled=true → cpu.preferredMeters: ["hwmon"]
//   - dev.fake-cpu-meter.enabled=true      → cpu.preferredMeters: ["fake"]
//
// Legacy selectors win over an explicit cpu.preferredMeters when set, since
// operators who set them today expect the legacy behavior. When both legacy
// keys are set, fake takes precedence over hwmon. The legacy keys will stop
// working in a future release.
func (c *Config) ApplyCpuMeterDeprecations(logger *slog.Logger) {
	switch {
	case ptr.Deref(c.Dev.FakeCpuMeter.Enabled, false):
		logger.Warn(`dev.fake-cpu-meter.enabled is deprecated; set cpu.preferredMeters: ["fake"] instead`)
		c.Cpu.PreferredMeters = []string{"fake"}
	case c.Experimental != nil && ptr.Deref(c.Experimental.Hwmon.ForceEnabled, false):
		logger.Warn(`experimental.hwmon.forceEnabled is deprecated; set cpu.preferredMeters: ["hwmon"] instead`)
		c.Cpu.PreferredMeters = []string{"hwmon"}
	}
}

// Load loads configuration from an io.Reader
func Load(r io.Reader) (*Config, error) {
	cfg := DefaultConfig()

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("failed to read config: %w", err)
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	cfg.unknownFields = unknownFields(data)
	cfg.sanitize()

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// FromFile loads configuration from a file
func FromFile(filePath string) (*Config, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open config file: %w", err)
	}
	var errRet error
	defer func() {
		err = file.Close()
		if err != nil && errRet == nil {
			errRet = err
		}
	}()

	cfg, errRet := Load(file)

	return cfg, errRet
}

type ConfigUpdaterFn func(*Config) error

// RegisterFlags registers command-line flags with kingpin app
// and returns ConfigUpdaterFn that updates the config from parsed flags
// as command line arguments override config file settings
func RegisterFlags(app *kingpin.Application) ConfigUpdaterFn {
	// track flags that were explicitly set
	flagsSet := map[string]bool{}

	app.PreAction(func(ctx *kingpin.ParseContext) error {
		// Clear the map in case this function is called multiple times
		flagsSet = map[string]bool{}

		for _, element := range ctx.Elements {
			if flag, ok := element.Clause.(*kingpin.FlagClause); ok && element.Value != nil {
				flagsSet[flag.Model().Name] = true
			}
		}
		return nil
	})

	// Logging
	logLevel := app.Flag(LogLevelFlag, "Logging level: debug, info, warn, error").Default("info").Enum("debug", "info", "warn", "error")
	logFormat := app.Flag(LogFormatFlag, "Logging format: text or json").Default("text").Enum("text", "json")
	// host
	hostSysFS := app.Flag(HostSysFSFlag, "Host sysfs path").Default("/sys").ExistingDir()
	hostProcFS := app.Flag(HostProcFSFlag, "Host procfs path").Default("/proc").ExistingDir()

	// monitor
	monitorInterval := app.Flag(MonitorIntervalFlag,
		"Interval for monitoring resources (processes, container, vm, etc...); 0 to disable").Default("5s").Duration()
	monitorMaxTerminated := app.Flag(MonitorMaxTerminatedFlag,
		"Maximum number of terminated workloads to track; 0 to disable, -1 for unlimited").Default("500").Int()

	enablePprof := app.Flag(pprofEnabledFlag, "Enable pprof debug endpoints").Default("false").Bool()
	webConfig := app.Flag(WebConfigFlag, "Web config file path").Default("").String()
	webListenAddresses := app.Flag(WebListenAddressFlag, "Web server listen addresses").Default(":28282").Strings()

	// exporters
	stdoutExporterEnabled := app.Flag(ExporterStdoutEnabledFlag, "Enable stdout exporter").Default("false").Bool()
	stdoutExporterInterval := app.Flag(ExporterStdoutIntervalFlag, "Interval for printing the power table; must be greater than zero").Default("2s").Duration()

	prometheusExporterEnabled := app.Flag(ExporterPrometheusEnabledFlag, "Enable Prometheus exporter").Default("true").Bool()

	metricsLevel := MetricsLevelAll
	app.Flag(ExporterPrometheusMetricsFlag, "Metrics levels to export (node,process,container,vm,pod)").SetValue(NewMetricsLevelValue(&metricsLevel))

	kubernetes := app.Flag(KubernetesFlag, "Monitor kubernetes").Default("false").Bool()
	kubeconfig := app.Flag(KubeConfigFlag,
		"Path to a kubeconfig. Only required if out-of-cluster, which also needs --"+KubePodInformerModeFlag+"=apiserver.").ExistingFile()
	nodeName := app.Flag(KubeNodeNameFlag, "Name of kubernetes node on which kepler is running.").String()
	podName := app.Flag(KubePodNameFlag, "Name of the pod kepler is running in. Needed with the pod namespace to attribute kepler's own processes when it runs in a private cgroup namespace.").String()
	podNamespace := app.Flag(KubePodNamespaceFlag, "Namespace of the pod kepler is running in.").String()
	containerName := app.Flag(KubeContainerNameFlag, "Name of kepler's container in its pod.").String()
	podInformerMode := app.Flag(KubePodInformerModeFlag,
		"How kepler gets pod metadata: kubelet polls the local kubelet with the service account token of kepler's pod, "+
			"so it only works in-cluster; apiserver watches the API server and also works out-of-cluster with --"+KubeConfigFlag+".").
		Default(defaultPodInformerMode).Enum(PodInformerModeKubelet, PodInformerModeAPIServer)
	podInformerPollInterval := app.Flag(KubePodInformerPollIntervalFlag,
		"How often the kubelet pod informer polls the kubelet; 0s uses the default").Default(DefaultPodInformerPollInterval.String()).Duration()

	// experimental platform
	redfishEnabled := app.Flag(ExperimentalPlatformRedfishEnabledFlag, "Enable experimental Redfish BMC power monitoring").Default("false").Bool()
	redfishNodeName := app.Flag(ExperimentalPlatformRedfishNodeNameFlag, "Node name for experimental Redfish platform power monitoring").String()
	redfishConfig := app.Flag(ExperimentalPlatformRedfishConfigFlag, "Path to experimental Redfish BMC configuration file").String()

	// experimental hwmon
	hwmonForceEnabled := app.Flag(ExperimentalHwmonForceEnabledFlag, "Force hwmon as the power meter, skipping RAPL auto-detection").Default("false").Bool()
	hwmonZones := app.Flag(ExperimentalHwmonZonesFlag, "Hwmon zone filter (power labels to monitor)").Strings()

	// experimental GPU
	gpuEnabled := app.Flag(ExperimentalGPUEnabledFlag, "Enable experimental GPU power monitoring").Default("false").Bool()
	gpuIdlePower := app.Flag(ExperimentalGPUIdlePowerFlag, "GPU idle power in Watts (0 = auto-detect from idle observations)").Default("0").Float64()
	gpuDCGMEndpoint := app.Flag(ExperimentalGPUDCGMEndpointFlag, "dcgm-exporter metrics endpoint URL for MIG power attribution (auto-discovered if empty)").Default("").String()
	gpuMetricsCacheTTL := app.Flag(ExperimentalGPUMetricsCacheTTLFlag, "dcgm-exporter metrics cache TTL for MIG power attribution (0s to disable cache)").Default(defaultGPUMetricsCacheTTL.String()).Duration()

	return func(cfg *Config) error {
		// Logging settings
		if flagsSet[LogLevelFlag] {
			cfg.Log.Level = *logLevel
		}

		if flagsSet[LogFormatFlag] {
			cfg.Log.Format = *logFormat
		}

		if flagsSet[HostSysFSFlag] {
			cfg.Host.SysFS = *hostSysFS
		}

		if flagsSet[HostProcFSFlag] {
			cfg.Host.ProcFS = *hostProcFS
		}

		// monitor settings
		if flagsSet[MonitorIntervalFlag] {
			cfg.Monitor.Interval = *monitorInterval
		}
		if flagsSet[MonitorMaxTerminatedFlag] {
			cfg.Monitor.MaxTerminated = *monitorMaxTerminated
		}

		if flagsSet[pprofEnabledFlag] {
			cfg.Debug.Pprof.Enabled = enablePprof
		}

		if flagsSet[WebConfigFlag] {
			cfg.Web.Config = *webConfig
		}

		if flagsSet[WebListenAddressFlag] {
			cfg.Web.ListenAddresses = *webListenAddresses
		}

		if flagsSet[ExporterStdoutEnabledFlag] {
			cfg.Exporter.Stdout.Enabled = stdoutExporterEnabled
		}
		if flagsSet[ExporterStdoutIntervalFlag] {
			cfg.Exporter.Stdout.Interval = *stdoutExporterInterval
		}

		if flagsSet[ExporterPrometheusEnabledFlag] {
			cfg.Exporter.Prometheus.Enabled = prometheusExporterEnabled
		}

		if flagsSet[ExporterPrometheusMetricsFlag] {
			cfg.Exporter.Prometheus.MetricsLevel = metricsLevel
		}

		if flagsSet[KubernetesFlag] {
			cfg.Kube.Enabled = kubernetes
		}

		if flagsSet[KubeConfigFlag] {
			cfg.Kube.Config = *kubeconfig
		}

		if flagsSet[KubeNodeNameFlag] {
			cfg.Kube.Node = *nodeName
		}

		if flagsSet[KubePodNameFlag] {
			cfg.Kube.PodName = *podName
		}

		if flagsSet[KubePodNamespaceFlag] {
			cfg.Kube.PodNamespace = *podNamespace
		}

		if flagsSet[KubeContainerNameFlag] {
			cfg.Kube.ContainerName = *containerName
		}

		if flagsSet[KubePodInformerModeFlag] {
			cfg.Kube.PodInformer.Mode = *podInformerMode
		}

		if flagsSet[KubePodInformerPollIntervalFlag] {
			cfg.Kube.PodInformer.PollInterval = *podInformerPollInterval
		}

		// Apply experimental platform settings
		if err := applyRedfishConfig(cfg, flagsSet, redfishEnabled, redfishNodeName, redfishConfig); err != nil {
			return err
		}

		// Apply experimental hwmon settings
		if err := applyHwmonConfig(cfg, flagsSet, hwmonForceEnabled, hwmonZones); err != nil {
			return err
		}

		// Apply experimental GPU settings
		applyGPUConfig(cfg, flagsSet, gpuEnabled, gpuIdlePower, gpuDCGMEndpoint, gpuMetricsCacheTTL)

		// Resolve Kube.Node fallback to hostname when Kubernetes is not enabled
		// and no node name was set by flags or YAML
		if cfg.Kube.Node == "" && !ptr.Deref(cfg.Kube.Enabled, false) {
			hostname, err := os.Hostname()
			if err != nil {
				return fmt.Errorf("failed to resolve node name: %w", err)
			}
			cfg.Kube.Node = hostname
		}

		cfg.sanitize()
		return cfg.Validate()
	}
}

// applyRedfishConfig applies Redfish configuration flags and resolves NodeName if enabled
func applyRedfishConfig(cfg *Config, flagsSet map[string]bool, enabled *bool, nodeName *string, cfgFile *string) error {
	// Early exit if no redfish flags are set and config file does not have experimental
	// section (i.e cfg.Experimental == nil)
	if !hasRedfishFlags(flagsSet) && cfg.Experimental == nil {
		return nil
	}

	// At this point, either redfish flags are set or config file has experimental section
	// so ensure experimental section exists
	if cfg.Experimental == nil {
		cfg.Experimental = &Experimental{
			Platform: Platform{
				Redfish: defaultRedfishConfig(),
			},
		}
	}

	redfish := &cfg.Experimental.Platform.Redfish

	// Apply flag values
	applyRedfishFlags(redfish, flagsSet, enabled, nodeName, cfgFile)

	// Exit (without resolving NodeName) if Redfish is not enabled
	if !ptr.Deref(redfish.Enabled, false) {
		return nil
	}

	// Resolve NodeName since Redfish is enabled
	return resolveRedfishNodeName(redfish, cfg.Kube.Node)
}

// hasRedfishFlags returns true if any experimental flags are set
func hasRedfishFlags(flagsSet map[string]bool) bool {
	return flagsSet[ExperimentalPlatformRedfishEnabledFlag] ||
		flagsSet[ExperimentalPlatformRedfishNodeNameFlag] ||
		flagsSet[ExperimentalPlatformRedfishConfigFlag]
}

func defaultRedfishConfig() Redfish {
	return Redfish{
		Enabled:     ptr.To(false),
		HTTPTimeout: 5 * time.Second,
	}
}

// applyRedfishFlags applies flag values to redfish config
func applyRedfishFlags(redfish *Redfish, flagsSet map[string]bool, enabled *bool, nodeName *string, cfgFile *string) {
	if flagsSet[ExperimentalPlatformRedfishEnabledFlag] {
		redfish.Enabled = enabled
	}

	if flagsSet[ExperimentalPlatformRedfishNodeNameFlag] {
		redfish.NodeName = *nodeName
	}

	if flagsSet[ExperimentalPlatformRedfishConfigFlag] {
		redfish.ConfigFile = *cfgFile
	}
}

// resolveRedfishNodeName resolves the Redfish node name
func resolveRedfishNodeName(redfish *Redfish, kubeNodeName string) error {
	resolvedNodeName, err := resolveNodeName(redfish.NodeName, kubeNodeName)
	if err != nil {
		return fmt.Errorf("failed to resolve Redfish node name: %w", err)
	}
	redfish.NodeName = resolvedNodeName
	return nil
}

// applyHwmonConfig applies Hwmon configuration flags
func applyHwmonConfig(cfg *Config, flagsSet map[string]bool, forceEnabled *bool, zones *[]string) error {
	// Early exit if no hwmon flags are set and config file does not have experimental section
	if !hasHwmonFlags(flagsSet) && cfg.Experimental == nil {
		return nil
	}

	// At this point, either hwmon flags are set or config file has experimental section
	// so ensure experimental section exists
	if cfg.Experimental == nil {
		cfg.Experimental = &Experimental{
			Hwmon: defaultHwmonConfig(),
		}
	}

	hwmon := &cfg.Experimental.Hwmon

	// Apply flag values
	applyHwmonFlags(hwmon, flagsSet, forceEnabled, zones)

	return nil
}

// hasHwmonFlags returns true if any hwmon experimental flags are set
func hasHwmonFlags(flagsSet map[string]bool) bool {
	return flagsSet[ExperimentalHwmonForceEnabledFlag] ||
		flagsSet[ExperimentalHwmonZonesFlag]
}

func defaultHwmonConfig() Hwmon {
	return Hwmon{
		ForceEnabled: ptr.To(false),
		Zones:        []string{},
		ChipRules:    []ChipPairingRule{},
	}
}

// applyHwmonFlags applies flag values to hwmon config
func applyHwmonFlags(hwmon *Hwmon, flagsSet map[string]bool, forceEnabled *bool, zones *[]string) {
	if flagsSet[ExperimentalHwmonForceEnabledFlag] {
		hwmon.ForceEnabled = forceEnabled
	}

	if flagsSet[ExperimentalHwmonZonesFlag] {
		hwmon.Zones = *zones
	}
}

// applyGPUConfig applies GPU configuration from flags
func applyGPUConfig(cfg *Config, flagsSet map[string]bool, enabled *bool, idlePower *float64, dcgmEndpoint *string, metricsCacheTTL *time.Duration) {
	// Early exit if GPU enabled flag is not set and config file does not have experimental section
	if !flagsSet[ExperimentalGPUEnabledFlag] && cfg.Experimental == nil {
		return
	}

	// Initialize experimental section if needed
	if cfg.Experimental == nil {
		cfg.Experimental = &Experimental{}
	}

	if flagsSet[ExperimentalGPUEnabledFlag] {
		cfg.Experimental.GPU.Enabled = enabled
	}

	// Only apply GPU-specific settings if GPU is enabled
	if cfg.IsFeatureEnabled(ExperimentalGPUFeature) {
		if flagsSet[ExperimentalGPUIdlePowerFlag] {
			cfg.Experimental.GPU.IdlePower = *idlePower
		}
		if flagsSet[ExperimentalGPUDCGMEndpointFlag] {
			cfg.Experimental.GPU.DCGMEndpoint = *dcgmEndpoint
		}
		if flagsSet[ExperimentalGPUMetricsCacheTTLFlag] {
			cfg.Experimental.GPU.MetricsCacheTTL = metricsCacheTTL
		} else if cfg.Experimental.GPU.MetricsCacheTTL == nil {
			cfg.Experimental.GPU.MetricsCacheTTL = ptr.To(defaultGPUMetricsCacheTTL)
		}
	}
}

// resolveNodeName resolves the node name using the following precedence:
// 1. CLI flag / config.yaml (--experimental.platform.redfish.node-name)
// 2. Kubernetes node name
// 3. Hostname fallback
func resolveNodeName(redfishNodeName, kubeNodeName string) (string, error) {
	// Priority 1: CLI flag
	if strings.TrimSpace(redfishNodeName) != "" {
		return strings.TrimSpace(redfishNodeName), nil
	}

	// Priority 2: Kubernetes node name
	if strings.TrimSpace(kubeNodeName) != "" {
		return strings.TrimSpace(kubeNodeName), nil
	}

	// Priority 3: Hostname fallback
	hostname, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("failed to determine node name: %w", err)
	}

	return hostname, nil
}

// IsFeatureEnabled returns true if the specified feature is enabled
func (c *Config) IsFeatureEnabled(feature Feature) bool {
	switch feature {
	case ExperimentalRedfishFeature:
		if c.Experimental == nil {
			return false
		}
		return ptr.Deref(c.Experimental.Platform.Redfish.Enabled, false)
	case ExperimentalHwmonFeature:
		if c.Experimental == nil {
			return false
		}
		return ptr.Deref(c.Experimental.Hwmon.ForceEnabled, false)
	case PrometheusFeature:
		return ptr.Deref(c.Exporter.Prometheus.Enabled, false)
	case StdoutFeature:
		return ptr.Deref(c.Exporter.Stdout.Enabled, false)
	case PprofFeature:
		return ptr.Deref(c.Debug.Pprof.Enabled, false)
	case ExperimentalGPUFeature:
		if c.Experimental == nil {
			return false
		}
		return ptr.Deref(c.Experimental.GPU.Enabled, false)
	default:
		return false
	}
}

// experimentalFeatureEnabled returns true if any experimental feature is enabled
func (c *Config) experimentalFeatureEnabled() bool {
	if c.Experimental == nil {
		return false
	}

	// Check if Redfish is enabled
	if ptr.Deref(c.Experimental.Platform.Redfish.Enabled, false) {
		return true
	}

	// Check if Hwmon is force-enabled
	if ptr.Deref(c.Experimental.Hwmon.ForceEnabled, false) {
		return true
	}

	// Check if GPU is enabled
	if ptr.Deref(c.Experimental.GPU.Enabled, false) {
		return true
	}

	// Prometheus power is in use when selected via cpu.preferredMeters
	if slices.Contains(c.Cpu.PreferredMeters, "prometheus") {
		return true
	}
	// Add checks for future experimental features here

	return false
}

func (c *Config) sanitize() {
	c.Log.Level = strings.TrimSpace(c.Log.Level)
	c.Log.Format = strings.TrimSpace(c.Log.Format)
	c.Host.SysFS = strings.TrimSpace(c.Host.SysFS)
	c.Host.ProcFS = strings.TrimSpace(c.Host.ProcFS)
	c.Web.Config = strings.TrimSpace(c.Web.Config)
	for i := range c.Web.ListenAddresses {
		c.Web.ListenAddresses[i] = strings.TrimSpace(c.Web.ListenAddresses[i])
	}

	for i := range c.Cpu.PreferredMeters {
		c.Cpu.PreferredMeters[i] = strings.TrimSpace(c.Cpu.PreferredMeters[i])
	}

	for i := range c.Rapl.Zones {
		c.Rapl.Zones[i] = strings.TrimSpace(c.Rapl.Zones[i])
	}

	for i := range c.Exporter.Prometheus.DebugCollectors {
		c.Exporter.Prometheus.DebugCollectors[i] = strings.TrimSpace(c.Exporter.Prometheus.DebugCollectors[i])
	}
	c.Kube.Config = strings.TrimSpace(c.Kube.Config)

	if c.Experimental == nil {
		return
	}

	c.Experimental.PrometheusPower.BaseURL = strings.TrimSpace(c.Experimental.PrometheusPower.BaseURL)
	c.Experimental.PrometheusPower.Query = strings.TrimSpace(c.Experimental.PrometheusPower.Query)

	c.Experimental.Platform.Redfish.NodeName = strings.TrimSpace(c.Experimental.Platform.Redfish.NodeName)
	c.Experimental.Platform.Redfish.ConfigFile = strings.TrimSpace(c.Experimental.Platform.Redfish.ConfigFile)
	// The experimental section can come from YAML or from another feature's flags, in which
	// case the Redfish defaults were never applied. A zero timeout means no deadline at all,
	// so fall back to the default when it was left out or set to 0s explicitly.
	if c.Experimental.Platform.Redfish.HTTPTimeout == 0 {
		c.Experimental.Platform.Redfish.HTTPTimeout = defaultRedfishConfig().HTTPTimeout
	}

	// Sanitize Hwmon fields
	for i := range c.Experimental.Hwmon.Zones {
		c.Experimental.Hwmon.Zones[i] = strings.TrimSpace(c.Experimental.Hwmon.Zones[i])
	}

	// hwmon zones and chip rules are selected through cpu.preferredMeters
	// rather than an experimental feature flag, so the section must survive
	// sanitization even when no experimental feature is toggled on.
	hwmonConfigured := len(c.Experimental.Hwmon.Zones) > 0 || len(c.Experimental.Hwmon.ChipRules) > 0
	if !c.experimentalFeatureEnabled() && !hwmonConfigured {
		c.Experimental = nil
	}
}

// Validate checks for configuration errors
func (c *Config) Validate(skips ...SkipValidation) error {
	validationSkipped := make(map[SkipValidation]bool, len(skips))
	for _, v := range skips {
		validationSkipped[v] = true
	}
	var errs []string
	{ // log level

		validLogLevels := map[string]bool{
			"debug": true,
			"info":  true,
			"warn":  true,
			"error": true,
		}

		// Validate logging settings
		if _, valid := validLogLevels[c.Log.Level]; !valid {
			errs = append(errs, fmt.Sprintf("invalid log level: %s", c.Log.Level))
		}
	}
	{ // log format
		validFormats := map[string]bool{
			"text": true,
			"json": true,
		}
		if _, valid := validFormats[c.Log.Format]; !valid {
			errs = append(errs, fmt.Sprintf("invalid log format: %s", c.Log.Format))
		}
	}

	{ // Validate host settings
		if _, skip := validationSkipped[SkipHostValidation]; !skip {
			if err := canReadDir(c.Host.SysFS); err != nil {
				errs = append(errs, fmt.Sprintf("invalid sysfs path: %s: %s ", c.Host.SysFS, err.Error()))
			}
			if err := canReadDir(c.Host.ProcFS); err != nil {
				errs = append(errs, fmt.Sprintf("invalid procfs path: %s: %s ", c.Host.ProcFS, err.Error()))
			}
		}
	}
	{ // Web config file
		if c.Web.Config != "" {
			if err := canReadFile(c.Web.Config); err != nil {
				errs = append(errs, fmt.Sprintf("invalid web config file. path: %q: %s", c.Web.Config, err.Error()))
			}
		}
	}
	{ // Web listen addresses
		if len(c.Web.ListenAddresses) == 0 {
			errs = append(errs, "at least one web listen address must be specified")
		}
		for _, addr := range c.Web.ListenAddresses {
			if addr == "" {
				errs = append(errs, "web listen address cannot be empty")
				continue
			}
			if err := validateListenAddress(addr); err != nil {
				errs = append(errs, fmt.Sprintf("invalid web listen address %q: %s", addr, err.Error()))
			}
		}
	}
	{ // cpu.preferredMeters
		// Keep this list in sync with the switch in internal/device/cpu_power_meter.go.
		validCpuMeters := map[string]bool{
			"rapl":       true,
			"hwmon":      true,
			"fake":       true,
			"prometheus": true,
		}
		for _, name := range c.Cpu.PreferredMeters {
			if !validCpuMeters[name] {
				errs = append(errs, fmt.Sprintf("invalid cpu.preferredMeters entry %q, must be one of %q, %q, %q, %q", name, "rapl", "hwmon", "fake", "prometheus"))
			}
		}
	}
	{ // Monitor
		if c.Monitor.Interval < 0 {
			errs = append(errs, fmt.Sprintf("invalid monitor interval: %s can't be negative", c.Monitor.Interval))
		}
		if c.Monitor.Staleness < 0 {
			errs = append(errs, fmt.Sprintf("invalid monitor staleness: %s can't be negative", c.Monitor.Staleness))
		}

		if c.Monitor.MinTerminatedEnergyThreshold < 0 {
			errs = append(errs, fmt.Sprintf("invalid monitor min terminated energy threshold: %d can't be negative", c.Monitor.MinTerminatedEnergyThreshold))
		}
	}
	{ // Stdout exporter
		if c.Exporter.Stdout.Interval <= 0 {
			errs = append(errs, fmt.Sprintf("invalid stdout exporter interval: %s must be greater than zero", c.Exporter.Stdout.Interval))
		}
	}
	{ // Development
		fakeGPU := c.Dev.FakeGPUMeter
		if ptr.Deref(fakeGPU.Enabled, false) {
			if fakeGPU.DeviceCount <= 0 {
				errs = append(errs, fmt.Sprintf("invalid dev.fake-gpu-meter.deviceCount: %d, must be greater than 0", fakeGPU.DeviceCount))
			}
			switch fakeGPU.SharingMode {
			case "exclusive", "time-slicing":
				// valid
			default:
				errs = append(errs, fmt.Sprintf("invalid dev.fake-gpu-meter.sharingMode: %q, must be \"exclusive\" or \"time-slicing\"", fakeGPU.SharingMode))
			}
		}
	}
	{ // Kubernetes
		if ptr.Deref(c.Kube.Enabled, false) {
			if c.Kube.Config != "" {
				if err := canReadFile(c.Kube.Config); err != nil {
					errs = append(errs, fmt.Sprintf("unreadable kubeconfig: %s", c.Kube.Config))
				}
			}
			if c.Kube.Node == "" {
				errs = append(errs, fmt.Sprintf("%s not supplied but %s set to true", KubeNodeNameFlag, KubernetesFlag))
			}
			if (c.Kube.PodName == "") != (c.Kube.PodNamespace == "") {
				errs = append(errs, fmt.Sprintf("%s and %s must be supplied together", KubePodNameFlag, KubePodNamespaceFlag))
			}

			// Validate PodInformer mode
			switch c.Kube.PodInformer.Mode {
			case PodInformerModeKubelet, PodInformerModeAPIServer:
				// valid
			default:
				errs = append(errs, fmt.Sprintf("invalid kube.podInformer.mode: %q, must be %q or %q",
					c.Kube.PodInformer.Mode, PodInformerModeKubelet, PodInformerModeAPIServer))
			}
			// The kubelet informer polls on a time.Ticker, which panics on a negative
			// interval. Rejected in every mode, so that switching to kubelet later can't
			// turn an unused value into a failure; 0 keeps meaning the default.
			if c.Kube.PodInformer.PollInterval < 0 {
				errs = append(errs, fmt.Sprintf("invalid kube.podInformer.pollInterval: %s, must not be negative", c.Kube.PodInformer.PollInterval))
			}
		}
	}
	// Experimental Platform validation
	if experimentalErrs := c.validateExperimentalConfig(validationSkipped); len(experimentalErrs) > 0 {
		errs = append(errs, experimentalErrs...)
	}

	if len(errs) > 0 {
		return fmt.Errorf("invalid configuration: %s", strings.Join(errs, ", "))
	}

	return nil
}

// validateExperimentalConfig validates experimental configuration settings
func (c *Config) validateExperimentalConfig(validationSkipped map[SkipValidation]bool) []string {
	if !c.experimentalFeatureEnabled() || validationSkipped[SkipExperimentalValidation] {
		return nil
	}

	var errs []string

	{ // Validate experimental settings
		if c.IsFeatureEnabled(ExperimentalRedfishFeature) {
			if c.Experimental.Platform.Redfish.ConfigFile == "" {
				errs = append(errs, fmt.Sprintf("%s not supplied but %s set to true", ExperimentalPlatformRedfishConfigFlag, ExperimentalPlatformRedfishEnabledFlag))
			} else {
				if err := canReadFile(c.Experimental.Platform.Redfish.ConfigFile); err != nil {
					errs = append(errs, fmt.Sprintf("unreadable Redfish config file: %s: %s", c.Experimental.Platform.Redfish.ConfigFile, err.Error()))
				}
			}
			if c.Experimental.Platform.Redfish.HTTPTimeout < 0 {
				errs = append(errs, fmt.Sprintf("invalid Redfish httpTimeout: %s can't be negative", c.Experimental.Platform.Redfish.HTTPTimeout))
			}
		}

		errs = append(errs, validateDCGMEndpoint(c.Experimental.GPU.DCGMEndpoint)...)
		if c.Experimental.GPU.MetricsCacheTTL != nil && *c.Experimental.GPU.MetricsCacheTTL < 0 {
			errs = append(errs, fmt.Sprintf("invalid gpu metrics cache TTL: %s can't be negative", *c.Experimental.GPU.MetricsCacheTTL))
		}
	}

	return errs
}

func canReadDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}

	defer func() {
		// ignored on purpose
		_ = f.Close()
	}()

	_, err = f.ReadDir(1)
	if err != nil {
		return err
	}

	return nil
}

func canReadFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}

	defer func() {
		// ignored on purpose
		_ = f.Close()
	}()
	buf := make([]byte, 8)
	_, err = f.Read(buf)
	if err != nil {
		return err
	}

	return nil
}

func validateListenAddress(addr string) error {
	if addr == "" {
		return fmt.Errorf("address cannot be empty")
	}

	// Use Go's standard library to parse host:port
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid address format: %w", err)
	}

	// Validate port (host can be empty for listening on all interfaces)
	if err := validatePort(port); err != nil {
		return err
	}

	return nil
}

func validatePort(port string) error {
	portNum, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("port must be numeric, got %s", port)
	}

	if portNum < 1 || portNum > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", portNum)
	}
	return nil
}

// validateDCGMEndpoint validates the DCGM endpoint URL if set.
// Empty endpoint is valid (auto-discovery will be used).
func validateDCGMEndpoint(endpoint string) []string {
	if endpoint == "" {
		return nil
	}

	var errs []string
	ep := strings.TrimSpace(endpoint)

	u, err := url.Parse(ep)
	if err != nil {
		return []string{fmt.Sprintf("invalid dcgmEndpoint: %s", err)}
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		errs = append(errs, fmt.Sprintf("dcgmEndpoint scheme must be http or https, got %q", u.Scheme))
	}
	if u.Host == "" {
		errs = append(errs, "dcgmEndpoint must include a host")
	}
	if u.User != nil {
		errs = append(errs, "dcgmEndpoint must not contain credentials")
	}
	if strings.ContainsRune(ep, '\\') {
		errs = append(errs, "dcgmEndpoint must not contain backslashes")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		errs = append(errs, "dcgmEndpoint must not contain query string or fragment")
	}

	// Validate port if present
	if _, port, err := net.SplitHostPort(u.Host); err == nil {
		if err := validatePort(port); err != nil {
			errs = append(errs, fmt.Sprintf("dcgmEndpoint: %s", err))
		}
	}

	return errs
}

func (c *Config) String() string {
	// Redact credentials embedded in the Prometheus power baseURL without
	// modifying the original config
	redacted := *c
	if c.Experimental != nil {
		exp := *c.Experimental
		exp.PrometheusPower.BaseURL = RedactURL(exp.PrometheusPower.BaseURL)
		redacted.Experimental = &exp
	}

	bytes, err := yaml.Marshal(&redacted)
	if err == nil {
		return string(bytes)
	}
	// NOTE:  this code path should not happen but if it does (i.e if yaml marshal) fails
	// for some reason, manually build the string
	return c.manualString()
}

func (c *Config) manualString() string {
	cfgs := []struct {
		Name  string
		Value string
	}{
		{LogLevelFlag, c.Log.Level},
		{LogFormatFlag, c.Log.Format},
		{HostSysFSFlag, c.Host.SysFS},
		{HostProcFSFlag, c.Host.ProcFS},
		{MonitorIntervalFlag, c.Monitor.Interval.String()},
		{MonitorStaleness, c.Monitor.Staleness.String()},
		{MonitorMaxTerminatedFlag, fmt.Sprintf("%d", c.Monitor.MaxTerminated)},
		{CpuPreferredMeters, strings.Join(c.Cpu.PreferredMeters, ", ")},
		{RaplZones, strings.Join(c.Rapl.Zones, ", ")},
		{ExporterStdoutEnabledFlag, fmt.Sprintf("%v", c.Exporter.Stdout.Enabled)},
		{ExporterStdoutIntervalFlag, c.Exporter.Stdout.Interval.String()},
		{ExporterPrometheusEnabledFlag, fmt.Sprintf("%v", c.Exporter.Prometheus.Enabled)},
		{ExporterPrometheusDebugCollectors, strings.Join(c.Exporter.Prometheus.DebugCollectors, ", ")},
		{ExporterPrometheusMetricsFlag, c.Exporter.Prometheus.MetricsLevel.String()},
		{pprofEnabledFlag, fmt.Sprintf("%v", c.Debug.Pprof.Enabled)},
		{KubeConfigFlag, fmt.Sprintf("%v", c.Kube.Config)},
	}
	sb := strings.Builder{}

	for _, cfg := range cfgs {
		sb.WriteString(cfg.Name)
		sb.WriteString(": ")
		sb.WriteString(cfg.Value)
		sb.WriteString("\n")
	}

	return sb.String()
}

// RedactURL returns rawURL with any userinfo password masked so it can be
// logged safely. Unparsable URLs are fully masked since they may still
// contain credentials.
func RedactURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<redacted: unparsable URL>"
	}
	return u.Redacted()
}
