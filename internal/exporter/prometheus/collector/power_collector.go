// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package collector

import (
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sustainable-computing-io/kepler/config"
	"github.com/sustainable-computing-io/kepler/internal/monitor"
)

const nodeNameLabel = "node_name"

type PowerDataProvider = monitor.PowerDataProvider

// PowerCollector combines Node, Process, and Container collectors to ensure data consistency
// by fetching all data in a single atomic operation during collection
type PowerCollector struct {
	pm           PowerDataProvider
	logger       *slog.Logger
	metricsLevel config.Level

	// Lock to ensure thread safety during collection
	mutex sync.RWMutex

	// Node power metrics
	ready                   bool
	nodeCPUJoulesDescriptor *prometheus.Desc
	nodeCPUWattsDescriptor  *prometheus.Desc

	// Node power attribution as active and idle
	nodeCPUActiveWattsDesc  *prometheus.Desc
	nodeCPUActiveJoulesDesc *prometheus.Desc

	nodeCPUIdleWattsDesc  *prometheus.Desc
	nodeCPUIdleJoulesDesc *prometheus.Desc

	nodeCPUUsageRatioDescriptor *prometheus.Desc

	// Process power metrics
	processCPUJoulesDescriptor *prometheus.Desc
	processCPUWattsDescriptor  *prometheus.Desc
	processCPUTimeDescriptor   *prometheus.Desc
	processGPUWattsDescriptor  *prometheus.Desc
	processGPUJoulesDescriptor *prometheus.Desc

	// Container power metrics
	containerCPUJoulesDescriptor *prometheus.Desc
	containerCPUWattsDescriptor  *prometheus.Desc
	containerCPUTimeDescriptor   *prometheus.Desc
	containerGPUWattsDescriptor  *prometheus.Desc
	containerGPUJoulesDescriptor *prometheus.Desc

	// Virtual Machine power metrics
	vmCPUJoulesDescriptor *prometheus.Desc
	vmCPUWattsDescriptor  *prometheus.Desc

	// Pod power metrics
	podCPUJoulesDescriptor *prometheus.Desc
	podCPUWattsDescriptor  *prometheus.Desc
	podGPUWattsDescriptor  *prometheus.Desc
	podGPUJoulesDescriptor *prometheus.Desc

	// GPU device power metrics
	gpuTotalWattsDescriptor   *prometheus.Desc
	gpuIdleWattsDescriptor    *prometheus.Desc
	gpuActiveWattsDescriptor  *prometheus.Desc
	gpuJoulesDescriptor       *prometheus.Desc
	gpuActiveJoulesDescriptor *prometheus.Desc
	gpuIdleJoulesDescriptor   *prometheus.Desc
}

func joulesDesc(level, device, nodeName string, labels []string) *prometheus.Desc {
	return prometheus.NewDesc(
		prometheus.BuildFQName(keplerNS, level, device+"_joules_total"),
		fmt.Sprintf("Energy consumption of %s at %s level in joules", device, level),
		labels, prometheus.Labels{nodeNameLabel: nodeName})
}

func wattsDesc(level, device, nodeName string, labels []string) *prometheus.Desc {
	return prometheus.NewDesc(
		prometheus.BuildFQName(keplerNS, level, device+"_watts"),
		fmt.Sprintf("Power consumption of %s at %s level in watts", device, level),
		labels, prometheus.Labels{nodeNameLabel: nodeName})
}

func deviceStateJoulesDesc(level, device, state, nodeName string, labels []string) *prometheus.Desc {
	return prometheus.NewDesc(
		prometheus.BuildFQName(keplerNS, level, fmt.Sprintf("%s_%s_joules_total", device, state)),
		fmt.Sprintf("Energy consumption of %s in %s state at %s level in joules", device, state, level),
		labels, prometheus.Labels{nodeNameLabel: nodeName})
}

func deviceStateWattsDesc(level, device, state, nodeName string, labels []string) *prometheus.Desc {
	return prometheus.NewDesc(
		prometheus.BuildFQName(keplerNS, level, fmt.Sprintf("%s_%s_watts", device, state)),
		fmt.Sprintf("Power consumption of %s in %s state at %s level in watts", device, state, level),
		labels, prometheus.Labels{nodeNameLabel: nodeName})
}

