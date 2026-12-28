// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sync"
	"time"

	"github.com/sustainable-computing-io/kepler/internal/k8s/pod"
	"github.com/sustainable-computing-io/kepler/internal/service"
	"k8s.io/utils/clock"
)

type Node struct {
	ProcessTotalCPUTimeDelta float64 // sum of all process CPU time deltas
	CPUUsageRatio            float64
}

// Processes represents sets of running and terminated processes
type Processes struct {
	Running    map[int]*Process
	Terminated map[int]*Process
}

// Containers represents sets of running and terminated containers
type Containers struct {
	Running    map[string]*Container
	Terminated map[string]*Container
}

// VirtualMachines represents sets of running and terminated VMs
type VirtualMachines struct {
	Running    map[string]*VirtualMachine
	Terminated map[string]*VirtualMachine
}

type Pods struct {
	Running         map[string]*Pod
	Terminated      map[string]*Pod
	ContainersNoPod []string
}

// Informer provides the interface for accessing process, container, virtual machine, and pod information
type Informer interface {
	service.Initializer
	// Refresh updates the internal state
	Refresh() error

	Node() *Node

	// Processes returns the current running and terminated processes
	Processes() *Processes
	// Containers returns the current running and terminated containers
	Containers() *Containers

	// VirtualMachines returns the current running and terminated VMs
	VirtualMachines() *VirtualMachines

	// Pods returns the current running and terminated pods
	Pods() *Pods
}

// resourceInformer is the default implementation of the resource tracking service
type resourceInformer struct {
	logger *slog.Logger
	fs     allProcReader
	clock  clock.Clock

	node *Node

	// Process tracking
	procCache map[int]*Process
	processes *Processes

	// Container tracking
	containerCache map[string]*Container
	containers     *Containers

	// VM tracking
	vmCache map[string]*VirtualMachine
	vms     *VirtualMachines

	// pod tracking
	podInformer pod.Informer
	podCache    map[string]*Pod
	pods        *Pods

	// nameResolver names containers outside pods from the container runtime; nil when disabled
	nameResolver ContainerNameResolver

	// selfContainer is where kepler runs; its ID is resolved through the pod informer
	// on every refresh, since the kubelet reports a new ID when the container restarts
	selfContainer  *SelfContainer
	resolvedSelfID string

	lastScanTime time.Time // Time of the last full scan
}

var _ Informer = (*resourceInformer)(nil)

// NewInformer creates a new ResourceInformer
func NewInformer(opts ...OptionFn) (*resourceInformer, error) {
	opt := defaultOptions()
	for _, fn := range opts {
		fn(opt)
	}

	if opt.procReader == nil && opt.procFSPath != "" {
		if pi, err := NewProcFSReader(opt.procFSPath); err != nil {
			return nil, fmt.Errorf("failed to create procfs reader: %w", err)
		} else {
			opt.procReader = pi
		}
	}

	if opt.procReader == nil {
		return nil, errors.New("no procfs reader specified")
	}

	return &resourceInformer{
		logger: opt.logger.With("service", "resource-informer"),
		fs:     opt.procReader,
		clock:  opt.clock,

		node: &Node{},

		procCache: make(map[int]*Process),
		processes: &Processes{
			Running:    make(map[int]*Process),
			Terminated: make(map[int]*Process),
		},

		containerCache: make(map[string]*Container),
		containers: &Containers{
			Running:    make(map[string]*Container),
			Terminated: make(map[string]*Container),
		},

		vmCache: make(map[string]*VirtualMachine),
		vms: &VirtualMachines{
			Running:    make(map[string]*VirtualMachine),
			Terminated: make(map[string]*VirtualMachine),
		},

		podInformer:   opt.podInformer,
		nameResolver:  opt.nameResolver,
		selfContainer: opt.selfContainer,
		podCache:      make(map[string]*Pod),
		pods: &Pods{
			Running:    make(map[string]*Pod),
			Terminated: make(map[string]*Pod),
		},
	}, nil
}

