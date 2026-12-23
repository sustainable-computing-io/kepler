// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package pod

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/sustainable-computing-io/kepler/config"
	"golang.org/x/sync/singleflight"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/clock"
)

const (
	defaultKubeletPort      = 10250
	defaultPollInterval     = config.DefaultPodInformerPollInterval
	defaultRequestTimeout   = 10 * time.Second
	serviceAccountTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"

	// minOnDemandInterval joins the lookups of one collection into one request. It is not
	// longer than the default monitor.staleness, so the next collection can always ask
	// the kubelet again for a container that has just started.
	minOnDemandInterval = 500 * time.Millisecond
)

type kubeletPodInformer struct {
	logger         *slog.Logger
	nodeName       string
	kubeConfigPath string
	pollInterval   time.Duration
	tokenPath      string

	kubeletHost string
	kubeletPort int

	httpClient   *http.Client
	refreshGroup singleflight.Group

	clock        clock.PassiveClock
	mu           sync.RWMutex
	cache        map[string]*ContainerInfo // containerID -> ContainerInfo
	lastOnDemand time.Time                 // end of the last on-demand refresh, failed or not

	// overridable for testing
	getRestConfigFunc func(kubeConfigPath string) (*rest.Config, error)
	newClientsetFunc  func(config *rest.Config) (kubernetes.Interface, error)
}

// NewKubeletInformer creates a new kubelet-based pod informer that polls
// the local kubelet /pods endpoint instead of watching the API server.
func NewKubeletInformer(opts ...OptFn) *kubeletPodInformer {
	opt := DefaultOpts()
	for _, fn := range opts {
		fn(&opt)
	}

	// A negative interval would make time.NewTicker panic in Run, so it falls
	// back to the default like 0 does.
	interval := opt.pollInterval
	if interval <= 0 {
		interval = defaultPollInterval
	}

	return &kubeletPodInformer{
		logger:            opt.logger.With("service", "kubeletPodInformer"),
		nodeName:          opt.nodeName,
		kubeConfigPath:    opt.kubeConfigPath,
		pollInterval:      interval,
		tokenPath:         serviceAccountTokenPath,
		clock:             clock.RealClock{},
		cache:             make(map[string]*ContainerInfo),
		getRestConfigFunc: getConfig,
		newClientsetFunc:  func(cfg *rest.Config) (kubernetes.Interface, error) { return kubernetes.NewForConfig(cfg) },
	}
}

func (i *kubeletPodInformer) Name() string {
	return "kubeletPodInformer"
}

func (i *kubeletPodInformer) Init() error {
	if i.nodeName == "" {
		return fmt.Errorf("nodeName not set")
	}

	// Verify token file is readable
	if _, err := i.readToken(); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return i.noTokenError(err)
		}
		return fmt.Errorf("failed to read SA token: %w", err)
	}

	// Discover kubelet endpoint from the Node object
	if err := i.discoverKubeletEndpoint(); err != nil {
		return fmt.Errorf("failed to discover kubelet endpoint: %w", err)
	}

	// Setup HTTP client with TLS (kubelet uses self-signed cert)
	i.httpClient = &http.Client{
		Timeout: defaultRequestTimeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // kubelet uses self-signed cert
			},
		},
	}

	// Do initial fetch
	if err := i.refresh(context.Background()); err != nil {
		return fmt.Errorf("initial kubelet fetch failed: %w", err)
	}

	i.logger.Info("kubelet pod informer initialized",
		"nodeName", i.nodeName,
		"kubeletHost", i.kubeletHost,
		"kubeletPort", i.kubeletPort,
		"pollInterval", i.pollInterval)

	return nil
}

// discoverKubeletEndpoint queries the Kubernetes API for the Node object
// to discover the kubelet's InternalIP and port.
func (i *kubeletPodInformer) discoverKubeletEndpoint() error {
	cfg, err := i.getRestConfigFunc(i.kubeConfigPath)
	if err != nil {
		return fmt.Errorf("cannot get kubeconfig: %w", err)
	}

	clientset, err := i.newClientsetFunc(cfg)
	if err != nil {
		return fmt.Errorf("cannot create kubernetes client: %w", err)
	}

	node, err := clientset.CoreV1().Nodes().Get(context.Background(), i.nodeName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("cannot get node %q: %w", i.nodeName, err)
	}

	// Extract kubelet port from DaemonEndpoints
	port := int(node.Status.DaemonEndpoints.KubeletEndpoint.Port)
	if port == 0 {
		port = defaultKubeletPort
	}
	i.kubeletPort = port

	// Extract InternalIP from node addresses
	host := ""
	for _, addr := range node.Status.Addresses {
		if addr.Type == corev1.NodeInternalIP {
			host = addr.Address
			break
		}
	}
	if host == "" {
		return fmt.Errorf("no InternalIP found for node %q", i.nodeName)
	}
	i.kubeletHost = host

	i.logger.Debug("discovered kubelet endpoint",
		"host", i.kubeletHost,
		"port", i.kubeletPort)

	return nil
}

