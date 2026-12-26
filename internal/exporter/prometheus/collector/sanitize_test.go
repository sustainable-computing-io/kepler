// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package collector

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/procfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sustainable-computing-io/kepler/config"
	"github.com/sustainable-computing-io/kepler/internal/device"
	"github.com/sustainable-computing-io/kepler/internal/monitor"
	"github.com/sustainable-computing-io/kepler/internal/platform/redfish"
	"github.com/sustainable-computing-io/kepler/internal/resource"
)

func TestSanitizeLabelValue(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty", input: "", want: ""},
		{name: "valid ascii", input: "kepler-node-1", want: "kepler-node-1"},
		{name: "valid multibyte utf8", input: "日本語-αβγ", want: "日本語-αβγ"},
		{name: "single invalid byte", input: "app\xff", want: "app\uFFFD"},
		{name: "consecutive invalid bytes collapse", input: "a\xff\xfe\x80b", want: "a\uFFFDb"},
		{name: "literal replacement next to invalid byte", input: "a\uFFFD\xffb", want: "a\uFFFD\uFFFDb"},
		{name: "15-byte mid-rune truncated comm", input: "worker-日本語"[:15], want: "worker-日本\uFFFD"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sanitizeLabelValue(tt.input)
			assert.Equal(t, tt.want, got)
			assert.True(t, utf8.ValidString(got))
			assert.Equal(t, got, sanitizeLabelValue(got))
		})
	}
}

func scrapeSanitizedRegistry(t *testing.T, registry *prometheus.Registry) string {
	t.Helper()

	families, err := registry.Gather()
	require.NoError(t, err)
	for _, mf := range families {
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				assert.True(t, utf8.ValidString(lp.GetValue()),
					"metric %s label %s is not valid UTF-8", mf.GetName(), lp.GetName())
			}
		}
	}

	handler := promhttp.HandlerFor(registry, promhttp.HandlerOpts{
		EnableOpenMetrics: true,
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code, "scrape failed: %s", rec.Body.String())
	return rec.Body.String()
}

