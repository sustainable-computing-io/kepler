// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package resource

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContainerInfoFromCgroups(t *testing.T) {
	type expect struct {
		id      string
		runtime ContainerRuntime
	}

	tt := []struct {
		name    string
		cgroups []string

		expected expect
	}{{
		name: "Docker container with hyphen",
		cgroups: []string{
			"/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		},
		expected: expect{id: "ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437", runtime: DockerRuntime},
	}, {
		name: "Docker container with slash",
		cgroups: []string{
			"/docker/ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		},
		expected: expect{id: "ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437", runtime: DockerRuntime},
	}, {
		name: "CRI-O container",
		cgroups: []string{
			"/crio-1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef",
		},
		expected: expect{id: "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef", runtime: CrioRuntime},
	}, {
		name: "Podman container",
		cgroups: []string{
			"/libpod-1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef",
		},
		expected: expect{id: "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef", runtime: PodmanRuntime},
	}, {
		name: "Containerd container",
		cgroups: []string{
			"/containerd/1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef",
		},
		expected: expect{id: "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef", runtime: ContainerDRuntime},
	}, {
		name: "Not a container",
		cgroups: []string{
			"/system.slice/ssh.service",
		},
		expected: expect{id: "", runtime: UnknownRuntime},
	}, {
		name: "Multiple cgroups with container",
		cgroups: []string{
			"/system.slice/user.slice",
			"/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		},
		expected: expect{id: "ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437", runtime: DockerRuntime},
	}, {
		name: "Nested containers in same cgroup path (in kind cluster)",
		cgroups: []string{
			"0::/system.slice/docker-fd9d0ea06257a9780827cbc7fd92e3812a54fca26d63e191b73610d5d48b9cbd.scope/kubelet.slice/kubelet-kubepods.slice/kubelet-kubepods-besteffort.slice/kubelet-kubepods-besteffort-podeab5a334_93fe_48a8_b139_9e8079c1f163.slice/cri-containerd-99f3a16ea25b7724cb56a4f0c0df1113ad9474fbf5545bead97fd5c7f61c13f4.scope",
		},
		expected: expect{id: "99f3a16ea25b7724cb56a4f0c0df1113ad9474fbf5545bead97fd5c7f61c13f4", runtime: ContainerDRuntime},
	}}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			runtime, id := containerInfoFromCgroupPaths(tc.cgroups)
			assert.Equal(t, tc.expected.id, id)
			assert.Equal(t, tc.expected.runtime, runtime)
		})
	}
}

