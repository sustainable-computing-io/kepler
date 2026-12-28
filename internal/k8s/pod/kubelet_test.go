// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package pod

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sustainable-computing-io/kepler/config"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	fakeclientset "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestKubeletPodInformer_Name(t *testing.T) {
	informer := NewKubeletInformer()
	assert.Equal(t, "kubeletPodInformer", informer.Name())
}

func TestKubeletPodInformer_Init_NoNodeName(t *testing.T) {
	informer := NewKubeletInformer()
	err := informer.Init()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "nodeName not set")
}

// TestKubeletPodInformer_Init_NoToken: a missing service account token means it isn't
// mounted in a pod, or that kepler runs outside a cluster. The error gives the fix for
// each, rather than only the token path.
func TestKubeletPodInformer_Init_NoToken(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "token")
	_, readErr := os.ReadFile(missing)
	require.ErrorIs(t, readErr, fs.ErrNotExist)
	const (
		needsToken = "the kubelet pod informer needs the service account token of the pod kepler runs in"
		inPod      = "in a pod, check that the service account token is mounted (automountServiceAccountToken)"
	)

	for _, tt := range []struct {
		name       string
		kubeConfig string
		wantFix    string
	}{
		{
			name:       "with a kubeconfig",
			kubeConfig: "/path/to/kubeconfig",
			wantFix:    `set kube.podInformer.mode to "apiserver" (--kube.pod-informer-mode=apiserver)`,
		},
		{
			name:    "without a kubeconfig",
			wantFix: `set kube.podInformer.mode to "apiserver" (--kube.pod-informer-mode=apiserver) and kube.config to a kubeconfig (--kube.config)`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			informer := NewKubeletInformer(WithNodeName("test-node"), WithKubeConfig(tt.kubeConfig))
			informer.tokenPath = missing

			err := informer.Init()
			require.Error(t, err)
			assert.ErrorIs(t, err, fs.ErrNotExist)
			assert.EqualError(t, err, fmt.Sprintf("%s (%s); %s; outside a cluster, %s", needsToken, readErr, inPod, tt.wantFix))
		})
	}
}

// TestKubeletPodInformer_Init_UnreadableToken: a token that exists but can't be read is
// an in-cluster problem, so it keeps the plain error without the out-of-cluster advice.
func TestKubeletPodInformer_Init_UnreadableToken(t *testing.T) {
	informer := NewKubeletInformer(WithNodeName("test-node"), WithKubeConfig("/path/to/kubeconfig"))
	informer.tokenPath = t.TempDir() // a directory: reading it fails, but not with ErrNotExist

	err := informer.Init()
	require.Error(t, err)
	assert.NotErrorIs(t, err, fs.ErrNotExist)
	assert.Contains(t, err.Error(), "failed to read SA token")
	assert.NotContains(t, err.Error(), "kube.podInformer.mode")
}

func TestKubeletPodInformer_Refresh(t *testing.T) {
	// Create a mock kubelet server
	podList := createTestPodList()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify auth header
		authHeader := r.Header.Get("Authorization")
		if !strings.HasPrefix(authHeader, "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		// Return pod list
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(podList)
	}))
	defer server.Close()

	// Parse server URL to get host and port
	host, port := parseHostPort(t, server.URL)

	// Write a temporary token file
	tokenFile := writeTokenFile(t, "test-token")

	// Create informer pointing to mock server
	informer := &kubeletPodInformer{
		logger:       testLogger(),
		nodeName:     "test-node",
		kubeletHost:  host,
		kubeletPort:  port,
		pollInterval: 1 * time.Second,
		httpClient:   server.Client(),
		tokenPath:    tokenFile,
		cache:        make(map[string]*ContainerInfo),
	}

	// Test refresh
	err := informer.refresh(context.Background())
	require.NoError(t, err)

	// Verify cache was populated
	assert.Len(t, informer.cache, 2) // 2 containers in test pod list

	// Lookup container
	info, found, err := informer.LookupByContainerID("abc123")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "test-pod-1", info.PodName)
	assert.Equal(t, "default", info.Namespace)
	assert.Equal(t, "container-1", info.ContainerName)
	assert.Equal(t, "uid-1", info.PodID)
}

