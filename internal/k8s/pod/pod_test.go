// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package pod

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
)

func TestName(t *testing.T) {
	t.Run("Name", func(t *testing.T) {
		pi := NewInformer(WithNodeName("abc"))
		assert.Equal(t, "podInformer", pi.Name())
	})
}

func Test_getConfig(t *testing.T) {
	t.Run("empty kubeconfig", func(t *testing.T) {
		var err error
		_, err = getConfig("")
		assert.ErrorContains(t, err, "invalid configuration: no configuration has been provided")
	})
	t.Run("invalid kubeconfig", func(t *testing.T) {
		var err error
		invalid := "/invalid/kube/config"
		_, err = getConfig(invalid)
		assert.ErrorContains(t, err, "no such file or directory")
	})
	t.Run("valid kubeconfig", func(t *testing.T) {
		// no test
	})
}

func TestNewPodInformer(t *testing.T) {
	t.Run("default options", func(t *testing.T) {
		got := NewInformer()
		assert.NotNil(t, got, "got nil pod informer")
		assert.NotNil(t, got.logger, "pod informer has nil logger")
	})
	t.Run("options supplied", func(t *testing.T) {
		kubeConfig := "/some/kubeconfig"
		nodeName := "node1"
		logger := slog.Default().With("test", "custom")
		opts := []OptFn{
			WithLogger(logger),
			WithKubeConfig(kubeConfig),
			WithNodeName(nodeName),
		}
		pi := NewInformer(opts...)
		assert.NotNil(t, pi, "got nil pod informer")
		assert.NotNil(t, pi.logger, "pod informer has nil logger")
		assert.Equal(t, pi.kubeConfigPath, kubeConfig, "unexpected kubeconfig")
		assert.Equal(t, pi.nodeName, nodeName, "unexpected node name")
	})
}

func TestIndexerFunc(t *testing.T) {
	pi := NewInformer()
	t.Run("with normal container", func(t *testing.T) {
		got := pi.indexerFunc(podWithStatus(
			cstatus([]string{"cri-o://30781785a0e2e0511e12befb69f9513e11fbdbbb63ef249c0a2f3afaaa19d0f3"}),
			cstatus([]string{"cri-o://9452165add21fccb5af5cfda5af59e7f2b4f9efd4326414f3d435bfb3a2b3b08"}),
			cstatus([]string{"cri-o://55005e31927193faa525d690003450e1928c91831ebb74da8fb8751f79f298cf"}),
		))
		assert.ElementsMatch(t, []string{
			"30781785a0e2e0511e12befb69f9513e11fbdbbb63ef249c0a2f3afaaa19d0f3",
			"9452165add21fccb5af5cfda5af59e7f2b4f9efd4326414f3d435bfb3a2b3b08",
			"55005e31927193faa525d690003450e1928c91831ebb74da8fb8751f79f298cf",
		}, got, "unexpected containerIDs")
	})
}