func TestContainerIDFromPathWithCgroup(t *testing.T) {
	type expect struct {
		id      string
		runtime ContainerRuntime
	}

	tests := []struct {
		name   string
		path   string
		cgroup int

		expected expect
	}{{
		name: "valid path with cgroup 1",
		path: "1:name=systemd:/kubepods.slice/kubepods-burstable.slice/kubepods-burstable-podd0511cd2_29d2_4215_be0f_f77bc0609d99.slice/crio-f93ee491b8ed2680d5a909eb098b14a9430173b57ca1c4efedd8768566d67e8e.scope",

		expected: expect{id: "f93ee491b8ed2680d5a909eb098b14a9430173b57ca1c4efedd8768566d67e8e", runtime: CrioRuntime},
	}, {
		name: "valid path with cgroup 2",
		path: "0::/kubepods.slice/kubepods-burstable.slice/kubepods-burstable-pod2c9f8a79_5391_454b_88cb_86190881cb96.slice/crio-a09343ca97901516c25036e2b954421254f8c68b384b536064e8999f0c4ed18d.scope",

		expected: expect{id: "a09343ca97901516c25036e2b954421254f8c68b384b536064e8999f0c4ed18d", runtime: CrioRuntime},
	}, {
		name: "valid path with cgroup 1",
		path: "13:hugetlb:/system.slice/docker-2fa3e04b676df750842faf017052dd37ea0cc5bc7259a3487a1718c7fe100c94.scope",

		expected: expect{id: "2fa3e04b676df750842faf017052dd37ea0cc5bc7259a3487a1718c7fe100c94", runtime: DockerRuntime},
	}, {
		name: "valid path with cgroup kubelet",
		path: "kubelet/kubepods/besteffort/podbdd4097d-6795-404e-9bd8-6a1383386198/c79788e0da15a6597263eb2b9c51d05dd1a9a1d08c53c1161dc8c45d2dac6b38",

		expected: expect{id: "c79788e0da15a6597263eb2b9c51d05dd1a9a1d08c53c1161dc8c45d2dac6b38", runtime: KubePodsRuntime},
	}, {
		name: "valid path with cgroup systemd",
		path: "/sys/fs/cgroup/systemd/system.slice/containerd.service/kubepods-burstable-poda3b200c9_db51_40b4_9d2d_53f8fdf80d7f.slice:cri-containerd:286b15051ec43375190802e1f40562536980a8fd97e75bb89c7f2eec6f995f17",

		expected: expect{id: "286b15051ec43375190802e1f40562536980a8fd97e75bb89c7f2eec6f995f17", runtime: ContainerDRuntime},
	}, {
		name: "valid path with cgroup 13 and memory",
		path: "13:memory:/system.slice/containerd.service/kubepods-besteffort-pod0043435f_1854_4327_b76b_730f681a781d.slice:cri-containerd:01fd96f7ad292b02a8317cde4ecb8c7ef3cc06ffdd113f13410e0837eb2b2a20",

		expected: expect{id: "01fd96f7ad292b02a8317cde4ecb8c7ef3cc06ffdd113f13410e0837eb2b2a20", runtime: ContainerDRuntime},
	}, {
		name: "valid path with cgroup 11 and blkio",
		path: "11:blkio:/kubepods/burstable/podf6adb0af-0855-4bab-b25b-c853f18d0ce2/35b97177dada20362ab90d90ac63cd54e8a41cf87bea34f270631b6da17f4a93",

		expected: expect{id: "35b97177dada20362ab90d90ac63cd54e8a41cf87bea34f270631b6da17f4a93", runtime: KubePodsRuntime},
	}, {
		name: "valid path with guaranteed qos pod",
		path: "0::/kubepods/pod51b64565-2b17-4d46-83ac-22e398f2f7fb/65d752a38e1db784d521f48c3f1956f4f9a74ebb923377144f253f3aca9fa028",

		expected: expect{id: "65d752a38e1db784d521f48c3f1956f4f9a74ebb923377144f253f3aca9fa028", runtime: KubePodsRuntime},
	}, {
		name: "valid path with burstable qos pod",
		path: "0::/kubepods/burstable/pod5a89bcaa-3509-4375-83e1-b9e7a5712123/a069581483b00a498b3ba172612ffed06b3275a043bf3895c1b19e783e2793ee",

		expected: expect{id: "a069581483b00a498b3ba172612ffed06b3275a043bf3895c1b19e783e2793ee", runtime: KubePodsRuntime},
	}, {
		name: "cgroupfs pod path read from a private cgroup namespace",
		path: "0::/../../pod5d496b2f-b6d9-490c-badd-d43585d05892/83c3260e5385ee19e7e7631e8ad9e1b470dbb217649665a855e1034de2c55fa9",

		expected: expect{id: "83c3260e5385ee19e7e7631e8ad9e1b470dbb217649665a855e1034de2c55fa9", runtime: KubePodsRuntime},
	}, {
		name: "cgroupfs pod path in another qos class read from a private cgroup namespace",
		path: "0::/../../../burstable/pod5a89bcaa-3509-4375-83e1-b9e7a5712123/a069581483b00a498b3ba172612ffed06b3275a043bf3895c1b19e783e2793ee",

		expected: expect{id: "a069581483b00a498b3ba172612ffed06b3275a043bf3895c1b19e783e2793ee", runtime: KubePodsRuntime},
	}, {
		name: "guaranteed qos pod cgroup v2 systemd slice openshift",
		path: "0::/kubepods.slice/kubepods-pod7922aa99_d4aa_4885_a953_82976860b23a.slice/crio-1c33afbc9e5aa6c69150d1af05254b562a4b17c313fc6153e3625cf456922bfe.scope",

		expected: expect{id: "1c33afbc9e5aa6c69150d1af05254b562a4b17c313fc6153e3625cf456922bfe", runtime: CrioRuntime},
	}, {
		name: "besteffort qos pod cgroup v2 systemd slice openshift",
		path: "0::/kubepods.slice/kubepods-besteffort.slice/kubepods-besteffort-poddbdd9718_6f63_40ef_987e_34776599d7d6.slice/crio-bdf2eeede4551b27acbbb05fb1b4f61925786681734bf128e68d39e17d115098.scope",

		expected: expect{id: "bdf2eeede4551b27acbbb05fb1b4f61925786681734bf128e68d39e17d115098", runtime: CrioRuntime},
	}, {
		name: "podman rootless container",
		path: "0::/user.slice/user-1000.slice/user@1000.service/user.slice/libpod-3f05ee050f82c0145f1d88c94269c39dff0f07dbf8bba20aafd54b3a75dcaecc.scope/container",

		expected: expect{id: "3f05ee050f82c0145f1d88c94269c39dff0f07dbf8bba20aafd54b3a75dcaecc", runtime: PodmanRuntime},
	}, {
		name: "podman rootful container",
		path: "0::/machine.slice/libpod-06dc5f321aad8726aa26559f16ec203bc099245bc44894b14a89fc02b022d1d5.scope/container",

		expected: expect{id: "06dc5f321aad8726aa26559f16ec203bc099245bc44894b14a89fc02b022d1d5", runtime: PodmanRuntime},
	}, {
		name:     "podman-libpod",
		path:     "0::/machine.slice/libpod-8e363eb2287da4ccc9f52ffc5de11252ac5fe707e3ddb917a3c0bdf9bb64165b.scope",
		expected: expect{id: "8e363eb2287da4ccc9f52ffc5de11252ac5fe707e3ddb917a3c0bdf9bb64165b", runtime: PodmanRuntime},
	}, {
		name: "podman quadlet",
		path: "0::/system.slice/kepler.service/libpod-payload-8e363eb2287da4ccc9f52ffc5de11252ac5fe707e3ddb917a3c0bdf9bb64165b",

		expected: expect{id: "8e363eb2287da4ccc9f52ffc5de11252ac5fe707e3ddb917a3c0bdf9bb64165b", runtime: PodmanRuntime},
	}, {
		name: "kind containerd",
		path: "0::/kubelet.slice/kubelet-kubepods.slice/kubelet-kubepods-burstable.slice/kubelet-kubepods-burstable-pod3cae2e45_052c_4b11_80d3_4d7b2d2d3464.slice/cri-containerd-2b180104511194aab36fd295d3e217439f3ddb5bc88277f37b4952abee85c40e.scope",

		expected: expect{id: "2b180104511194aab36fd295d3e217439f3ddb5bc88277f37b4952abee85c40e", runtime: ContainerDRuntime},
	}}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rt, id := containerInfoFromCgroupPaths([]string{test.path})
			assert.Equal(t, test.expected.id, id)
			assert.Equal(t, test.expected.runtime, rt)
		})
	}
}