func TestKubeletPodInformer_AddContainersToCache(t *testing.T) {
	informer := &kubeletPodInformer{
		logger: testLogger(),
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-pod",
			Namespace: "test-ns",
			UID:       types.UID("test-uid"),
		},
	}

	statuses := []corev1.ContainerStatus{
		{
			Name:        "container-a",
			ContainerID: "containerd://id-a",
		},
		{
			Name:        "container-b",
			ContainerID: "docker://id-b",
		},
		{
			Name:        "container-empty",
			ContainerID: "", // should be skipped
		},
	}

	cache := make(map[string]*ContainerInfo)
	informer.addContainersToCache(cache, pod, statuses)

	assert.Len(t, cache, 2)

	infoA := cache["id-a"]
	require.NotNil(t, infoA)
	assert.Equal(t, "test-pod", infoA.PodName)
	assert.Equal(t, "test-ns", infoA.Namespace)
	assert.Equal(t, "container-a", infoA.ContainerName)
	assert.Equal(t, "test-uid", infoA.PodID)

	infoB := cache["id-b"]
	require.NotNil(t, infoB)
	assert.Equal(t, "container-b", infoB.ContainerName)
}

func TestNewKubeletInformer_WithOptions(t *testing.T) {
	informer := NewKubeletInformer(
		WithNodeName("my-node"),
		WithKubeConfig("/path/to/kubeconfig"),
		WithPollInterval(30*time.Second),
	)

	assert.Equal(t, "my-node", informer.nodeName)
	assert.Equal(t, "/path/to/kubeconfig", informer.kubeConfigPath)
	assert.Equal(t, 30*time.Second, informer.pollInterval)
}

// TestNewKubeletInformer_ZeroValueDefaults: a 0s kube.podInformer.pollInterval polls at
// the interval DefaultConfig and the flag document.
func TestNewKubeletInformer_ZeroValueDefaults(t *testing.T) {
	informer := NewKubeletInformer(
		WithPollInterval(0),
	)
	assert.Equal(t, config.DefaultPodInformerPollInterval, informer.pollInterval)
}

// TestNewKubeletInformer_NegativeIntervalDefaults: a negative interval would make
// time.NewTicker panic in Run, so it falls back to the default like 0s does.
func TestNewKubeletInformer_NegativeIntervalDefaults(t *testing.T) {
	informer := NewKubeletInformer(
		WithPollInterval(-1 * time.Second),
	)
	assert.Equal(t, config.DefaultPodInformerPollInterval, informer.pollInterval)
}

func TestKubeletPodInformer_DiscoverKubeletEndpoint_IPv6DefaultPort(t *testing.T) {
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "test-node"},
		Status: corev1.NodeStatus{
			DaemonEndpoints: corev1.NodeDaemonEndpoints{
				KubeletEndpoint: corev1.DaemonEndpoint{Port: 0}, // zero means use default
			},
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeHostName, Address: "test-node"},
				{Type: corev1.NodeInternalIP, Address: "fd00::1"},
			},
		},
	}

	fakeClient := fakeclientset.NewSimpleClientset(node)

	informer := &kubeletPodInformer{
		logger:   testLogger(),
		nodeName: "test-node",
		getRestConfigFunc: func(_ string) (*rest.Config, error) {
			return &rest.Config{}, nil
		},
		newClientsetFunc: func(_ *rest.Config) (kubernetes.Interface, error) {
			return fakeClient, nil
		},
	}

	err := informer.discoverKubeletEndpoint()
	require.NoError(t, err)
	assert.Equal(t, "fd00::1", informer.kubeletHost)
	assert.Equal(t, defaultKubeletPort, informer.kubeletPort)
}