func TestPowerCollectorSanitizesInvalidUTF8Labels(t *testing.T) {
	t.Run("variable labels", func(t *testing.T) {
		badZone := device.NewMockRaplZone("pkg\xff", 0, "/sys/\xfe", 1000*device.Joule)

		snapshot := monitor.NewSnapshot()
		snapshot.Node.UsageRatio = 0.5
		snapshot.Node.Zones[badZone] = monitor.NodeUsage{
			EnergyTotal:       100 * device.Joule,
			ActiveEnergyTotal: 60 * device.Joule,
			IdleEnergyTotal:   40 * device.Joule,
			Power:             10 * device.Watt,
			ActivePower:       6 * device.Watt,
			IdlePower:         4 * device.Watt,
		}

		snapshot.Processes["101"] = &monitor.Process{
			PID:              101,
			StartTime:        100,
			Comm:             "run\xff",
			Exe:              "/bin/\xfe",
			Type:             resource.ContainerProcess,
			CPUTotalTime:     12.5,
			ContainerID:      "cid\x80",
			VirtualMachineID: "vmid\xff",
			GPUPower:         5,
			GPUEnergyTotal:   10 * device.Joule,
			Zones:            monitor.ZoneUsageMap{badZone: {EnergyTotal: 15 * device.Joule, Power: 2 * device.Watt}},
		}
		snapshot.TerminatedProcesses["202:100"] = &monitor.Process{
			PID:          202,
			StartTime:    100,
			Comm:         "done\xff\xfe",
			Exe:          "/usr/bin/done",
			Type:         resource.RegularProcess,
			CPUTotalTime: 4,
			Zones:        monitor.ZoneUsageMap{badZone: {EnergyTotal: 8 * device.Joule, Power: 1 * device.Watt}},
		}

		snapshot.Containers["c\xff"] = &monitor.Container{
			ID:             "c\xff",
			Name:           "cname\xfe",
			Runtime:        resource.DockerRuntime,
			PodID:          "pid\x80",
			CPUTotalTime:   30,
			GPUPower:       4,
			GPUEnergyTotal: 8 * device.Joule,
			Zones:          monitor.ZoneUsageMap{badZone: {EnergyTotal: 20 * device.Joule, Power: 2 * device.Watt}},
		}

		snapshot.VirtualMachines["v\xff"] = &monitor.VirtualMachine{
			ID:         "v\xff",
			Name:       "vname\xfe",
			Hypervisor: resource.KVMHypervisor,
			Zones:      monitor.ZoneUsageMap{badZone: {EnergyTotal: 25 * device.Joule, Power: 3 * device.Watt}},
		}

		snapshot.Pods["p\xff"] = &monitor.Pod{
			ID:             "p\xff",
			Name:           "pname\xfe",
			Namespace:      "ns\x80",
			GPUPower:       6,
			GPUEnergyTotal: 12 * device.Joule,
			Zones:          monitor.ZoneUsageMap{badZone: {EnergyTotal: 35 * device.Joule, Power: 4 * device.Watt}},
		}

		snapshot.GPUStats = []monitor.GPUDeviceStats{
			{
				DeviceIndex:       0,
				UUID:              "GPU-\xff",
				Name:              "RTX-\xfe",
				Vendor:            "nv\x80",
				TotalPower:        100,
				IdlePower:         20,
				ActivePower:       80,
				EnergyTotal:       200 * device.Joule,
				ActiveEnergyTotal: 160 * device.Joule,
				IdleEnergyTotal:   40 * device.Joule,
			},
		}

		mockMonitor := NewMockPowerMonitor()
		mockMonitor.On("Snapshot").Return(snapshot, nil)
		logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
		col := NewPowerCollector(mockMonitor, "test-node", logger, config.MetricsLevelAll)
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		mockMonitor.TriggerUpdate()
		require.Eventually(t, col.isReady, time.Second, time.Millisecond)

		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_node_cpu_watts",
			map[string]string{"node_name": "test-node", "zone": "pkg\uFFFD", "path": "/sys/\uFFFD"}, 10)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_seconds_total",
			map[string]string{"pid": "101", "comm": "run\uFFFD", "exe": "/bin/\uFFFD", "type": "container", "container_id": "cid\uFFFD", "vm_id": "vmid\uFFFD"}, 12.5)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "101", "comm": "run\uFFFD", "state": "running", "zone": "pkg\uFFFD"}, 15)
		assertMetricLabelValues(t, registry, "kepler_process_gpu_watts",
			map[string]string{"pid": "101", "comm": "run\uFFFD", "state": "running"}, 5)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_seconds_total",
			map[string]string{"pid": "202", "comm": "done\uFFFD"}, 4)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "202", "comm": "done\uFFFD", "state": "terminated", "zone": "pkg\uFFFD"}, 8)
		assertMetricLabelValues(t, registry, "kepler_container_cpu_seconds_total",
			map[string]string{"container_id": "c\uFFFD", "container_name": "cname\uFFFD", "runtime": "docker", "pod_id": "pid\uFFFD"}, 30)
		assertMetricLabelValues(t, registry, "kepler_vm_cpu_watts",
			map[string]string{"vm_id": "v\uFFFD", "vm_name": "vname\uFFFD", "hypervisor": "kvm"}, 3)
		assertMetricLabelValues(t, registry, "kepler_pod_gpu_watts",
			map[string]string{"pod_id": "p\uFFFD", "pod_name": "pname\uFFFD", "pod_namespace": "ns\uFFFD"}, 6)
		assertMetricLabelValues(t, registry, "kepler_node_gpu_watts",
			map[string]string{"gpu_uuid": "GPU-\uFFFD", "gpu_name": "RTX-\uFFFD", "vendor": "nv\uFFFD"}, 100)

		mockMonitor.AssertExpectations(t)
	})

	t.Run("invalid node_name const label", func(t *testing.T) {
		snapshot := monitor.NewSnapshot()
		snapshot.Node.UsageRatio = 0.25

		mockMonitor := NewMockPowerMonitor()
		mockMonitor.On("Snapshot").Return(snapshot, nil)
		logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
		col := NewPowerCollector(mockMonitor, "node\xff", logger, config.MetricsLevelNode)
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		mockMonitor.TriggerUpdate()
		require.Eventually(t, col.isReady, time.Second, time.Millisecond)

		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_node_cpu_usage_ratio",
			map[string]string{"node_name": "node\uFFFD"}, 0.25)
		mockMonitor.AssertExpectations(t)
	})
}