func TestContainerNameFromEnv(t *testing.T) {
	tt := []struct {
		name         string
		env          []string
		expectedName string
	}{{
		name: "Basic metadata",
		env: []string{
			"CONTAINER_NAME=test-container",
		},
		expectedName: "test-container",
	}, {
		name: "Hostname as container name",
		env: []string{
			"HOSTNAME=test-pod-abcd",
		},
		expectedName: "test-pod-abcd",
	}, {
		name: "Environment with malformed entries",
		env: []string{
			"CONTAINER_NAME=test-container",
			"MALFORMED_ENTRY", // No equals sign
		},
		expectedName: "test-container",
	}}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			got := containerNameFromEnv(tc.env)
			assert.Equal(t, tc.expectedName, got)
		})
	}
}

func TestContainerNameFromCmdline(t *testing.T) {
	tt := []struct {
		name         string
		cmdline      []string
		expectedName string
	}{{
		name:         "Container with --name=value flag",
		cmdline:      []string{"/bin/containerd", "--name=test-container"},
		expectedName: "test-container",
	}, {
		name:         "Container with --name value flags (separate arguments)",
		cmdline:      []string{"docker", "run", "--name", "my-prom", "prom/prometheus"},
		expectedName: "my-prom",
	}, {
		name:         "Container with --name value at end (edge case)",
		cmdline:      []string{"docker", "run", "--name", "my-container"},
		expectedName: "my-container",
	}, {
		name:         "Container with --name flag but missing value",
		cmdline:      []string{"docker", "run", "--name"},
		expectedName: "",
	}, {
		name:         "docker-containerd-shim with name at position 3",
		cmdline:      []string{"/usr/bin/docker-containerd-shim", "arg1", "arg2", "test-container-name"},
		expectedName: "test-container-name",
	}, {
		name:         "containerd-shim with name at position 3",
		cmdline:      []string{"/usr/bin/containerd-shim", "arg1", "arg2", "test-container-name"},
		expectedName: "test-container-name",
	}, {
		name:         "No matching pattern",
		cmdline:      []string{"/bin/bash", "arg1", "arg2"},
		expectedName: "",
	}, {
		name:         "Empty cmdline",
		cmdline:      []string{},
		expectedName: "",
	}, {
		name:         "Complex docker command with --name value",
		cmdline:      []string{"docker", "run", "-it", "--rm", "--entrypoint", "/bin/sh", "--name", "my-prom", "docker.io/prom/prometheus"},
		expectedName: "my-prom",
	}, {
		name:         "Complex docker command with --name=value",
		cmdline:      []string{"docker", "run", "-it", "--rm", "--entrypoint", "/bin/sh", "--name=my-prom", "docker.io/prom/prometheus"},
		expectedName: "my-prom",
	}}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			got := containerNameFromCmdLine(tc.cmdline)
			assert.Equal(t, tc.expectedName, got)
		})
	}
}