// noTokenError explains a missing service account token, which has two causes with
// different fixes. In a pod, the token isn't mounted, and the API server informer
// would fail for the same reason, so the fix is the mount. Outside a cluster there is
// never a token, and the fix is the API server informer with a kubeconfig.
func (i *kubeletPodInformer) noTokenError(err error) error {
	outside := fmt.Sprintf("set kube.podInformer.mode to %q (--%s=%s)",
		config.PodInformerModeAPIServer, config.KubePodInformerModeFlag, config.PodInformerModeAPIServer)
	if i.kubeConfigPath == "" {
		outside += fmt.Sprintf(" and kube.config to a kubeconfig (--%s)", config.KubeConfigFlag)
	}
	return fmt.Errorf("the kubelet pod informer needs the service account token of the pod kepler runs in (%w); "+
		"in a pod, check that the service account token is mounted (automountServiceAccountToken); "+
		"outside a cluster, %s", err, outside)
}

// readToken reads the service account token from the token file.
// This is called on each refresh to handle projected token rotation.
func (i *kubeletPodInformer) readToken() (string, error) {
	tokenBytes, err := os.ReadFile(i.tokenPath)
	if err != nil {
		return "", err
	}
	return string(tokenBytes), nil
}

func (i *kubeletPodInformer) Run(ctx context.Context) error {
	i.logger.Info("starting kubelet pod informer")
	ticker := time.NewTicker(i.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			i.logger.Info("kubelet pod informer stopped")
			return nil
		case <-ticker.C:
			if err := i.refresh(ctx); err != nil {
				i.logger.Warn("failed to refresh pods from kubelet", "error", err)
			}
		}
	}
}

func (i *kubeletPodInformer) refresh(ctx context.Context) error {
	_, err, _ := i.refreshGroup.Do("refresh", func() (interface{}, error) {
		return nil, i.doRefresh(ctx)
	})
	return err
}

// refreshOnMiss refreshes the cache for a container that is not in it, unless another
// lookup has just done so. The kubelet never lists some containers, such as pause
// containers, so without the limit each of them would request the whole pod list again.
// The periodic poll does not count: a container can start right after it.
func (i *kubeletPodInformer) refreshOnMiss() {
	i.mu.RLock()
	recent := i.clock.Since(i.lastOnDemand) < minOnDemandInterval
	i.mu.RUnlock()
	if recent {
		return
	}

	if err := i.refresh(context.Background()); err != nil {
		i.logger.Warn("on-demand refresh failed", "error", err)
	}

	i.mu.Lock()
	i.lastOnDemand = i.clock.Now()
	i.mu.Unlock()
}

func (i *kubeletPodInformer) doRefresh(ctx context.Context) error {
	token, err := i.readToken()
	if err != nil {
		return fmt.Errorf("failed to read SA token: %w", err)
	}

	url := "https://" + net.JoinHostPort(i.kubeletHost, strconv.Itoa(i.kubeletPort)) + "/pods"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := i.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("kubelet returned status %d", resp.StatusCode)
	}

	var podList corev1.PodList
	if err := json.NewDecoder(resp.Body).Decode(&podList); err != nil {
		return fmt.Errorf("failed to decode pod list: %w", err)
	}

	// Build container ID -> pod info cache
	newCache := make(map[string]*ContainerInfo)
	for _, pod := range podList.Items {
		i.addContainersToCache(newCache, &pod, pod.Status.ContainerStatuses)
		i.addContainersToCache(newCache, &pod, pod.Status.InitContainerStatuses)
		i.addContainersToCache(newCache, &pod, pod.Status.EphemeralContainerStatuses)
	}

	i.mu.Lock()
	i.cache = newCache
	i.mu.Unlock()

	i.logger.Debug("refreshed pod cache from kubelet",
		"podCount", len(podList.Items),
		"containerCount", len(newCache))
	return nil
}

func (i *kubeletPodInformer) addContainersToCache(cache map[string]*ContainerInfo, pod *corev1.Pod, statuses []corev1.ContainerStatus) {
	for _, status := range statuses {
		if status.ContainerID == "" {
			continue
		}
		containerID := extractContainerID(status.ContainerID)
		cache[containerID] = &ContainerInfo{
			PodID:         string(pod.UID),
			PodName:       pod.Name,
			Namespace:     pod.Namespace,
			ContainerName: status.Name,
		}
	}
}

// LookupByContainerID retrieves pod details and container name given a containerID.
// If the containerID is not in the cache, it asks the kubelet again, see refreshOnMiss.
func (i *kubeletPodInformer) LookupByContainerID(containerID string) (*ContainerInfo, bool, error) {
	i.mu.RLock()
	info, found := i.cache[containerID]
	i.mu.RUnlock()

	if found {
		return info, true, nil
	}

	i.refreshOnMiss()

	i.mu.RLock()
	info, found = i.cache[containerID]
	i.mu.RUnlock()

	if !found {
		return nil, false, nil
	}
	return info, true, nil
}

// LookupContainerID retrieves the ID of the named container of a pod from the cache.
// If it is not found, it asks the kubelet again, see refreshOnMiss.
func (i *kubeletPodInformer) LookupContainerID(namespace, podName, containerName string) (string, bool, error) {
	find := func() (string, bool) {
		i.mu.RLock()
		defer i.mu.RUnlock()
		for id, info := range i.cache {
			if info.Namespace == namespace && info.PodName == podName && info.ContainerName == containerName {
				return id, true
			}
		}
		return "", false
	}

	if id, found := find(); found {
		return id, true, nil
	}

	i.refreshOnMiss()

	id, found := find()
	return id, found, nil
}