func TestOtherCollectorsSanitizeInvalidUTF8Labels(t *testing.T) {
	t.Run("platform collector", func(t *testing.T) {
		provider := &mockRedfishDataProvider{
			nodeName: "test-node",
			bmcID:    "test-bmc",
			powerReading: &redfish.PowerReading{
				Timestamp: time.Now(),
				Chassis: []redfish.Chassis{
					{
						ID: "chassis\x80",
						Readings: []redfish.Reading{
							{
								SourceID:   "src\xff",
								SourceName: "name\xfe",
								SourceType: redfish.SourceType("stype\x80"),
								Power:      100 * device.Watt,
							},
						},
					},
				},
			},
		}
		col, err := NewRedfishCollector(provider, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
		require.NoError(t, err)
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_platform_watts",
			map[string]string{
				"node_name":   "test-node",
				"bmc_id":      "test-bmc",
				"chassis_id":  "chassis\uFFFD",
				"source_id":   "src\uFFFD",
				"source_name": "name\uFFFD",
				"source_type": "stype\uFFFD",
			}, 100)
	})

	t.Run("platform collector static metadata", func(t *testing.T) {
		provider := &mockRedfishDataProvider{
			nodeName: "node\xff",
			bmcID:    "bmc\xfe",
			powerReading: &redfish.PowerReading{
				Timestamp: time.Now(),
				Chassis: []redfish.Chassis{
					{
						ID: "chassis-1",
						Readings: []redfish.Reading{
							{
								SourceID:   "src-1",
								SourceName: "name-1",
								SourceType: redfish.PowerControlSource,
								Power:      50 * device.Watt,
							},
						},
					},
				},
			},
		}
		col, err := NewRedfishCollector(provider, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
		require.NoError(t, err)
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_platform_watts",
			map[string]string{"node_name": "node\uFFFD", "bmc_id": "bmc\uFFFD"}, 50)
	})

	t.Run("gpu info collector", func(t *testing.T) {
		mockPM := NewMockPowerMonitor()
		snapshot := monitor.NewSnapshot()
		snapshot.GPUStats = []monitor.GPUDeviceStats{
			{
				DeviceIndex: 0,
				UUID:        "uuid\xff",
				Name:        "gpu\xfe",
				Vendor:      "vendor\x80",
			},
		}
		mockPM.On("Snapshot").Return(snapshot, nil)
		col := NewGPUInfoCollector(mockPM, "test-node")
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_node_gpu_info",
			map[string]string{
				"node_name": "test-node",
				"gpu_uuid":  "uuid\uFFFD",
				"gpu_name":  "gpu\uFFFD",
				"vendor":    "vendor\uFFFD",
			}, 1)
		mockPM.AssertExpectations(t)
	})

	t.Run("gpu info collector invalid node_name", func(t *testing.T) {
		mockPM := NewMockPowerMonitor()
		snapshot := monitor.NewSnapshot()
		snapshot.GPUStats = []monitor.GPUDeviceStats{
			{DeviceIndex: 0, UUID: "GPU-1", Name: "A100", Vendor: "nvidia"},
		}
		mockPM.On("Snapshot").Return(snapshot, nil)
		col := NewGPUInfoCollector(mockPM, "node\xff")
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_node_gpu_info",
			map[string]string{"node_name": "node\uFFFD", "gpu_uuid": "GPU-1"}, 1)
		mockPM.AssertExpectations(t)
	})

	t.Run("cpu info collector", func(t *testing.T) {
		mockFS := &mockProcFS{
			cpuInfoFunc: func() ([]procfs.CPUInfo, error) {
				return []procfs.CPUInfo{
					{
						Processor:  0,
						VendorID:   "vendor\xff",
						ModelName:  "model\xfe",
						PhysicalID: "phys\x80",
						CoreID:     "core\xff",
					},
				}, nil
			},
		}
		col := newCPUInfoCollectorWithFS(mockFS, "test-node")
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_node_cpu_info",
			map[string]string{
				"node_name":   "test-node",
				"vendor_id":   "vendor\uFFFD",
				"model_name":  "model\uFFFD",
				"physical_id": "phys\uFFFD",
				"core_id":     "core\uFFFD",
			}, 1)
	})

	t.Run("cpu info collector invalid node_name", func(t *testing.T) {
		mockFS := &mockProcFS{
			cpuInfoFunc: func() ([]procfs.CPUInfo, error) {
				return []procfs.CPUInfo{
					{Processor: 0, VendorID: "GenuineIntel", ModelName: "Xeon", PhysicalID: "0", CoreID: "0"},
				}, nil
			},
		}
		col := newCPUInfoCollectorWithFS(mockFS, "node\xff")
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_node_cpu_info",
			map[string]string{"node_name": "node\uFFFD", "vendor_id": "GenuineIntel"}, 1)
	})
}