func timeDesc(level, device, nodeName string, labels []string) *prometheus.Desc {
	return prometheus.NewDesc(
		prometheus.BuildFQName(keplerNS, level, device+"_seconds_total"),
		fmt.Sprintf("Total user and system time of %s at %s level in seconds", device, level),
		labels, prometheus.Labels{nodeNameLabel: nodeName})
}

// NewPowerCollector creates a collector that provides consistent metrics
// by fetching all data in a single snapshot during collection
func NewPowerCollector(monitor PowerDataProvider, nodeName string, logger *slog.Logger, metricsLevel config.Level) *PowerCollector {
	const (
		// these labels should remain the same across all descriptors to ease querying
		zone   = "zone"
		cntrID = "container_id"
		vmID   = "vm_id"
		podID  = "pod_id"
	)

	nodeName = sanitizeLabelValue(nodeName)

	c := &PowerCollector{
		pm:           monitor,
		logger:       logger.With("collector", "power"),
		metricsLevel: metricsLevel,

		nodeCPUJoulesDescriptor: joulesDesc("node", "cpu", nodeName, []string{zone, "path"}),
		nodeCPUWattsDescriptor:  wattsDesc("node", "cpu", nodeName, []string{zone, "path"}),

		nodeCPUActiveJoulesDesc: deviceStateJoulesDesc("node", "cpu", "active", nodeName, []string{zone, "path"}),
		nodeCPUIdleJoulesDesc:   deviceStateJoulesDesc("node", "cpu", "idle", nodeName, []string{zone, "path"}),

		nodeCPUActiveWattsDesc: deviceStateWattsDesc("node", "cpu", "active", nodeName, []string{zone, "path"}),
		nodeCPUIdleWattsDesc:   deviceStateWattsDesc("node", "cpu", "idle", nodeName, []string{zone, "path"}),

		nodeCPUUsageRatioDescriptor: prometheus.NewDesc(
			prometheus.BuildFQName(keplerNS, "node", "cpu_usage_ratio"),
			"CPU usage ratio of a node (value between 0.0 and 1.0)",
			nil, prometheus.Labels{nodeNameLabel: nodeName}),

		processCPUJoulesDescriptor: joulesDesc("process", "cpu", nodeName, []string{"pid", "comm", "exe", "type", "state", cntrID, vmID, zone}),
		processCPUWattsDescriptor:  wattsDesc("process", "cpu", nodeName, []string{"pid", "comm", "exe", "type", "state", cntrID, vmID, zone}),
		processCPUTimeDescriptor:   timeDesc("process", "cpu", nodeName, []string{"pid", "comm", "exe", "type", cntrID, vmID}),
		processGPUJoulesDescriptor: joulesDesc("process", "gpu", nodeName, []string{"pid", "comm", "exe", "type", "state", cntrID, vmID}),
		processGPUWattsDescriptor:  wattsDesc("process", "gpu", nodeName, []string{"pid", "comm", "exe", "type", "state", cntrID, vmID}),

		containerCPUJoulesDescriptor: joulesDesc("container", "cpu", nodeName, []string{cntrID, "container_name", "runtime", "state", zone, podID}),
		containerCPUWattsDescriptor:  wattsDesc("container", "cpu", nodeName, []string{cntrID, "container_name", "runtime", "state", zone, podID}),
		containerCPUTimeDescriptor:   timeDesc("container", "cpu", nodeName, []string{cntrID, "container_name", "runtime", "state", podID}),
		containerGPUJoulesDescriptor: joulesDesc("container", "gpu", nodeName, []string{cntrID, "container_name", "runtime", "state", podID}),
		containerGPUWattsDescriptor:  wattsDesc("container", "gpu", nodeName, []string{cntrID, "container_name", "runtime", "state", podID}),

		vmCPUJoulesDescriptor: joulesDesc("vm", "cpu", nodeName, []string{vmID, "vm_name", "hypervisor", "state", zone}),
		vmCPUWattsDescriptor:  wattsDesc("vm", "cpu", nodeName, []string{vmID, "vm_name", "hypervisor", "state", zone}),

		podCPUJoulesDescriptor: joulesDesc("pod", "cpu", nodeName, []string{podID, "pod_name", "pod_namespace", "state", zone}),
		podCPUWattsDescriptor:  wattsDesc("pod", "cpu", nodeName, []string{podID, "pod_name", "pod_namespace", "state", zone}),
		podGPUJoulesDescriptor: joulesDesc("pod", "gpu", nodeName, []string{podID, "pod_name", "pod_namespace", "state"}),
		podGPUWattsDescriptor:  wattsDesc("pod", "gpu", nodeName, []string{podID, "pod_name", "pod_namespace", "state"}),

		// GPU device power metrics (node-level)
		gpuTotalWattsDescriptor: prometheus.NewDesc(
			prometheus.BuildFQName(keplerNS, "node", "gpu_watts"),
			"Total GPU power consumption in watts",
			[]string{"gpu", "gpu_uuid", "gpu_name", "vendor"}, prometheus.Labels{nodeNameLabel: nodeName}),
		gpuIdleWattsDescriptor: prometheus.NewDesc(
			prometheus.BuildFQName(keplerNS, "node", "gpu_idle_watts"),
			"GPU idle power (auto-detected minimum) in watts",
			[]string{"gpu", "gpu_uuid", "gpu_name", "vendor"}, prometheus.Labels{nodeNameLabel: nodeName}),
		gpuActiveWattsDescriptor: prometheus.NewDesc(
			prometheus.BuildFQName(keplerNS, "node", "gpu_active_watts"),
			"GPU active power (total - idle) in watts",
			[]string{"gpu", "gpu_uuid", "gpu_name", "vendor"}, prometheus.Labels{nodeNameLabel: nodeName}),
		gpuJoulesDescriptor:       joulesDesc("node", "gpu", nodeName, []string{"gpu", "gpu_uuid", "gpu_name", "vendor"}),
		gpuActiveJoulesDescriptor: deviceStateJoulesDesc("node", "gpu", "active", nodeName, []string{"gpu", "gpu_uuid", "gpu_name", "vendor"}),
		gpuIdleJoulesDescriptor:   deviceStateJoulesDesc("node", "gpu", "idle", nodeName, []string{"gpu", "gpu_uuid", "gpu_name", "vendor"}),
	}

	go c.waitForData()

	return c
}