func TestKubeletPodInformer_DiscoverKubeletEndpoint_NoInternalIP(t *testing.T) {
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "test-node"},
		Status: corev1.NodeStatus{
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeHostName, Address: "test-node"},
			},
		},
	}

	fakeClient := fakeclientset.NewSimpleClientset(node)

	informer := &kubeletPodInformer{
		logger:   testLogger(),
		nodeName: "test-node",
		getRestConfigFunc: func(_ string) (*rest.Config, error) {
			return &rest.Config{}, nil
		},
		newClientsetFunc: func(_ *rest.Config) (kubernetes.Interface, error) {
			return fakeClient, nil
		},
	}

	err := informer.discoverKubeletEndpoint()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no InternalIP found")
}

func TestKubeletPodInformer_DiscoverKubeletEndpoint_ClientError(t *testing.T) {
	informer := &kubeletPodInformer{
		logger:   testLogger(),
		nodeName: "test-node",
		getRestConfigFunc: func(_ string) (*rest.Config, error) {
			return &rest.Config{}, nil
		},
		newClientsetFunc: func(_ *rest.Config) (kubernetes.Interface, error) {
			return nil, fmt.Errorf("client error")
		},
	}

	err := informer.discoverKubeletEndpoint()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot create kubernetes client")
}

func TestKubeletPodInformer_DiscoverKubeletEndpoint_NodeNotFound(t *testing.T) {
	fakeClient := fakeclientset.NewSimpleClientset() // no nodes

	informer := &kubeletPodInformer{
		logger:   testLogger(),
		nodeName: "nonexistent-node",
		getRestConfigFunc: func(_ string) (*rest.Config, error) {
			return &rest.Config{}, nil
		},
		newClientsetFunc: func(_ *rest.Config) (kubernetes.Interface, error) {
			return fakeClient, nil
		},
	}

	err := informer.discoverKubeletEndpoint()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot get node")
}

func TestKubeletPodInformer_Init_FullPath(t *testing.T) {
	// End-to-end Init with a mock kubelet server and fake kube client
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&corev1.PodList{})
	}))
	defer server.Close()

	host, port := parseHostPort(t, server.URL)
	tokenFile := writeTokenFile(t, "init-token")

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "test-node"},
		Status: corev1.NodeStatus{
			DaemonEndpoints: corev1.NodeDaemonEndpoints{
				KubeletEndpoint: corev1.DaemonEndpoint{Port: int32(port)},
			},
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeInternalIP, Address: host},
			},
		},
	}
	fakeClient := fakeclientset.NewSimpleClientset(node)

	informer := &kubeletPodInformer{
		logger:       testLogger(),
		nodeName:     "test-node",
		pollInterval: 1 * time.Hour,
		tokenPath:    tokenFile,
		cache:        make(map[string]*ContainerInfo),
		getRestConfigFunc: func(_ string) (*rest.Config, error) {
			return &rest.Config{}, nil
		},
		newClientsetFunc: func(_ *rest.Config) (kubernetes.Interface, error) {
			return fakeClient, nil
		},
	}

	err := informer.Init()
	require.NoError(t, err)
	assert.NotNil(t, informer.httpClient)
	assert.Equal(t, host, informer.kubeletHost)
	assert.Equal(t, port, informer.kubeletPort)
}