// resolveSelfContainerID returns the ID of the container kepler runs in, or "" when it is not
// configured or not known (yet) to the pod informer. It looks the ID up on every call: after
// a restart of kepler's container the pod keeps the previous ID until the kubelet posts the
// new status, so a lookup that fails or returns the old ID keeps the last known one.
func (ri *resourceInformer) resolveSelfContainerID() string {
	if ri.selfContainer == nil || ri.podInformer == nil {
		return ri.resolvedSelfID
	}

	sc := ri.selfContainer
	id, found, err := ri.podInformer.LookupContainerID(sc.Namespace, sc.PodName, sc.ContainerName)
	if err != nil || !found {
		ri.logger.Debug("Kepler's own container not found", "pod", sc.PodName, "container", sc.ContainerName, "error", err)
		return ri.resolvedSelfID
	}
	if id == ri.resolvedSelfID {
		return id
	}

	previous := ri.resolvedSelfID
	ri.resolvedSelfID = id
	ri.logger.Info("Attributing kepler's own processes to its container", "container", sc.ContainerName, "id", id)
	// Processes seen before the ID was known carry pendingContainerAttribution=true
	// and are re-typed on their next populateProcessFields call even when idle.
	// Processes typed with the previous ID are marked the same way.
	if previous != "" {
		for _, p := range ri.procCache {
			if p.Container != nil && p.Container.ID == previous {
				p.pendingContainerAttribution = true
			}
		}
	}
	return id
}

func (ri *resourceInformer) Name() string {
	return "resource-informer"
}

func (ri *resourceInformer) Init() error {
	// ensure we can access procfs
	_, err := ri.fs.AllProcs()
	if err != nil {
		return fmt.Errorf("failed to access procfs: %w", err)
	}

	ri.logger.Info("Resource informer initialized successfully")
	return nil
}

// refreshProcesses refreshes the process cache and returns the procs for containers and VMs
func (ri *resourceInformer) refreshProcesses() ([]*Process, []*Process, error) {
	procs, err := ri.fs.AllProcs()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get processes: %w", err)
	}

	// once per refresh, not per process: an unresolved lookup may query the kubelet
	ri.resolveSelfContainerID()

	// construct current running processes
	procsRunning := make(map[int]*Process, len(procs))
	procsTerminated := make(map[int]*Process)

	// collect categorized processes during iteration
	containerProcs := make([]*Process, 0)
	vmProcs := make([]*Process, 0)

	// Refresh process cache and update running processes
	var refreshErrs error
	for _, p := range procs {
		pid := p.PID()
		cached := ri.procCache[pid]
		// start by updating the process
		proc, err := ri.updateProcessCache(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				ri.logger.Debug("Process not found", "pid", pid)
				continue
			}

			if errors.Is(err, fs.ErrPermission) {
				// Refresh fails fast on purpose (see #2518): silently skipping
				// processes would skew attribution. Tell the operator how to fix it.
				err = fmt.Errorf("%w (kepler needs root or CAP_SYS_PTRACE to read /proc entries of other users)", err)
			}
			ri.logger.Debug("Failed to get process info", "pid", pid, "error", err)
			refreshErrs = errors.Join(refreshErrs, err)
			continue
		}
		// A reused PID terminates the cached process while its replacement remains running.
		if cached != nil && cached.StartTime != proc.StartTime {
			procsTerminated[pid] = cached
		}
		procsRunning[pid] = proc

		// categorize processes during iteration
		switch proc.Type {
		case ContainerProcess:
			containerProcs = append(containerProcs, proc)
		case VMProcess:
			vmProcs = append(vmProcs, proc)
		}
	}

	// Find terminated processes
	for pid, proc := range ri.procCache {
		if _, isRunning := procsRunning[pid]; !isRunning {
			procsTerminated[pid] = proc
			delete(ri.procCache, pid)
		}
	}

	// Update tracking structures
	ri.processes.Running = procsRunning
	ri.processes.Terminated = procsTerminated

	return containerProcs, vmProcs, refreshErrs
}

func (ri *resourceInformer) refreshContainers(containerProcs []*Process) error {
	containersRunning := make(map[string]*Container)

	// Build running containers from pre-categorized container processes
	for _, proc := range containerProcs {
		c := proc.Container
		_, seen := containersRunning[c.ID]
		// reset CPU Time of the container if it is getting added to the running list for the first time
		// in the subsequent iteration, the CPUTimeDelta should be incremented by process's CPUTimeDelta
		resetCPUTime := !seen
		containersRunning[c.ID] = ri.updateContainerCache(proc, resetCPUTime)
	}

	// Find terminated containers
	containersTerminated := make(map[string]*Container)
	for id, container := range ri.containerCache {
		if _, isRunning := containersRunning[id]; !isRunning {
			containersTerminated[id] = container
			delete(ri.containerCache, id)
		}
	}

	ri.containers.Running = containersRunning
	ri.containers.Terminated = containersTerminated

	return nil
}