func (c *PowerCollector) waitForData() {
	<-c.pm.DataChannel()
	c.mutex.Lock()
	c.ready = true
	c.mutex.Unlock()
}

// Describe implements the prometheus.Collector interface
func (c *PowerCollector) Describe(ch chan<- *prometheus.Desc) {
	// node
	if c.metricsLevel.IsNodeEnabled() {
		ch <- c.nodeCPUJoulesDescriptor
		ch <- c.nodeCPUWattsDescriptor
		ch <- c.nodeCPUUsageRatioDescriptor
		// node cpu active
		ch <- c.nodeCPUActiveJoulesDesc
		ch <- c.nodeCPUActiveWattsDesc
		// node cpu idle
		ch <- c.nodeCPUIdleJoulesDesc
		ch <- c.nodeCPUIdleWattsDesc
	}

	// process
	if c.metricsLevel.IsProcessEnabled() {
		ch <- c.processCPUJoulesDescriptor
		ch <- c.processCPUWattsDescriptor
		ch <- c.processCPUTimeDescriptor
		ch <- c.processGPUJoulesDescriptor
		ch <- c.processGPUWattsDescriptor
	}

	// container
	if c.metricsLevel.IsContainerEnabled() {
		ch <- c.containerCPUJoulesDescriptor
		ch <- c.containerCPUWattsDescriptor
		ch <- c.containerCPUTimeDescriptor
		ch <- c.containerGPUJoulesDescriptor
		ch <- c.containerGPUWattsDescriptor
	}

	// vm
	if c.metricsLevel.IsVMEnabled() {
		ch <- c.vmCPUJoulesDescriptor
		ch <- c.vmCPUWattsDescriptor
	}

	// pod
	if c.metricsLevel.IsPodEnabled() {
		ch <- c.podCPUJoulesDescriptor
		ch <- c.podCPUWattsDescriptor
		ch <- c.podGPUJoulesDescriptor
		ch <- c.podGPUWattsDescriptor
	}

	// GPU device power metrics (node-level)
	if c.metricsLevel.IsNodeEnabled() {
		ch <- c.gpuTotalWattsDescriptor
		ch <- c.gpuIdleWattsDescriptor
		ch <- c.gpuActiveWattsDescriptor
		ch <- c.gpuJoulesDescriptor
		ch <- c.gpuActiveJoulesDescriptor
		ch <- c.gpuIdleJoulesDescriptor
	}
}