func TestKubeletPodInformer_Run_RefreshError(t *testing.T) {
	// Server returns 500 to trigger the refresh error log path
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	host, port := parseHostPort(t, server.URL)
	tokenFile := writeTokenFile(t, "test-token")

	informer := &kubeletPodInformer{
		logger:       testLogger(),
		nodeName:     "test-node",
		kubeletHost:  host,
		kubeletPort:  port,
		pollInterval: 50 * time.Millisecond,
		httpClient:   server.Client(),
		tokenPath:    tokenFile,
		cache:        make(map[string]*ContainerInfo),
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() {
		done <- informer.Run(ctx)
	}()

	// Let at least one tick fire with the error
	time.Sleep(120 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit after context cancel")
	}
}

func TestKubeletPodInformer_DoRefresh_TokenReadError(t *testing.T) {
	informer := &kubeletPodInformer{
		logger:    testLogger(),
		tokenPath: "/nonexistent/token",
		cache:     make(map[string]*ContainerInfo),
	}

	err := informer.doRefresh(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read SA token")
}

func TestKubeletPodInformer_DoRefresh_Non200Status(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	host, port := parseHostPort(t, server.URL)
	tokenFile := writeTokenFile(t, "test-token")

	informer := &kubeletPodInformer{
		logger:      testLogger(),
		kubeletHost: host,
		kubeletPort: port,
		tokenPath:   tokenFile,
		httpClient:  server.Client(),
		cache:       make(map[string]*ContainerInfo),
	}

	err := informer.doRefresh(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "kubelet returned status 403")
}

func TestKubeletPodInformer_DoRefresh_InvalidJSON(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("not-json"))
	}))
	defer server.Close()

	host, port := parseHostPort(t, server.URL)
	tokenFile := writeTokenFile(t, "test-token")

	informer := &kubeletPodInformer{
		logger:      testLogger(),
		kubeletHost: host,
		kubeletPort: port,
		tokenPath:   tokenFile,
		httpClient:  server.Client(),
		cache:       make(map[string]*ContainerInfo),
	}

	err := informer.doRefresh(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to decode pod list")
}

func TestKubeletPodInformer_LookupByContainerID_CacheMiss(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pods      *corev1.PodList
		wantFound bool
	}{
		{name: "found after refresh", pods: createTestPodList(), wantFound: true},
		{name: "successful refresh with no pods", pods: &corev1.PodList{}},
		{name: "refresh failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			informer := NewKubeletInformer(WithLogger(testLogger()))
			informer.cache["old"] = &ContainerInfo{PodName: "old-pod"}
			informer.kubeletHost = "localhost"
			informer.kubeletPort = defaultKubeletPort
			informer.tokenPath = writeTokenFile(t, "test-token")
			informer.httpClient = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				if tc.pods == nil {
					return nil, errors.New("kubelet unavailable")
				}
				w := httptest.NewRecorder()
				require.NoError(t, json.NewEncoder(w).Encode(tc.pods))
				return w.Result(), nil
			})}

			info, found, err := informer.LookupByContainerID("abc123")
			require.NoError(t, err)
			_, keptOld := informer.cache["old"]
			assert.Equal(t, tc.pods == nil, keptOld, "only a failed refresh should preserve stale pods")
			assert.Equal(t, tc.wantFound, found)
			if tc.wantFound {
				require.NotNil(t, info)
				assert.Equal(t, "test-pod-1", info.PodName)
			} else {
				assert.Nil(t, info)
			}
		})
	}
}

func TestKubeletPodInformer_Init_RefreshFails(t *testing.T) {
	tokenFile := writeTokenFile(t, "init-token")

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "test-node"},
		Status: corev1.NodeStatus{
			DaemonEndpoints: corev1.NodeDaemonEndpoints{
				KubeletEndpoint: corev1.DaemonEndpoint{Port: 1}, // unreachable
			},
			Addresses: []corev1.NodeAddress{
				{Type: corev1.NodeInternalIP, Address: "127.0.0.1"},
			},
		},
	}
	fakeClient := fakeclientset.NewSimpleClientset(node)

	informer := &kubeletPodInformer{
		logger:       testLogger(),
		nodeName:     "test-node",
		pollInterval: 1 * time.Hour,
		tokenPath:    tokenFile,
		cache:        make(map[string]*ContainerInfo),
		getRestConfigFunc: func(_ string) (*rest.Config, error) {
			return &rest.Config{}, nil
		},
		newClientsetFunc: func(_ *rest.Config) (kubernetes.Interface, error) {
			return fakeClient, nil
		},
	}

	err := informer.Init()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "initial kubelet fetch failed")
}