func (ri *resourceInformer) refreshVMs(vmProcs []*Process) error {
	vmsRunning := make(map[string]*VirtualMachine)

	// Build running VMs from pre-categorized VM processes
	for _, proc := range vmProcs {
		vm := proc.VirtualMachine
		vmsRunning[vm.ID] = ri.updateVMCache(proc)
	}

	// Find terminated VMs
	vmsTerminated := make(map[string]*VirtualMachine)
	for id, vm := range ri.vmCache {
		if _, isRunning := vmsRunning[id]; !isRunning {
			vmsTerminated[id] = vm
			delete(ri.vmCache, id)
		}
	}

	ri.vms.Running = vmsRunning
	ri.vms.Terminated = vmsTerminated

	return nil
}

func (ri *resourceInformer) refreshPods() error {
	if ri.podInformer == nil {
		return nil
	}

	podsRunning := make(map[string]*Pod)
	containersNoPod := []string{}
	var refreshErrs error

	for _, container := range ri.containers.Running {
		cntrInfo, found, err := ri.podInformer.LookupByContainerID(container.ID)
		if err != nil {
			ri.logger.Debug("Failed to get pod for container", "container", container.ID, "error", err)
			refreshErrs = errors.Join(refreshErrs, fmt.Errorf("failed to get pod for container: %w", err))
			continue
		}

		if !found {
			containersNoPod = append(containersNoPod, container.ID)
			continue
		}

		pod := &Pod{
			ID:        cntrInfo.PodID,
			Name:      cntrInfo.PodName,
			Namespace: cntrInfo.Namespace,
		}
		container.Pod = pod
		container.Name = cntrInfo.ContainerName

		_, seen := podsRunning[pod.ID]
		// reset CPU Time of the pod if it is getting added to the running list for the first time
		// in the subsequent iteration, the CPUTimeDelta should be incremented by container's CPUTimeDelta
		resetCPUTime := !seen
		podsRunning[pod.ID] = ri.updatePodCache(container, resetCPUTime)
	}

	// Find terminated pods
	podsTerminated := make(map[string]*Pod)
	for id, pod := range ri.podCache {
		if _, isRunning := podsRunning[id]; !isRunning {
			podsTerminated[id] = pod
			delete(ri.podCache, id)
		}
	}

	ri.pods.Running = podsRunning
	ri.pods.Terminated = podsTerminated
	ri.pods.ContainersNoPod = containersNoPod

	return refreshErrs
}

// resolveContainerNames replaces the names read from /proc with the container runtime's
// names, for containers that are not part of a pod. It runs in the same refresh as
// refreshContainers, before anything is exported, so a container is never exported under
// the /proc name first and the runtime name later.
func (ri *resourceInformer) resolveContainerNames() {
	if ri.nameResolver == nil {
		return
	}

	ids := ri.pods.ContainersNoPod
	if ri.podInformer == nil {
		ids = make([]string, 0, len(ri.containers.Running))
		for id := range ri.containers.Running {
			ids = append(ids, id)
		}
	}

	for _, id := range ids {
		c := ri.containers.Running[id]
		// only Docker and Podman serve the API the resolver speaks
		if c == nil || (c.Runtime != DockerRuntime && c.Runtime != PodmanRuntime) {
			continue
		}
		if name, ok := ri.nameResolver.ContainerName(id); ok {
			c.Name = name
		}
	}
}

func (ri *resourceInformer) refreshNode() error {
	// Calculate total CPU delta from all running processes
	procCPUDeltaTotal := float64(0)
	for _, proc := range ri.processes.Running {
		procCPUDeltaTotal += proc.CPUTimeDelta
	}

	// Get current CPU usage ratio
	usage, err := ri.fs.CPUUsageRatio()
	if err != nil {
		return fmt.Errorf("failed to get procfs usage: %w", err)
	}

	ri.node.ProcessTotalCPUTimeDelta = procCPUDeltaTotal
	ri.node.CPUUsageRatio = usage

	return nil
}