func TestContainerInfoFromProc(t *testing.T) {
	tt := []struct {
		name              string
		cgroupsPath       string
		environ           []string
		cmdline           []string
		environError      error
		cmdlineError      error
		expectedID        string
		expectedRuntime   ContainerRuntime
		expectedName      string
		expectedNamespace string
		expectedPodName   string
		expectError       bool
	}{{
		name:        "Docker container with complete info",
		cgroupsPath: "/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		environ: []string{
			"CONTAINER_NAME=test-container",
			"KUBERNETES_NAMESPACE=default",
			"KUBERNETES_POD_NAME=test-pod",
		},
		cmdline:           []string{"/bin/bash"},
		expectedID:        "ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		expectedRuntime:   DockerRuntime,
		expectedName:      "test-container",
		expectedNamespace: "default",
		expectedPodName:   "test-pod",
		expectError:       false,
	}, {
		name:        "Not a container",
		cgroupsPath: "/system.slice/ssh.service",
		environ:     []string{},
		cmdline:     []string{"/bin/bash"},
		expectedID:  "",
		expectError: false, // Not an error, just not a container
	}, {
		name:            "Error reading environment",
		cgroupsPath:     "/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		environError:    assert.AnError,
		cmdline:         []string{"/bin/bash"},
		expectedID:      "ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		expectedRuntime: DockerRuntime,
		expectedName:    "ce82d94d69e1",
		expectError:     false, // Should continue without environment
	}, {
		name:            "Process title overwrote environ and cmdline",
		cgroupsPath:     "/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		environ:         []string{"nginx -g daemon off;"},
		cmdline:         []string{"nginx: worker process"},
		expectedID:      "ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		expectedRuntime: DockerRuntime,
		expectedName:    "ce82d94d69e1",
	}, {
		name:            "Error reading cmdline",
		cgroupsPath:     "/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		environ:         []string{"CONTAINER_NAME=test-container"},
		cmdlineError:    assert.AnError,
		expectedID:      "ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437",
		expectedRuntime: DockerRuntime,
		expectedName:    "test-container",
		expectError:     false, // Should continue without cmdline
	}}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			mockProc := &MockProcInfo{}
			cgroups := []cGroup{{Path: tc.cgroupsPath}}
			mockProc.On("Cgroups").Return(cgroups, nil)
			mockProc.On("Environ").Return(tc.environ, tc.environError)
			mockProc.On("CmdLine").Return(tc.cmdline, tc.cmdlineError)

			container, _, err := containerInfoFromProc(mockProc, "")

			if tc.expectError {
				assert.Error(t, err)
				return
			}

			assert.NoError(t, err)

			if tc.expectedID == "" {
				assert.Nil(t, container, "Expected no container to be detected")
				return
			}

			require.NotNil(t, container, "Expected container to be detected")
			assert.Equal(t, tc.expectedID, container.ID)
			assert.Equal(t, tc.expectedRuntime, container.Runtime)
			if tc.expectedName != "" {
				assert.Equal(t, tc.expectedName, container.Name)
			}
		})
	}
}