func (c *PowerCollector) isReady() bool {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	return c.ready
}

// Collect implements the prometheus.Collector interface
func (c *PowerCollector) Collect(ch chan<- prometheus.Metric) {
	if !c.isReady() {
		c.logger.Debug("Collect called before monitor is ready")
		return
	}

	started := time.Now()
	c.logger.Info("Collecting unified power data")
	defer func() {
		c.logger.Info("Collected unified power data", "duration", time.Since(started))
	}()

	snapshot, err := c.pm.Snapshot() // snapshot is thread-safe
	if err != nil {
		c.logger.Error("Failed to collect power data", "error", err)
		return
	}

	if c.metricsLevel.IsNodeEnabled() {
		c.collectNodeMetrics(ch, snapshot.Node)
	}

	if c.metricsLevel.IsProcessEnabled() {
		c.collectProcessCPUTimeMetrics(ch, snapshot.Processes, snapshot.ProcessesForCPUTime())
		c.collectProcessMetrics(ch, "running", snapshot.Processes)
		c.collectProcessMetrics(ch, "terminated", mergeSanitizedTerminatedProcesses(snapshot.TerminatedProcessesForMetrics()))
	}

	if c.metricsLevel.IsContainerEnabled() {
		c.collectContainerMetrics(ch, "running", snapshot.Containers)
		c.collectContainerMetrics(ch, "terminated", snapshot.TerminatedContainers)
	}

	if c.metricsLevel.IsVMEnabled() {
		c.collectVMMetrics(ch, "running", snapshot.VirtualMachines)
		c.collectVMMetrics(ch, "terminated", snapshot.TerminatedVirtualMachines)
	}

	if c.metricsLevel.IsPodEnabled() {
		c.collectPodMetrics(ch, "running", snapshot.Pods)
		c.collectPodMetrics(ch, "terminated", snapshot.TerminatedPods)
	}

	// Collect GPU device stats (node-level)
	if c.metricsLevel.IsNodeEnabled() {
		c.collectGPUMetrics(ch, snapshot.GPUStats)
	}
}

// collectNodeMetrics collects node-level power metrics
func (c *PowerCollector) collectNodeMetrics(ch chan<- prometheus.Metric, node *monitor.Node) {
	c.mutex.RLock() // locking nodeJoulesDescriptors
	defer c.mutex.RUnlock()

	ch <- prometheus.MustNewConstMetric(
		c.nodeCPUUsageRatioDescriptor,
		prometheus.GaugeValue,
		node.UsageRatio,
	)
	for zone, energy := range node.Zones {
		path := sanitizeLabelValue(zone.Path())
		zoneName := sanitizeLabelValue(zone.Name())

		// joules
		ch <- prometheus.MustNewConstMetric(
			c.nodeCPUJoulesDescriptor,
			prometheus.CounterValue,
			energy.EnergyTotal.Joules(),
			zoneName, path,
		)

		ch <- prometheus.MustNewConstMetric(
			c.nodeCPUActiveJoulesDesc,
			prometheus.CounterValue,
			energy.ActiveEnergyTotal.Joules(),
			zoneName, path,
		)

		ch <- prometheus.MustNewConstMetric(
			c.nodeCPUIdleJoulesDesc,
			prometheus.CounterValue,
			energy.IdleEnergyTotal.Joules(),
			zoneName, path,
		)

		// watts
		ch <- prometheus.MustNewConstMetric(
			c.nodeCPUWattsDescriptor,
			prometheus.GaugeValue,
			energy.Power.Watts(),
			zoneName, path,
		)
		ch <- prometheus.MustNewConstMetric(
			c.nodeCPUActiveWattsDesc,
			prometheus.GaugeValue,
			energy.ActivePower.Watts(),
			zoneName, path,
		)
		ch <- prometheus.MustNewConstMetric(
			c.nodeCPUIdleWattsDesc,
			prometheus.GaugeValue,
			energy.IdlePower.Watts(),
			zoneName, path,
		)

	}
}