// Refresh updates the internal state by scanning processes, containers, VMs, and pods.
// This method is NOT thread-safe and should not be called concurrently.
func (ri *resourceInformer) Refresh() error {
	started := ri.clock.Now()

	// Refresh workloads in dependency order:
	// processes -> {
	//   -> containers -> pod
	//   -> VMs
	//   -> node
	// }
	var refreshErrs error

	containerProcs, vmProcs, err := ri.refreshProcesses()
	if err != nil {
		refreshErrs = errors.Join(refreshErrs, err)
	}

	// refresh containers and VMs in parallel
	// Note: No locking needed on ri fields since refreshContainers() and refreshVMs()
	// operate on completely disjoint data structures (containers vs VMs)
	wg := sync.WaitGroup{}
	wg.Add(3)

	var cntrErrs, podErrs, vmErrs, nodeErrs error
	go func() {
		defer wg.Done()
		cntrErrs = ri.refreshContainers(containerProcs)
		podErrs = ri.refreshPods()
		ri.resolveContainerNames()
	}()

	go func() {
		defer wg.Done()
		vmErrs = ri.refreshVMs(vmProcs)
	}()

	go func() {
		defer wg.Done()
		nodeErrs = ri.refreshNode()
	}()

	wg.Wait()

	refreshErrs = errors.Join(refreshErrs, cntrErrs, podErrs, vmErrs, nodeErrs)

	// Update timing
	now := ri.clock.Now()
	ri.lastScanTime = now
	duration := now.Sub(started)

	ri.logger.Debug("Resource information collected",
		"process.running", len(ri.processes.Running),
		"process.terminated", len(ri.processes.Terminated),
		"container.running", len(ri.containers.Running),
		"container.terminated", len(ri.containers.Terminated),
		"vm.running", len(ri.vms.Running),
		"vm.terminated", len(ri.vms.Terminated),
		"pod.running", len(ri.pods.Running),
		"pod.terminated", len(ri.pods.Terminated),
		"container.no-pod", len(ri.pods.ContainersNoPod),
		"duration", duration)

	return refreshErrs
}

func (ri *resourceInformer) Node() *Node {
	return ri.node
}

func (ri *resourceInformer) Processes() *Processes {
	return ri.processes
}

func (ri *resourceInformer) Containers() *Containers {
	return ri.containers
}

func (ri *resourceInformer) VirtualMachines() *VirtualMachines {
	return ri.vms
}

func (ri *resourceInformer) Pods() *Pods {
	return ri.pods
}

// Add VM cache update method
func (ri *resourceInformer) updateVMCache(proc *Process) *VirtualMachine {
	vm := proc.VirtualMachine
	if vm == nil {
		panic(fmt.Sprintf("process %d of type %s (%s)  has is nil virtual machine", proc.PID, proc.Type, proc.Comm))
	}

	cached, exists := ri.vmCache[vm.ID]
	if !exists {
		cached = vm.Clone()
		ri.vmCache[vm.ID] = cached
	}

	cached.CPUTimeDelta = proc.CPUTimeDelta
	cached.CPUTotalTime = proc.CPUTotalTime

	return cached
}

// updateProcessCache updates the process cache with the latest information and returns the updated process
func (ri *resourceInformer) updateProcessCache(proc procInfo) (*Process, error) {
	pid := proc.PID()
	cpuStat, err := proc.CPUStat()
	if err != nil {
		return nil, err
	}

	// A different start time means the PID was reused.
	// Rebuild its metadata and CPU baseline.
	selfContainerID := ri.resolvedSelfID
	if cached, exists := ri.procCache[pid]; exists && cached.StartTime == cpuStat.StartTime {
		err := populateProcessFields(cached, proc, cpuStat.CPUTime, selfContainerID)
		ri.settlePendingAttribution(cached)
		return cached, err
	}

	newProc, err := newProcess(proc, cpuStat, selfContainerID)
	if err != nil {
		return nil, err
	}
	ri.settlePendingAttribution(newProc)

	ri.procCache[pid] = newProc
	return newProc, nil
}

// settlePendingAttribution clears the pending flag when there is nothing to wait for:
// without a configured self container and a pod informer its ID can never resolve, so
// processes at the cgroup namespace root (every kernel thread in the host namespace)
// must not be re-read on each refresh.
func (ri *resourceInformer) settlePendingAttribution(p *Process) {
	if ri.selfContainer == nil || ri.podInformer == nil {
		p.pendingContainerAttribution = false
	}
}

func (ri *resourceInformer) updateContainerCache(proc *Process, resetCPUTime bool) *Container {
	c := proc.Container
	if c == nil {
		return nil
	}

	cached, exists := ri.containerCache[c.ID]
	if !exists {
		cached = c.Clone()
		ri.containerCache[c.ID] = cached
	}

	if resetCPUTime {
		cached.CPUTimeDelta = 0
	}

	cached.CPUTimeDelta += proc.CPUTimeDelta
	cached.CPUTotalTime += proc.CPUTimeDelta

	return cached
}