func TestContainerClone(t *testing.T) {
	t.Run("Full container clone", func(t *testing.T) {
		original := &Container{
			ID:           "1234567890ab",
			Name:         "test-container",
			Runtime:      DockerRuntime,
			CPUTimeDelta: 123.45,
		}

		clone := original.Clone()

		// Check that the clone has the same values
		assert.Equal(t, original.ID, clone.ID)
		assert.Equal(t, original.Name, clone.Name)
		assert.Equal(t, original.Runtime, clone.Runtime)
		assert.Equal(t, float64(0), clone.CPUTimeDelta) // CPUTime shouldn't be cloned
	})

	t.Run("Clone nil container", func(t *testing.T) {
		var nilContainer *Container
		nilClone := nilContainer.Clone()
		assert.Nil(t, nilClone, "Cloning nil container should return nil")
	})
}

func FuzzContainerInfoFromCgroupPaths(f *testing.F) {
	for _, paths := range [][]string{
		{"/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437"},
		{"/docker/ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437"},
		{"/crio-1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"},
		{"/libpod-1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"},
		{"/containerd/1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"},
		{"/system.slice/ssh.service"},
		{"/system.slice/user.slice", "/docker-ce82d94d69e1fbbc7feeb66930c69e9b96d9f151f594773e5d0e342741d15437"},
		{"0::/system.slice/docker-fd9d0ea06257a9780827cbc7fd92e3812a54fca26d63e191b73610d5d48b9cbd.scope/kubelet.slice/kubelet-kubepods.slice/kubelet-kubepods-besteffort.slice/kubelet-kubepods-besteffort-podeab5a334_93fe_48a8_b139_9e8079c1f163.slice/cri-containerd-99f3a16ea25b7724cb56a4f0c0df1113ad9474fbf5545bead97fd5c7f61c13f4.scope"},
		{"1:name=systemd:/kubepods.slice/kubepods-burstable.slice/kubepods-burstable-podd0511cd2_29d2_4215_be0f_f77bc0609d99.slice/crio-f93ee491b8ed2680d5a909eb098b14a9430173b57ca1c4efedd8768566d67e8e.scope"},
		{"kubelet/kubepods/besteffort/podbdd4097d-6795-404e-9bd8-6a1383386198/c79788e0da15a6597263eb2b9c51d05dd1a9a1d08c53c1161dc8c45d2dac6b38"},
		{"/sys/fs/cgroup/systemd/system.slice/containerd.service/kubepods-burstable-poda3b200c9_db51_40b4_9d2d_53f8fdf80d7f.slice:cri-containerd:286b15051ec43375190802e1f40562536980a8fd97e75bb89c7f2eec6f995f17"},
		{"0::/../../pod5d496b2f-b6d9-490c-badd-d43585d05892/83c3260e5385ee19e7e7631e8ad9e1b470dbb217649665a855e1034de2c55fa9"},
		{"0::/user.slice/user-1000.slice/user@1000.service/user.slice/libpod-3f05ee050f82c0145f1d88c94269c39dff0f07dbf8bba20aafd54b3a75dcaecc.scope/container"},
		{"0::/system.slice/kepler.service/libpod-payload-8e363eb2287da4ccc9f52ffc5de11252ac5fe707e3ddb917a3c0bdf9bb64165b"},
	} {
		f.Add(strings.Join(paths, "\x00"))
	}
	f.Add("")
	f.Add("\x00")
	f.Add("/docker-" + strings.Repeat("a", 64) + "\x00/ゲスト-αβγ-" + strings.Repeat("本", 256))

	f.Fuzz(func(t *testing.T, joined string) {
		paths := strings.Split(joined, "\x00")
		runtime, id := containerInfoFromCgroupPaths(paths)
		if id == "" {
			if runtime != UnknownRuntime {
				t.Errorf("empty id with runtime %q", runtime)
			}
			return
		}
		for _, path := range paths {
			if strings.Contains(path, id) {
				return
			}
		}
		t.Errorf("id %q is not a substring of any path %q", id, paths)
	})
}