func TestKubeletPodInformer_Init_DiscoveryFails(t *testing.T) {
	tokenFile := writeTokenFile(t, "init-token")

	informer := &kubeletPodInformer{
		logger:       testLogger(),
		nodeName:     "test-node",
		pollInterval: 1 * time.Hour,
		tokenPath:    tokenFile,
		cache:        make(map[string]*ContainerInfo),
		getRestConfigFunc: func(_ string) (*rest.Config, error) {
			return nil, fmt.Errorf("no kubeconfig")
		},
	}

	err := informer.Init()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to discover kubelet endpoint")
}

func TestKubeletPodInformer_DoRefresh_CancelledContext(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&corev1.PodList{})
	}))
	defer server.Close()

	host, port := parseHostPort(t, server.URL)
	tokenFile := writeTokenFile(t, "test-token")

	informer := &kubeletPodInformer{
		logger:      testLogger(),
		kubeletHost: host,
		kubeletPort: port,
		tokenPath:   tokenFile,
		httpClient:  server.Client(),
		cache:       make(map[string]*ContainerInfo),
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	err := informer.doRefresh(ctx)
	require.Error(t, err)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestKubeletPodInformer_DoRefresh_IPv6Host(t *testing.T) {
	var requestedHost string
	informer := &kubeletPodInformer{
		logger:      testLogger(),
		kubeletHost: "::1",
		kubeletPort: 10250,
		tokenPath:   writeTokenFile(t, "test-token"),
		httpClient: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			requestedHost = r.URL.Host
			return nil, errors.New("not sent")
		})},
	}

	require.Error(t, informer.doRefresh(context.Background()))
	assert.Equal(t, "[::1]:10250", requestedHost, "an IPv6 host needs brackets in the URL")
}

// Helper functions

func createTestPodList() *corev1.PodList {
	return &corev1.PodList{
		Items: []corev1.Pod{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pod-1",
					Namespace: "default",
					UID:       types.UID("uid-1"),
				},
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{
							Name:        "container-1",
							ContainerID: "containerd://abc123",
						},
					},
				},
			},
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pod-2",
					Namespace: "kube-system",
					UID:       types.UID("uid-2"),
				},
				Status: corev1.PodStatus{
					ContainerStatuses: []corev1.ContainerStatus{
						{
							Name:        "container-2",
							ContainerID: "docker://def456",
						},
					},
				},
			},
		},
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
}

// parseHostPort extracts host and port from a test server URL.
func parseHostPort(t *testing.T, serverURL string) (string, int) {
	t.Helper()
	hostPort := strings.TrimPrefix(serverURL, "https://")
	parts := strings.Split(hostPort, ":")
	require.Len(t, parts, 2, "expected host:port in URL %s", serverURL)
	port, err := strconv.Atoi(parts[1])
	require.NoError(t, err, "failed to parse port from URL %s", serverURL)
	return parts[0], port
}

// writeTokenFile writes a temporary token file and returns its path.
func writeTokenFile(t *testing.T, token string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "sa-token-*")
	require.NoError(t, err)
	_, err = f.WriteString(token)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	return f.Name()
}

func TestKubeletPodInformer_LookupContainerID(t *testing.T) {
	informer := &kubeletPodInformer{
		logger:       testLogger(),
		nodeName:     "test-node",
		kubeletHost:  "localhost",
		kubeletPort:  10250,
		pollInterval: 1 * time.Second,
		cache: map[string]*ContainerInfo{
			"kepler-id":  {PodName: "kepler-abcde", Namespace: "kepler-system", ContainerName: "kepler"},
			"sidecar-id": {PodName: "kepler-abcde", Namespace: "kepler-system", ContainerName: "sidecar"},
		},
	}

	id, found, err := informer.LookupContainerID("kepler-system", "kepler-abcde", "kepler")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "kepler-id", id)

	id, found, err = informer.LookupContainerID("kepler-system", "kepler-abcde", "sidecar")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "sidecar-id", id)
}