// processLabelSet holds the sanitized Prometheus label values that identify a
// process series within a node and state.
type processLabelSet struct {
	pid         string
	comm        string
	exe         string
	procType    string
	containerID string
	vmID        string
}

func sanitizedProcessLabels(proc *monitor.Process) processLabelSet {
	return processLabelSet{
		pid:         proc.StringID(),
		comm:        sanitizeLabelValue(proc.Comm),
		exe:         sanitizeLabelValue(proc.Exe),
		procType:    string(proc.Type),
		containerID: sanitizeLabelValue(proc.ContainerID),
		vmID:        sanitizeLabelValue(proc.VirtualMachineID),
	}
}

// mergeProcessUsage merges two terminated lifetimes sharing the same sanitized
// label set, keeping power and CPU time from the newer lifetime and summing
// CPU and GPU energy (matching Snapshot.TerminatedProcessesForMetrics).
func mergeProcessUsage(a, b *monitor.Process) *monitor.Process {
	newer, older := a, b
	if b.StartTime > a.StartTime {
		newer, older = b, a
	}
	merged := newer.Clone()
	merged.GPUEnergyTotal += older.GPUEnergyTotal
	for zone, usage := range older.Zones {
		total := merged.Zones[zone]
		total.EnergyTotal += usage.EnergyTotal
		merged.Zones[zone] = total
	}
	return merged
}

// mergeSanitizedTerminatedProcesses combines terminated process records whose
// exported labels collide after UTF-8 sanitization.
func mergeSanitizedTerminatedProcesses(processes monitor.Processes) monitor.Processes {
	if len(processes) <= 1 {
		return processes
	}
	groups := make(map[processLabelSet]*monitor.Process, len(processes))
	for _, proc := range processes {
		key := sanitizedProcessLabels(proc)
		if existing := groups[key]; existing != nil {
			groups[key] = mergeProcessUsage(existing, proc)
			continue
		}
		groups[key] = proc
	}
	if len(groups) == len(processes) {
		return processes
	}
	merged := make(monitor.Processes, len(groups))
	i := 0
	for _, proc := range groups {
		merged[strconv.Itoa(i)] = proc
		i++
	}
	return merged
}

// collectProcessCPUTimeMetrics converts the monitor's CPU-time records to metrics,
// deduplicating on the sanitized label set so colliding lifetimes do not emit
// duplicate series. Running processes take precedence; otherwise the latest
// lifetime wins.
func (c *PowerCollector) collectProcessCPUTimeMetrics(ch chan<- prometheus.Metric, running monitor.Processes, processes []*monitor.Process) {
	var selected map[processLabelSet]*monitor.Process
	for _, proc := range processes {
		labels := sanitizedProcessLabels(proc)
		if running[labels.pid] == proc {
			ch <- prometheus.MustNewConstMetric(
				c.processCPUTimeDescriptor,
				prometheus.CounterValue,
				proc.CPUTotalTime,
				labels.pid, labels.comm, labels.exe, labels.procType,
				labels.containerID, labels.vmID,
			)
			continue
		}
		if r := running[labels.pid]; r != nil && labels == sanitizedProcessLabels(r) {
			continue
		}
		if selected == nil {
			selected = make(map[processLabelSet]*monitor.Process)
		}
		if old := selected[labels]; old == nil || proc.StartTime > old.StartTime {
			selected[labels] = proc
		}
	}
	for labels, proc := range selected {
		ch <- prometheus.MustNewConstMetric(
			c.processCPUTimeDescriptor,
			prometheus.CounterValue,
			proc.CPUTotalTime,
			labels.pid, labels.comm, labels.exe, labels.procType,
			labels.containerID, labels.vmID,
		)
	}
}