func TestPowerCollectorDeduplicatesSanitizedProcessLabels(t *testing.T) {
	pkgZone := device.NewMockRaplZone("package", 0, "/sys/pkg", 1000*device.Joule)
	dramZone := device.NewMockRaplZone("dram", 1, "/sys/dram", 1000*device.Joule)

	t.Run("reused PID running wins over terminated", func(t *testing.T) {
		snapshot := monitor.NewSnapshot()
		snapshot.Processes["4001"] = &monitor.Process{
			PID:          4001,
			StartTime:    200,
			Comm:         "worker\xfe",
			Exe:          "/bin/worker",
			Type:         resource.RegularProcess,
			CPUTotalTime: 7,
			Zones:        monitor.ZoneUsageMap{pkgZone: {EnergyTotal: 30 * device.Joule, Power: 6 * device.Watt}},
		}
		snapshot.TerminatedProcesses["4001:100"] = &monitor.Process{
			PID:          4001,
			StartTime:    100,
			Comm:         "worker\xff",
			Exe:          "/bin/worker",
			Type:         resource.RegularProcess,
			CPUTotalTime: 20,
			Zones:        monitor.ZoneUsageMap{pkgZone: {EnergyTotal: 15 * device.Joule, Power: 2 * device.Watt}},
		}

		mockMonitor := NewMockPowerMonitor()
		mockMonitor.On("Snapshot").Return(snapshot, nil)
		logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
		col := NewPowerCollector(mockMonitor, "test-node", logger, config.MetricsLevelProcess)
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		mockMonitor.TriggerUpdate()
		require.Eventually(t, col.isReady, time.Second, time.Millisecond)

		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_seconds_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "exe": "/bin/worker"}, 7)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "state": "running", "zone": "package"}, 30)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "state": "terminated", "zone": "package"}, 15)
		mockMonitor.AssertExpectations(t)
	})

	t.Run("reused PID merges colliding terminated lifetimes", func(t *testing.T) {
		older := &monitor.Process{
			PID:            4001,
			StartTime:      100,
			Comm:           "worker\xff",
			Exe:            "/bin/worker",
			Type:           resource.RegularProcess,
			CPUTotalTime:   20,
			GPUPower:       5,
			GPUEnergyTotal: 10 * device.Joule,
			Zones: monitor.ZoneUsageMap{
				pkgZone:  {EnergyTotal: 15 * device.Joule, Power: 2 * device.Watt},
				dramZone: {EnergyTotal: 4 * device.Joule, Power: 1 * device.Watt},
			},
		}
		newer := &monitor.Process{
			PID:            4001,
			StartTime:      200,
			Comm:           "worker\xfe",
			Exe:            "/bin/worker",
			Type:           resource.RegularProcess,
			CPUTotalTime:   7,
			GPUPower:       3,
			GPUEnergyTotal: 25 * device.Joule,
			Zones: monitor.ZoneUsageMap{
				pkgZone: {EnergyTotal: 30 * device.Joule, Power: 6 * device.Watt},
			},
		}
		snapshot := monitor.NewSnapshot()
		snapshot.TerminatedProcesses["4001:100"] = older
		snapshot.TerminatedProcesses["4001:200"] = newer
		before := snapshot.Clone()

		mockMonitor := NewMockPowerMonitor()
		mockMonitor.On("Snapshot").Return(snapshot, nil)
		logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
		col := NewPowerCollector(mockMonitor, "test-node", logger, config.MetricsLevelProcess)
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		mockMonitor.TriggerUpdate()
		require.Eventually(t, col.isReady, time.Second, time.Millisecond)

		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_seconds_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "exe": "/bin/worker"}, 7)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "state": "terminated", "zone": "package"}, 45)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_watts",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "state": "terminated", "zone": "package"}, 6)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "state": "terminated", "zone": "dram"}, 4)
		assertMetricLabelValues(t, registry, "kepler_process_gpu_joules_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "state": "terminated"}, 35)
		assertMetricLabelValues(t, registry, "kepler_process_gpu_watts",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "state": "terminated"}, 3)
		assert.Equal(t, before, snapshot)
		mockMonitor.AssertExpectations(t)
	})

	t.Run("reused PID with distinct sanitized labels stays separate", func(t *testing.T) {
		snapshot := monitor.NewSnapshot()
		snapshot.Processes["4001"] = &monitor.Process{
			PID:          4001,
			StartTime:    200,
			Comm:         "worker\xfe",
			Exe:          "/bin/worker",
			Type:         resource.RegularProcess,
			CPUTotalTime: 7,
			Zones:        monitor.ZoneUsageMap{pkgZone: {EnergyTotal: 30 * device.Joule, Power: 6 * device.Watt}},
		}
		snapshot.TerminatedProcesses["4001:100"] = &monitor.Process{
			PID:          4001,
			StartTime:    100,
			Comm:         "other\xff",
			Exe:          "/bin/other",
			Type:         resource.RegularProcess,
			CPUTotalTime: 11,
			Zones:        monitor.ZoneUsageMap{pkgZone: {EnergyTotal: 12 * device.Joule, Power: 2 * device.Watt}},
		}
		snapshot.TerminatedProcesses["4002:100"] = &monitor.Process{
			PID:          4002,
			StartTime:    100,
			Comm:         "worker\xff",
			Exe:          "/bin/worker",
			Type:         resource.RegularProcess,
			CPUTotalTime: 13,
			Zones:        monitor.ZoneUsageMap{pkgZone: {EnergyTotal: 18 * device.Joule, Power: 3 * device.Watt}},
		}

		mockMonitor := NewMockPowerMonitor()
		mockMonitor.On("Snapshot").Return(snapshot, nil)
		logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
		col := NewPowerCollector(mockMonitor, "test-node", logger, config.MetricsLevelProcess)
		registry := prometheus.NewPedanticRegistry()
		require.NoError(t, registry.Register(col))
		mockMonitor.TriggerUpdate()
		require.Eventually(t, col.isReady, time.Second, time.Millisecond)

		scrapeSanitizedRegistry(t, registry)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_seconds_total",
			map[string]string{"pid": "4001", "comm": "worker\uFFFD", "exe": "/bin/worker"}, 7)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_seconds_total",
			map[string]string{"pid": "4001", "comm": "other\uFFFD", "exe": "/bin/other"}, 11)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_seconds_total",
			map[string]string{"pid": "4002", "comm": "worker\uFFFD", "exe": "/bin/worker"}, 13)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "4001", "comm": "other\uFFFD", "state": "terminated", "zone": "package"}, 12)
		assertMetricLabelValues(t, registry, "kepler_process_cpu_joules_total",
			map[string]string{"pid": "4002", "comm": "worker\uFFFD", "state": "terminated", "zone": "package"}, 18)
		mockMonitor.AssertExpectations(t)
	})
}