func (ri *resourceInformer) updatePodCache(container *Container, resetCPUTime bool) *Pod {
	p := container.Pod
	if p == nil {
		return nil
	}
	cached, exists := ri.podCache[p.ID]
	if !exists {
		cached = p.Clone()
		ri.podCache[p.ID] = cached
	}

	if resetCPUTime {
		cached.CPUTimeDelta = 0
	}

	cached.CPUTimeDelta += container.CPUTimeDelta
	cached.CPUTotalTime += container.CPUTotalTime

	return cached
}

func populateProcessFields(p *Process, proc procInfo, cpuTotalTime float64, selfContainerID string) error {
	p.CPUTimeDelta = cpuTotalTime - p.CPUTotalTime
	p.CPUTotalTime = cpuTotalTime

	// ignore already processed processes with close to 0 CPU time usage;
	// always re-type pending-attribution processes so the type is never empty
	if newProc := p.Comm == ""; !newProc && p.CPUTimeDelta <= 1e-12 && !p.pendingContainerAttribution {
		return nil
	}

	comm, err := proc.Comm()
	if err != nil {
		return fmt.Errorf("failed to get process comm: %w", err)
	}
	commChanged := comm != p.Comm
	p.Comm = comm

	exe, err := proc.Executable()
	if err != nil {
		return fmt.Errorf("failed to get process executable: %w", err)
	}
	p.Exe = exe

	// Determine process type: always when unknown or comm changed; also when
	// container attribution was deferred until kepler's own ID became available.
	if p.Type == UnknownProcess || commChanged || p.pendingContainerAttribution {
		info, err := computeTypeInfoFromProc(proc, selfContainerID)
		if err != nil {
			return fmt.Errorf("failed to detect process type: %w", err)
		}

		p.Type = info.Type
		p.Container = info.Container
		p.VirtualMachine = info.VM
		p.pendingContainerAttribution = info.PendingContainerAttribution
	}

	return nil
}

type ProcessTypeInfo struct {
	Type      ProcessType
	Container *Container
	VM        *VirtualMachine
	// PendingContainerAttribution is true when the process has cgroup "/" but
	// the self-container ID was not known at typing time; it is cleared on re-type.
	PendingContainerAttribution bool
}

func computeTypeInfoFromProc(proc procInfo, selfContainerID string) (*ProcessTypeInfo, error) {
	// detect process type in parallel
	type result struct {
		vm  *VirtualMachine
		err error
	}

	// Using buffered channels to prevent goroutine from blocking
	type ctnrResult struct {
		container    *Container
		cgroupAtRoot bool
		err          error
	}
	ctnrCh := make(chan ctnrResult, 1)
	vmCh := make(chan result, 1)

	go func() {
		defer close(ctnrCh)
		container, cgroupAtRoot, err := containerInfoFromProc(proc, selfContainerID)
		ctnrCh <- ctnrResult{container: container, cgroupAtRoot: cgroupAtRoot, err: err}
	}()

	go func() {
		defer close(vmCh)
		vm, err := vmInfoFromProc(proc)
		vmCh <- result{vm: vm, err: err}
	}()

	// Wait for both to complete
	cr := <-ctnrCh
	vmResult := <-vmCh

	switch {
	case cr.err == nil && cr.container != nil:
		return &ProcessTypeInfo{Type: ContainerProcess, Container: cr.container}, nil

	case vmResult.err == nil && vmResult.vm != nil:
		return &ProcessTypeInfo{Type: VMProcess, VM: vmResult.vm}, nil

	case cr.err == nil && vmResult.err == nil:
		// When selfContainerID is not yet known, a process at the cgroup namespace
		// root belongs to kepler's container but cannot be attributed yet; mark it
		// so it is re-typed once the ID is resolved, even when idle.
		pending := selfContainerID == "" && cr.cgroupAtRoot
		return &ProcessTypeInfo{Type: RegularProcess, PendingContainerAttribution: pending}, nil

	default:
		return nil, errors.Join(cr.err, vmResult.err)
	}
}

// newProcess creates a new Process using the CPU stat already read for this sample.
func newProcess(proc procInfo, cpuStat procCPUStat, selfContainerID string) (*Process, error) {
	p := &Process{
		PID:       proc.PID(),
		StartTime: cpuStat.StartTime,
	}

	if err := populateProcessFields(p, proc, cpuStat.CPUTime, selfContainerID); err != nil {
		return nil, err
	}

	return p, nil
}
