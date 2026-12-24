// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

// Package containerruntime resolves container names from a container runtime's API.
package containerruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"k8s.io/utils/clock"
)

const (
	// apiHost is a placeholder: requests are dialed to the unix socket, not to this host.
	apiHost = "http://docker"

	lookupTimeout = time.Second
	// lookupBackoff is how long lookups are skipped after one timed out, so a hung daemon
	// delays a refresh by one timeout instead of one per new container.
	lookupBackoff = 2 * time.Second

	minEventsRetry = time.Second
	maxEventsRetry = 30 * time.Second
)

// DockerResolver looks up container names through the Docker Engine API, which Podman
// also serves. It caches names by container ID and forgets them when the runtime
// destroys the container.
type DockerResolver struct {
	logger     *slog.Logger
	clock      clock.Clock
	endpoint   string
	socketPath string

	lookupClient *http.Client // short timeout, for inspect and ping
	eventsClient *http.Client // no timeout, the events stream stays open

	mu           sync.RWMutex
	names        map[string]string // container ID -> name; "" records a container without a name from the runtime
	enabled      bool
	backoffUntil time.Time
}

// Option configures a DockerResolver.
type Option func(*DockerResolver)

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option {
	return func(r *DockerResolver) { r.logger = l }
}

// WithClock sets the clock, for tests.
func WithClock(c clock.Clock) Option {
	return func(r *DockerResolver) { r.clock = c }
}

// NewDockerResolver creates a resolver for a Docker-compatible API listening on endpoint,
// which must be a unix:// URL.
func NewDockerResolver(endpoint string, opts ...Option) (*DockerResolver, error) {
	socketPath, err := parseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}

	r := &DockerResolver{
		logger:     slog.Default(),
		clock:      clock.RealClock{},
		endpoint:   endpoint,
		socketPath: socketPath,
		names:      make(map[string]string),
	}
	for _, opt := range opts {
		opt(r)
	}
	r.logger = r.logger.With("service", r.Name())

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", r.socketPath)
		},
	}
	r.lookupClient = &http.Client{Transport: transport, Timeout: lookupTimeout}
	r.eventsClient = &http.Client{Transport: transport}
	return r, nil
}

// parseEndpoint returns the socket path of a unix:// endpoint.
func parseEndpoint(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("invalid container runtime endpoint %q: %w", endpoint, err)
	}
	if u.Scheme != "unix" || u.Host != "" || u.Path == "" {
		return "", fmt.Errorf("invalid container runtime endpoint %q: must be unix:///path/to/socket", endpoint)
	}
	return u.Path, nil
}

// Name implements service.Service.
func (r *DockerResolver) Name() string {
	return "container-runtime-resolver"
}

// Init implements service.Initializer. It never fails: when the runtime does not answer,
// it logs one warning and disables the resolver so kepler starts as it would without it.
func (r *DockerResolver) Init() error {
	if err := r.ping(); err != nil {
		r.logger.Warn("Container runtime is not reachable, container names will not be resolved from it",
			"endpoint", r.endpoint, "error", err)
		return nil
	}

	r.mu.Lock()
	r.enabled = true
	r.mu.Unlock()
	r.logger.Info("Resolving container names from the container runtime", "endpoint", r.endpoint)
	return nil
}

// Run implements service.Runner. It follows the runtime's events and forgets the names of
// destroyed containers, reconnecting when the stream ends.
func (r *DockerResolver) Run(ctx context.Context) error {
	if !r.isEnabled() {
		<-ctx.Done()
		return nil
	}

	retry := minEventsRetry
	for {
		connected, err := r.watchEvents(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if connected {
			retry = minEventsRetry
		}
		r.logger.Debug("Container runtime events stream ended, reconnecting", "error", err, "retry", retry)

		select {
		case <-ctx.Done():
			return nil
		case <-r.clock.After(retry):
		}
		retry = min(retry*2, maxEventsRetry)
	}
}

// ContainerName returns the runtime's name for the container with the given ID, or false
// when there is none. Only the first call for an ID asks the runtime. Its outcome, a failed
// lookup included, holds until the runtime removes the container, so a container does not
// change its name while it exists.
func (r *DockerResolver) ContainerName(id string) (string, bool) {
	r.mu.RLock()
	name, cached := r.names[id]
	enabled := r.enabled
	backingOff := r.clock.Now().Before(r.backoffUntil)
	r.mu.RUnlock()

	if cached {
		return name, name != ""
	}
	if !enabled {
		return "", false
	}

	var err error
	if !backingOff {
		if name, err = r.inspect(id); err != nil {
			r.logger.Debug("Failed to look up container name", "container", id, "error", err)
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		r.backoffUntil = r.clock.Now().Add(lookupBackoff)
	}
	r.names[id] = name
	return name, name != ""
}

func (r *DockerResolver) forget(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.names, id)
}

func (r *DockerResolver) isEnabled() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabled
}

func (r *DockerResolver) ping() error {
	resp, err := r.lookupClient.Get(apiHost + "/_ping")
	if err != nil {
		return err
	}
	defer drain(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	return nil
}

func (r *DockerResolver) inspect(id string) (string, error) {
	resp, err := r.lookupClient.Get(apiHost + "/containers/" + url.PathEscape(id) + "/json")
	if err != nil {
		return "", err
	}
	defer drain(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status %s", resp.Status)
	}

	var info struct {
		Name string `json:"Name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return "", fmt.Errorf("failed to decode container: %w", err)
	}
	return strings.TrimPrefix(info.Name, "/"), nil
}

// watchEvents blocks until the events stream ends or ctx is cancelled. It reports
// whether the stream was opened, so the caller can reset its retry delay.
func (r *DockerResolver) watchEvents(ctx context.Context) (bool, error) {
	// Docker reports a removed container as "destroy", Podman as "remove"
	filters := url.QueryEscape(`{"type":["container"],"event":["destroy","remove"]}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiHost+"/events?filters="+filters, nil)
	if err != nil {
		return false, err
	}

	resp, err := r.eventsClient.Do(req)
	if err != nil {
		return false, err
	}
	// not drained: reading on would block while the stream is open
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("unexpected status %s", resp.Status)
	}

	dec := json.NewDecoder(resp.Body)
	for {
		var ev struct {
			Action string `json:"Action"`
			Actor  struct {
				ID string `json:"ID"`
			} `json:"Actor"`
		}
		if err := dec.Decode(&ev); err != nil {
			return true, err
		}
		if (ev.Action == "destroy" || ev.Action == "remove") && ev.Actor.ID != "" {
			r.forget(ev.Actor.ID)
		}
	}
}

func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4096))
	_ = body.Close()
}