func TestMergeProcessUsageOrderIndependent(t *testing.T) {
	pkgZone := device.NewMockRaplZone("package", 0, "/sys/pkg", 1000*device.Joule)
	older := &monitor.Process{
		PID:            4001,
		StartTime:      100,
		Comm:           "worker\xff",
		CPUTotalTime:   20,
		GPUPower:       5,
		GPUEnergyTotal: 10 * device.Joule,
		Zones:          monitor.ZoneUsageMap{pkgZone: {EnergyTotal: 15 * device.Joule, Power: 2 * device.Watt}},
	}
	newer := &monitor.Process{
		PID:            4001,
		StartTime:      200,
		Comm:           "worker\xfe",
		CPUTotalTime:   7,
		GPUPower:       3,
		GPUEnergyTotal: 25 * device.Joule,
		Zones:          monitor.ZoneUsageMap{pkgZone: {EnergyTotal: 30 * device.Joule, Power: 6 * device.Watt}},
	}
	olderCopy := older.Clone()
	newerCopy := newer.Clone()

	for _, pair := range [][2]*monitor.Process{{older, newer}, {newer, older}} {
		merged := mergeProcessUsage(pair[0], pair[1])
		assert.Equal(t, uint64(200), merged.StartTime)
		assert.Equal(t, float64(7), merged.CPUTotalTime)
		assert.Equal(t, float64(3), merged.GPUPower)
		assert.Equal(t, 35*device.Joule, merged.GPUEnergyTotal)
		assert.Equal(t, 45*device.Joule, merged.Zones[pkgZone].EnergyTotal)
		assert.Equal(t, 6*device.Watt, merged.Zones[pkgZone].Power)
		assert.Equal(t, olderCopy, older)
		assert.Equal(t, newerCopy, newer)
	}
}