// collectProcessMetrics collects process-level power metrics
func (c *PowerCollector) collectProcessMetrics(ch chan<- prometheus.Metric, state string, processes monitor.Processes) {
	if len(processes) == 0 {
		c.logger.Debug("No processes to export metrics", "state", state)
		return
	}

	// No need to lock, already done by the calling function
	for _, proc := range processes {
		labels := sanitizedProcessLabels(proc)
		for zone, usage := range proc.Zones {
			zoneName := sanitizeLabelValue(zone.Name())
			ch <- prometheus.MustNewConstMetric(
				c.processCPUJoulesDescriptor,
				prometheus.CounterValue,
				usage.EnergyTotal.Joules(),
				labels.pid, labels.comm, labels.exe, labels.procType, state,
				labels.containerID, labels.vmID,
				zoneName,
			)

			ch <- prometheus.MustNewConstMetric(
				c.processCPUWattsDescriptor,
				prometheus.GaugeValue,
				usage.Power.Watts(),
				labels.pid, labels.comm, labels.exe, labels.procType, state,
				labels.containerID, labels.vmID,
				zoneName,
			)
		}

		// GPU power metric (only for processes actively using GPU)
		if proc.GPUPower > 0 {
			ch <- prometheus.MustNewConstMetric(
				c.processGPUWattsDescriptor,
				prometheus.GaugeValue,
				proc.GPUPower,
				labels.pid, labels.comm, labels.exe, labels.procType, state,
				labels.containerID, labels.vmID,
			)
		}

		// GPU energy metric (cumulative counter)
		if proc.GPUEnergyTotal > 0 {
			ch <- prometheus.MustNewConstMetric(
				c.processGPUJoulesDescriptor,
				prometheus.CounterValue,
				proc.GPUEnergyTotal.Joules(),
				labels.pid, labels.comm, labels.exe, labels.procType, state,
				labels.containerID, labels.vmID,
			)
		}
	}
}

// collectContainerMetrics collects container-level power metrics
func (c *PowerCollector) collectContainerMetrics(ch chan<- prometheus.Metric, state string, containers monitor.Containers) {
	if len(containers) == 0 {
		c.logger.Debug("No containers to export metrics for", "state", state)
		return
	}

	// No need to lock, already done by the calling function
	for id, container := range containers {
		containerID := sanitizeLabelValue(id)
		containerName := sanitizeLabelValue(container.Name)
		podID := sanitizeLabelValue(container.PodID)
		ch <- prometheus.MustNewConstMetric(
			c.containerCPUTimeDescriptor,
			prometheus.CounterValue,
			container.CPUTotalTime,
			containerID, containerName, string(container.Runtime), state,
			podID,
		)

		for zone, usage := range container.Zones {
			zoneName := sanitizeLabelValue(zone.Name())

			ch <- prometheus.MustNewConstMetric(
				c.containerCPUJoulesDescriptor,
				prometheus.CounterValue,
				usage.EnergyTotal.Joules(),
				containerID, containerName, string(container.Runtime), state,
				zoneName,
				podID,
			)

			ch <- prometheus.MustNewConstMetric(
				c.containerCPUWattsDescriptor,
				prometheus.GaugeValue,
				usage.Power.Watts(),
				containerID, containerName, string(container.Runtime), state,
				zoneName,
				podID,
			)
		}

		// GPU power metric (only for containers with GPU-using processes)
		if container.GPUPower > 0 {
			ch <- prometheus.MustNewConstMetric(
				c.containerGPUWattsDescriptor,
				prometheus.GaugeValue,
				container.GPUPower,
				containerID, containerName, string(container.Runtime), state,
				podID,
			)
		}

		// GPU energy metric (cumulative counter)
		if container.GPUEnergyTotal > 0 {
			ch <- prometheus.MustNewConstMetric(
				c.containerGPUJoulesDescriptor,
				prometheus.CounterValue,
				container.GPUEnergyTotal.Joules(),
				containerID, containerName, string(container.Runtime), state,
				podID,
			)
		}
	}
}

// collectVMMetrics collects vm-level power metrics
func (c *PowerCollector) collectVMMetrics(ch chan<- prometheus.Metric, state string, vms monitor.VirtualMachines) {
	if len(vms) == 0 {
		c.logger.Debug("No vms to export metrics for", "state", state)
		return
	}

	// No need to lock, already done by the calling function
	for id, vm := range vms {
		vmID := sanitizeLabelValue(id)
		vmName := sanitizeLabelValue(vm.Name)
		for zone, usage := range vm.Zones {
			zoneName := sanitizeLabelValue(zone.Name())
			ch <- prometheus.MustNewConstMetric(
				c.vmCPUJoulesDescriptor,
				prometheus.CounterValue,
				usage.EnergyTotal.Joules(),
				vmID, vmName, string(vm.Hypervisor), state,
				zoneName,
			)

			ch <- prometheus.MustNewConstMetric(
				c.vmCPUWattsDescriptor,
				prometheus.GaugeValue,
				usage.Power.Watts(),
				vmID, vmName, string(vm.Hypervisor), state,
				zoneName,
			)
		}
	}
}