func TestInit(t *testing.T) {
	t.Run("empty nodeName", func(t *testing.T) {
		pi := NewInformer()
		err := pi.Init()
		assert.ErrorContains(t, err, "nodeName not set")
	})
	t.Run("initialized manager stops cleanly on cancellation", func(t *testing.T) {
		pi := NewInformer(WithNodeName("node1"))
		pi.createRestConfigFunc = mockGetConfig
		mockMgr := &mockManager{}
		pi.newManagerFunc = func(config *rest.Config, options ctrl.Options) (ctrl.Manager, error) {
			return mockMgr, nil
		}
		mockCache := &mockCache{}
		mockMgr.On("GetCache").Return(mockCache)
		mockCache.On("IndexField", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
		require.NoError(t, pi.Init())
		require.NotNil(t, pi.manager, "Init must save the manager for Run")

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		mockMgr.On("Start", ctx).Return(nil).Run(func(mock.Arguments) { cancel() })
		assert.NoError(t, pi.Run(ctx))
		mockMgr.AssertExpectations(t)
	})
	t.Run("getConfig failed", func(t *testing.T) {
		pi := NewInformer(WithNodeName("node1"))
		pi.createRestConfigFunc = func(kubeConfigPath string) (*rest.Config, error) {
			return nil, fmt.Errorf("!!you shall not pass!!")
		}
		err := pi.Init()
		assert.ErrorContains(t, err, "cannot get kubeconfig")
	})
	t.Run("newManager failed", func(t *testing.T) {
		pi := NewInformer(WithNodeName("node1"))
		pi.createRestConfigFunc = mockGetConfig
		pi.newManagerFunc = func(config *rest.Config, options ctrl.Options) (ctrl.Manager, error) {
			return nil, fmt.Errorf("!!you shall not pass!!")
		}
		err := pi.Init()
		assert.ErrorContains(t, err, "controller-runtime could not create manager")
	})
}

func TestPodInfo(t *testing.T) {
	t.Run("no pod found", func(t *testing.T) {
		pi := NewInformer(WithNodeName("node1"))
		mockMgr := &mockManager{}
		pi.manager = mockMgr
		mockCache := &mockCache{}
		mockMgr.On("GetCache").Return(mockCache)
		mockCache.On(
			"List",
			mock.Anything,
			mock.Anything,
			mock.Anything,
		).Return(nil)
		containerInfo, found, err := pi.LookupByContainerID("container1")
		assert.NoError(t, err)
		assert.False(t, found, "expected container not to be found")
		assert.Nil(t, containerInfo, "expected nil container info")
	})
	t.Run("exactly one pod found", func(t *testing.T) {
		pi := NewInformer()
		mockMgr := &mockManager{}
		pi.manager = mockMgr
		mockCache := &mockCache{}
		mockMgr.On("GetCache").Return(mockCache)
		pod1 := corev1.Pod{
			ObjectMeta: v1.ObjectMeta{
				Name:      "pod-name",
				UID:       "pod-uuid",
				Namespace: "pod-namespace",
			},
		}
		mockCache.On(
			"List",
			mock.Anything,
			mock.Anything,
			mock.Anything,
		).Return(nil).Run(func(args mock.Arguments) {
			pods := args.Get(1).(*corev1.PodList)
			pods.Items = []corev1.Pod{pod1}
		})
		containerInfo, found, err := pi.LookupByContainerID("container1")
		assert.NoError(t, err)
		assert.True(t, found, "expected container to be found")
		assert.NotNil(t, containerInfo, "expected non-nil container info")
		assert.Equal(t, string(pod1.UID), containerInfo.PodID, "unexpected pod id")
		assert.Equal(t, pod1.Name, containerInfo.PodName, "unexpected pod name")
		assert.Equal(t, pod1.Namespace, containerInfo.Namespace, "unexpected pod namespace")
		assert.Equal(t, "", containerInfo.ContainerName, "expected empty container name")
	})
	t.Run("more than one pod found", func(t *testing.T) {
		pi := NewInformer()
		mockMgr := &mockManager{}
		pi.manager = mockMgr
		mockCache := &mockCache{}
		mockMgr.On("GetCache").Return(mockCache)
		pod1 := corev1.Pod{
			ObjectMeta: v1.ObjectMeta{
				Name:      "pod-name",
				UID:       "pod-uuid",
				Namespace: "pod-namespace",
			},
		}
		mockCache.On(
			"List",
			mock.Anything,
			mock.Anything,
			mock.Anything,
		).Return(nil).Run(func(args mock.Arguments) {
			pods := args.Get(1).(*corev1.PodList)
			pods.Items = []corev1.Pod{pod1, pod1}
		})
		_, found, err := pi.LookupByContainerID("container1")
		assert.False(t, found, "expected container not to be found due to multiple pods")
		assert.ErrorContains(t, err, "multiple pods found for containerID")
	})
	t.Run("cache error", func(t *testing.T) {
		pi := NewInformer()
		mockMgr := &mockManager{}
		pi.manager = mockMgr
		mockCache := &mockCache{}
		mockMgr.On("GetCache").Return(mockCache)
		mockCache.On(
			"List",
			mock.Anything,
			mock.Anything,
			mock.Anything,
		).Return(fmt.Errorf("!!you shall not pass!!"))
		_, found, err := pi.LookupByContainerID("container1")
		assert.False(t, found, "expected container not to be found due to cache error")
		assert.ErrorContains(t, err, "error retrieving pod info from cache")
	})
}

func TestPodInformer_Run(t *testing.T) {
	ctx := t.Context()
	startErr := errors.New("manager stopped")
	mockMgr := &mockManager{}
	mockMgr.On("Start", ctx).Return(startErr)

	pi := NewInformer(WithNodeName("node1"))
	pi.manager = mockMgr

	assert.ErrorIs(t, pi.Run(ctx), startErr)
	mockMgr.AssertExpectations(t)
}

func TestFindContainerName(t *testing.T) {
	pi := NewInformer()

	t.Run("find container in regular containers", func(t *testing.T) {
		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "app-container", ContainerID: "containerd://abc123"},
					{Name: "sidecar-container", ContainerID: "containerd://def456"},
				},
			},
		}
		containerName := pi.findContainerName(pod, "abc123")
		assert.Equal(t, "app-container", containerName)

		containerName = pi.findContainerName(pod, "def456")
		assert.Equal(t, "sidecar-container", containerName)
	})

	t.Run("find container in ephemeral containers", func(t *testing.T) {
		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				EphemeralContainerStatuses: []corev1.ContainerStatus{
					{Name: "debug-container", ContainerID: "cri-o://ephemeral123"},
				},
			},
		}
		containerName := pi.findContainerName(pod, "ephemeral123")
		assert.Equal(t, "debug-container", containerName)
	})

	t.Run("find container in init containers", func(t *testing.T) {
		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				InitContainerStatuses: []corev1.ContainerStatus{
					{Name: "init-container", ContainerID: "containerd://init123"},
				},
			},
		}
		containerName := pi.findContainerName(pod, "init123")
		assert.Equal(t, "init-container", containerName)
	})

	t.Run("container not found returns empty string", func(t *testing.T) {
		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "app-container", ContainerID: "containerd://abc123"},
				},
			},
		}
		containerName := pi.findContainerName(pod, "nonexistent")
		assert.Equal(t, "", containerName)
	})

	t.Run("empty container ID in status", func(t *testing.T) {
		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "app-container", ContainerID: ""},
					{Name: "running-container", ContainerID: "containerd://running123"},
				},
			},
		}
		containerName := pi.findContainerName(pod, "running123")
		assert.Equal(t, "running-container", containerName)
	})

	t.Run("mixed container types", func(t *testing.T) {
		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				InitContainerStatuses: []corev1.ContainerStatus{
					{Name: "init-container", ContainerID: "containerd://init123"},
				},
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "app-container", ContainerID: "containerd://app123"},
				},
				EphemeralContainerStatuses: []corev1.ContainerStatus{
					{Name: "debug-container", ContainerID: "cri-o://debug123"},
				},
			},
		}

		// Test finding in each type
		assert.Equal(t, "init-container", pi.findContainerName(pod, "init123"))
		assert.Equal(t, "app-container", pi.findContainerName(pod, "app123"))
		assert.Equal(t, "debug-container", pi.findContainerName(pod, "debug123"))
	})

	t.Run("different container runtime prefixes", func(t *testing.T) {
		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "containerd-container", ContainerID: "containerd://containerd123"},
					{Name: "crio-container", ContainerID: "cri-o://crio123"},
					{Name: "docker-container", ContainerID: "docker://docker123"},
				},
			},
		}

		assert.Equal(t, "containerd-container", pi.findContainerName(pod, "containerd123"))
		assert.Equal(t, "crio-container", pi.findContainerName(pod, "crio123"))
		assert.Equal(t, "docker-container", pi.findContainerName(pod, "docker123"))
	})
}