func FuzzContainerNameFromCmdLine(f *testing.F) {
	for _, cmdline := range [][]string{
		{"/bin/containerd", "--name=test-container"},
		{"docker", "run", "--name", "my-prom", "prom/prometheus"},
		{"docker", "run", "--name", "my-container"},
		{"docker", "run", "--name"},
		{"/usr/bin/docker-containerd-shim", "arg1", "arg2", "test-container-name"},
		{"/usr/bin/containerd-shim", "arg1", "arg2", "test-container-name"},
		{"/bin/bash", "arg1", "arg2"},
		{},
		{"docker", "run", "-it", "--rm", "--entrypoint", "/bin/sh", "--name", "my-prom", "docker.io/prom/prometheus"},
		{"docker", "run", "-it", "--rm", "--entrypoint", "/bin/sh", "--name=my-prom", "docker.io/prom/prometheus"},
	} {
		f.Add(strings.Join(cmdline, "\x00"))
	}
	f.Add("")
	f.Add("\x00")
	f.Add("docker\x00run\x00--name\x00ゲスト-αβγ-" + strings.Repeat("本", 256))

	f.Fuzz(func(t *testing.T, joined string) {
		cmdline := strings.Split(joined, "\x00")
		name := containerNameFromCmdLine(cmdline)
		if len(cmdline) <= 1 {
			if name != "" {
				t.Errorf("len(cmdline)=%d yielded name %q", len(cmdline), name)
			}
			return
		}
		if name == "" {
			return
		}
		for i, arg := range cmdline {
			if i >= 1 && arg == name {
				return
			}
			if strings.HasPrefix(arg, "--name=") && strings.TrimPrefix(arg, "--name=") == name {
				return
			}
		}
		t.Errorf("name %q is not cmdline[i>=1] and not a --name= suffix in %q", name, cmdline)
	})
}

func TestContainerInfoFromProcCgroupNamespaceRoot(t *testing.T) {
	selfID := strings.Repeat("c", 64)
	otherID := strings.Repeat("d", 64)

	tt := []struct {
		name         string
		selfID       string
		cgroupPath   string
		extraPath    string
		expectedID   string
		expectedNone bool
	}{
		{name: "root path is kepler's container", selfID: selfID, cgroupPath: "/", expectedID: selfID},
		{name: "root path without a known self container", selfID: "", cgroupPath: "/", expectedNone: true},
		{name: "other pod seen from the namespace keeps its own id", selfID: selfID, cgroupPath: "/../../pod5d496b2f-1111-2222-3333-444455556666/" + otherID, expectedID: otherID},
		{name: "path below the root is not kepler's container", selfID: selfID, cgroupPath: "/system.slice/sshd.service", expectedNone: true},
		{name: "root on one hierarchy only is not kepler's container", selfID: selfID, cgroupPath: "/../../../../system.slice/sshd.service", extraPath: "/", expectedNone: true},
		{name: "root on every hierarchy is kepler's container", selfID: selfID, cgroupPath: "/", extraPath: "/", expectedID: selfID},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			cgroups := []cGroup{{Path: tc.cgroupPath}}
			if tc.extraPath != "" {
				cgroups = append(cgroups, cGroup{Path: tc.extraPath})
			}
			mockProc := &MockProcInfo{}
			mockProc.On("Cgroups").Return(cgroups, nil)
			mockProc.On("Environ").Return([]string{}, nil)
			mockProc.On("CmdLine").Return([]string{}, nil)

			container, _, err := containerInfoFromProc(mockProc, tc.selfID)
			assert.NoError(t, err)
			if tc.expectedNone {
				assert.Nil(t, container)
				return
			}
			require.NotNil(t, container)
			assert.Equal(t, tc.expectedID, container.ID)
			assert.Equal(t, KubePodsRuntime, container.Runtime)
		})
	}
}