func (c *PowerCollector) collectPodMetrics(ch chan<- prometheus.Metric, state string, pods monitor.Pods) {
	if len(pods) == 0 {
		c.logger.Debug("No pods to export metrics", "state", state)
		return
	}

	// No need to lock, already done by the calling function
	for id, pod := range pods {
		podID := sanitizeLabelValue(id)
		podName := sanitizeLabelValue(pod.Name)
		namespace := sanitizeLabelValue(pod.Namespace)
		for zone, usage := range pod.Zones {
			zoneName := sanitizeLabelValue(zone.Name())
			ch <- prometheus.MustNewConstMetric(
				c.podCPUJoulesDescriptor,
				prometheus.CounterValue,
				usage.EnergyTotal.Joules(),
				podID, podName, namespace, state,
				zoneName,
			)

			ch <- prometheus.MustNewConstMetric(
				c.podCPUWattsDescriptor,
				prometheus.GaugeValue,
				usage.Power.Watts(),
				podID, podName, namespace, state,
				zoneName,
			)
		}

		// GPU power metric (only for pods with GPU-using containers)
		if pod.GPUPower > 0 {
			ch <- prometheus.MustNewConstMetric(
				c.podGPUWattsDescriptor,
				prometheus.GaugeValue,
				pod.GPUPower,
				podID, podName, namespace, state,
			)
		}

		// GPU energy metric (cumulative counter)
		if pod.GPUEnergyTotal > 0 {
			ch <- prometheus.MustNewConstMetric(
				c.podGPUJoulesDescriptor,
				prometheus.CounterValue,
				pod.GPUEnergyTotal.Joules(),
				podID, podName, namespace, state,
			)
		}
	}
}

// collectGPUMetrics collects GPU device power metrics for debugging
func (c *PowerCollector) collectGPUMetrics(ch chan<- prometheus.Metric, gpuStats []monitor.GPUDeviceStats) {
	if len(gpuStats) == 0 {
		c.logger.Debug("No GPU stats to export")
		return
	}
	c.logger.Debug("Exporting GPU metrics", "devices", len(gpuStats))

	for _, stats := range gpuStats {
		gpuIndex := fmt.Sprintf("%d", stats.DeviceIndex)
		uuid := sanitizeLabelValue(stats.UUID)
		name := sanitizeLabelValue(stats.Name)
		vendor := sanitizeLabelValue(stats.Vendor)

		ch <- prometheus.MustNewConstMetric(
			c.gpuTotalWattsDescriptor,
			prometheus.GaugeValue,
			stats.TotalPower,
			gpuIndex, uuid, name, vendor,
		)

		ch <- prometheus.MustNewConstMetric(
			c.gpuIdleWattsDescriptor,
			prometheus.GaugeValue,
			stats.IdlePower,
			gpuIndex, uuid, name, vendor,
		)

		ch <- prometheus.MustNewConstMetric(
			c.gpuActiveWattsDescriptor,
			prometheus.GaugeValue,
			stats.ActivePower,
			gpuIndex, uuid, name, vendor,
		)

		ch <- prometheus.MustNewConstMetric(
			c.gpuJoulesDescriptor,
			prometheus.CounterValue,
			stats.EnergyTotal.Joules(),
			gpuIndex, uuid, name, vendor,
		)

		ch <- prometheus.MustNewConstMetric(
			c.gpuActiveJoulesDescriptor,
			prometheus.CounterValue,
			stats.ActiveEnergyTotal.Joules(),
			gpuIndex, uuid, name, vendor,
		)

		ch <- prometheus.MustNewConstMetric(
			c.gpuIdleJoulesDescriptor,
			prometheus.CounterValue,
			stats.IdleEnergyTotal.Joules(),
			gpuIndex, uuid, name, vendor,
		)
	}
}