func TestSlogLevelToZapLevel(t *testing.T) {
	tests := []struct {
		input    slog.Level
		expected zapcore.Level
	}{
		{slog.LevelDebug, zapcore.DebugLevel},
		{slog.LevelInfo, zapcore.InfoLevel},
		{slog.LevelWarn, zapcore.WarnLevel},
		{slog.LevelError, zapcore.ErrorLevel},
		{slog.Level(-10), zapcore.DebugLevel},
		{slog.Level(10), zapcore.ErrorLevel},
	}

	for _, tc := range tests {
		result := slogLevelToZapLevel(tc.input)
		assert.Equal(t, tc.expected, result, "Conversion failed for slog level: %v", tc.input)
	}
}

func TestLookupContainerID(t *testing.T) {
	newInformer := func(getErr error, pod corev1.Pod) *podInformer {
		pi := NewInformer()
		mockMgr := &mockManager{}
		pi.manager = mockMgr
		mockCache := &mockCache{}
		mockMgr.On("GetCache").Return(mockCache)
		mockCache.On("Get", mock.Anything, types.NamespacedName{Namespace: "kepler-system", Name: "kepler-abcde"}, mock.Anything).
			Return(getErr).Run(func(args mock.Arguments) {
			if getErr == nil {
				*args.Get(2).(*corev1.Pod) = pod
			}
		})
		return pi
	}

	pod := corev1.Pod{
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "sidecar", ContainerID: "containerd://sidecar-id"},
				{Name: "kepler", ContainerID: "containerd://kepler-id"},
				{Name: "pending"},
			},
		},
	}

	t.Run("container found", func(t *testing.T) {
		id, found, err := newInformer(nil, pod).LookupContainerID("kepler-system", "kepler-abcde", "kepler")
		assert.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, "kepler-id", id)
	})
	t.Run("container without an id yet", func(t *testing.T) {
		id, found, err := newInformer(nil, pod).LookupContainerID("kepler-system", "kepler-abcde", "pending")
		assert.NoError(t, err)
		assert.False(t, found)
		assert.Empty(t, id)
	})
	t.Run("no such container", func(t *testing.T) {
		_, found, err := newInformer(nil, pod).LookupContainerID("kepler-system", "kepler-abcde", "other")
		assert.NoError(t, err)
		assert.False(t, found)
	})
	t.Run("pod not found", func(t *testing.T) {
		notFound := apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "kepler-abcde")
		_, found, err := newInformer(notFound, corev1.Pod{}).LookupContainerID("kepler-system", "kepler-abcde", "kepler")
		assert.NoError(t, err)
		assert.False(t, found)
	})
	t.Run("cache error", func(t *testing.T) {
		_, found, err := newInformer(fmt.Errorf("boom"), corev1.Pod{}).LookupContainerID("kepler-system", "kepler-abcde", "kepler")
		assert.ErrorContains(t, err, "boom")
		assert.False(t, found)
	})
}
