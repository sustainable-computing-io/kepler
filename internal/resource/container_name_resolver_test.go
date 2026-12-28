// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package resource

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/sustainable-computing-io/kepler/internal/k8s/pod"
)

// fakeNameResolver answers from a map and records what it was asked
type fakeNameResolver struct {
	names map[string]string
	asked []string
}

func (f *fakeNameResolver) ContainerName(id string) (string, bool) {
	f.asked = append(f.asked, id)
	name, ok := f.names[id]
	return name, ok
}

func mockContainerProc(pid int, cgroupPath string, env ...string) *MockProcInfo {
	proc := &MockProcInfo{}
	proc.On("PID").Return(pid)
	proc.On("CPUStat").Return(procCPUStat{CPUTime: 1, StartTime: 100}, nil)
	proc.On("Comm").Return("nginx", nil).Maybe()
	proc.On("Executable").Return("/usr/sbin/nginx", nil).Maybe()
	proc.On("Cgroups").Return([]cGroup{{Path: cgroupPath}}, nil).Maybe()
	proc.On("Environ").Return(env, nil).Maybe()
	proc.On("CmdLine").Return([]string{"nginx: master process"}, nil).Maybe()
	return proc
}

func TestContainerNameResolution(t *testing.T) {
	const hostname = "HOSTNAME=from-env"

	tests := []struct {
		name     string
		runtime  ContainerRuntime
		env      []string
		resolved string // "" when the container runtime has no name
		inPod    bool   // the pod informer knows the container
		noPods   bool   // no pod informer is configured
		want     string // "" stands for the short container ID
		asked    bool
	}{
		{name: "docker without pod informer", runtime: DockerRuntime, env: []string{hostname}, resolved: "web", noPods: true, want: "web", asked: true},
		{name: "docker outside a pod", runtime: DockerRuntime, env: []string{hostname}, resolved: "web", want: "web", asked: true},
		{name: "podman", runtime: PodmanRuntime, resolved: "web", noPods: true, want: "web", asked: true},
		{name: "falls back to environ", runtime: DockerRuntime, env: []string{hostname}, noPods: true, want: "from-env", asked: true},
		{name: "falls back to the short ID", runtime: DockerRuntime, noPods: true, asked: true},
		{name: "other runtimes are not looked up", runtime: ContainerDRuntime, env: []string{hostname}, resolved: "web", noPods: true, want: "from-env"},
		{name: "pod containers keep the pod informer name", runtime: DockerRuntime, env: []string{hostname}, resolved: "web", inPod: true, want: "pod-container"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, path := mockContainerIDAndPath(tc.runtime)
			resolver := &fakeNameResolver{names: map[string]string{}}
			if tc.resolved != "" {
				resolver.names[id] = tc.resolved
			}

			reader := &MockProcReader{}
			reader.On("AllProcs").Return([]procInfo{mockContainerProc(10, path, tc.env...)}, nil)
			reader.On("CPUUsageRatio").Return(0.5, nil)
			opts := []OptionFn{WithProcReader(reader), WithContainerNameResolver(resolver)}
			if !tc.noPods {
				pods := &mockPodInformer{}
				info := &pod.ContainerInfo{PodID: "pod-id", PodName: "pod", Namespace: "ns", ContainerName: "pod-container"}
				if !tc.inPod {
					info = nil
				}
				pods.On("LookupByContainerID", mock.Anything).Return(info, tc.inPod, nil)
				opts = append(opts, WithPodInformer(pods))
			}
			informer, err := NewInformer(opts...)
			require.NoError(t, err)

			want := tc.want
			if want == "" {
				want = id[:12]
			}
			// the first refresh already has the final name, and later ones keep it
			for range 2 {
				require.NoError(t, informer.Refresh())
				require.Contains(t, informer.Containers().Running, id)
				assert.Equal(t, want, informer.Containers().Running[id].Name)
			}
			assert.Equal(t, tc.asked, len(resolver.asked) > 0)
		})
	}
}

func TestResolvedNameSurvivesFailedScan(t *testing.T) {
	id, path := mockContainerIDAndPath(DockerRuntime)
	resolver := &fakeNameResolver{names: map[string]string{id: "web"}}
	proc := mockContainerProc(10, path)
	reader := &MockProcReader{}
	reader.On("AllProcs").Return([]procInfo{proc}, nil).Once()
	reader.On("AllProcs").Return([]procInfo(nil), errors.New("procfs unavailable")).Once()
	reader.On("AllProcs").Return([]procInfo{proc}, nil).Once()
	reader.On("CPUUsageRatio").Return(0.5, nil)
	informer, err := NewInformer(WithProcReader(reader), WithContainerNameResolver(resolver))
	require.NoError(t, err)

	require.NoError(t, informer.Refresh())
	assert.Equal(t, "web", informer.Containers().Running[id].Name)

	// a failed scan reports every container as terminated, although they still run
	require.Error(t, informer.Refresh())
	require.Contains(t, informer.Containers().Terminated, id)
	assert.Equal(t, "web", informer.Containers().Terminated[id].Name)

	require.NoError(t, informer.Refresh())
	assert.Equal(t, "web", informer.Containers().Running[id].Name)
}
