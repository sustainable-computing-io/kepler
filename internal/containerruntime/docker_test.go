// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package containerruntime

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	testingclock "k8s.io/utils/clock/testing"

	"github.com/sustainable-computing-io/kepler/internal/service"
)

var (
	_ service.Initializer = (*DockerResolver)(nil)
	_ service.Runner      = (*DockerResolver)(nil)
)

// fakeRuntime serves the parts of the Docker API the resolver uses on a unix socket.
type fakeRuntime struct {
	endpoint string
	events   chan string // each value is written to the open events stream
	streams  atomic.Int32

	mu       sync.Mutex
	names    map[string]string // container ID -> name as the API returns it
	inspects map[string]int
	status   int           // when set, inspect answers with this status
	delay    time.Duration // inspect waits this long before answering
	closeC   chan struct{} // closed to end the current events stream
}

func newFakeRuntime(t *testing.T, names map[string]string) *fakeRuntime {
	t.Helper()
	f := &fakeRuntime{
		events:   make(chan string),
		names:    names,
		inspects: map[string]int{},
		closeC:   make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /_ping", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "OK")
	})
	mux.HandleFunc("GET /containers/{id}/json", f.inspect)
	mux.HandleFunc("GET /events", f.stream)

	// t.TempDir() can exceed the length limit of unix socket paths
	dir, err := os.MkdirTemp("", "kcr")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)

	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener = listener
	srv.Start()
	t.Cleanup(srv.Close)

	f.endpoint = "unix://" + socket
	return f
}

func (f *fakeRuntime) inspect(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	f.mu.Lock()
	f.inspects[id]++
	name, found := f.names[id]
	status, delay := f.status, f.delay
	f.mu.Unlock()

	select {
	case <-time.After(delay):
	case <-r.Context().Done():
		return
	}
	switch {
	case status != 0:
		w.WriteHeader(status)
	case !found:
		w.WriteHeader(http.StatusNotFound)
	default:
		_, _ = fmt.Fprintf(w, `{"Id":%q,"Name":%q}`, id, name)
	}
}

func (f *fakeRuntime) stream(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	closeC := f.closeC
	f.mu.Unlock()

	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	f.streams.Add(1)
	for {
		select {
		case ev := <-f.events:
			_, _ = fmt.Fprintln(w, ev)
			w.(http.Flusher).Flush()
		case <-closeC:
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (f *fakeRuntime) set(update func(*fakeRuntime)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	update(f)
}

func (f *fakeRuntime) inspectCount(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inspects[id]
}

func newResolver(t *testing.T, endpoint string, opts ...Option) *DockerResolver {
	t.Helper()
	r, err := NewDockerResolver(endpoint, opts...)
	require.NoError(t, err)
	require.NoError(t, r.Init())
	return r
}

func startResolver(t *testing.T, r *DockerResolver) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("Run did not return after its context was cancelled")
		}
	})
}

func TestNewDockerResolverEndpoint(t *testing.T) {
	r, err := NewDockerResolver("unix:///run/podman/podman.sock")
	require.NoError(t, err)
	assert.Equal(t, "/run/podman/podman.sock", r.socketPath)

	for _, endpoint := range []string{"", "/var/run/docker.sock", "tcp://127.0.0.1:2375", "unix://", "unix://relative.sock", "unix://var/run/docker.sock", "://"} {
		t.Run(endpoint, func(t *testing.T) {
			_, err := NewDockerResolver(endpoint)
			assert.ErrorContains(t, err, "invalid container runtime endpoint")
		})
	}
}

func TestContainerName(t *testing.T) {
	f := newFakeRuntime(t, map[string]string{"docker-id": "/repro-nginx", "podman-id": "web"})
	r := newResolver(t, f.endpoint)

	for id, want := range map[string]string{"docker-id": "repro-nginx", "podman-id": "web"} {
		for range 3 {
			name, ok := r.ContainerName(id)
			assert.True(t, ok)
			assert.Equal(t, want, name)
		}
		assert.Equal(t, 1, f.inspectCount(id), "the name must be cached")
	}
}

func TestContainerNameUnknownContainerIsAskedOnce(t *testing.T) {
	f := newFakeRuntime(t, nil)
	r := newResolver(t, f.endpoint)

	for range 3 {
		name, ok := r.ContainerName("unknown")
		assert.False(t, ok)
		assert.Empty(t, name)
	}
	assert.Equal(t, 1, f.inspectCount("unknown"))
}

func TestContainerNameBacksOffAfterTimeout(t *testing.T) {
	f := newFakeRuntime(t, map[string]string{"a": "/one", "b": "/two", "c": "/three"})
	clk := testingclock.NewFakeClock(time.Now())
	r := newResolver(t, f.endpoint, WithClock(clk))
	r.lookupClient.Timeout = 200 * time.Millisecond
	f.set(func(f *fakeRuntime) { f.delay = 5 * time.Second })

	for _, id := range []string{"a", "b"} {
		_, ok := r.ContainerName(id)
		assert.False(t, ok)
	}
	assert.Equal(t, 1, f.inspectCount("a"))
	assert.Zero(t, f.inspectCount("b"), "one timeout must stop lookups for every container")

	f.set(func(f *fakeRuntime) { f.delay = 0 })
	clk.Step(lookupBackoff)
	for _, id := range []string{"a", "b"} {
		_, ok := r.ContainerName(id)
		assert.False(t, ok, "a running container must not change its name")
	}
	name, ok := r.ContainerName("c")
	assert.True(t, ok)
	assert.Equal(t, "three", name)
}

func TestContainerNameErrorAffectsOneContainer(t *testing.T) {
	f := newFakeRuntime(t, map[string]string{"a": "/one", "b": "/two"})
	r := newResolver(t, f.endpoint)

	f.set(func(f *fakeRuntime) { f.status = http.StatusInternalServerError })
	_, ok := r.ContainerName("a")
	assert.False(t, ok)

	f.set(func(f *fakeRuntime) { f.status = 0 })
	name, ok := r.ContainerName("b")
	assert.True(t, ok, "a quick error must not stop the lookup of other containers")
	assert.Equal(t, "two", name)
	_, ok = r.ContainerName("a")
	assert.False(t, ok, "a running container must not change its name")
}

func TestInitRuntimeUnavailable(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	missing := "unix://" + filepath.Join(t.TempDir(), "missing.sock")

	r := newResolver(t, missing, WithLogger(logger))
	startResolver(t, r)
	for _, id := range []string{"a", "b"} {
		_, ok := r.ContainerName(id)
		assert.False(t, ok)
	}
	assert.Equal(t, 1, strings.Count(logs.String(), "level=WARN"), logs.String())
}

func TestRunEvictsDestroyedContainers(t *testing.T) {
	for _, action := range []string{"destroy", "remove"} {
		t.Run(action, func(t *testing.T) {
			f := newFakeRuntime(t, map[string]string{"a": "/one", "b": "/two"})
			r := newResolver(t, f.endpoint)
			startResolver(t, r)
			r.ContainerName("a")
			r.ContainerName("b")

			f.events <- `{"Type":"container","Action":"die","Actor":{"ID":"b"}}`
			f.events <- fmt.Sprintf(`{"Type":"container","Action":%q,"Actor":{"ID":"a"}}`, action)

			assert.Eventually(t, func() bool { return !r.cached("a") }, 5*time.Second, 5*time.Millisecond)
			assert.True(t, r.cached("b"), "only removal evicts a name")
		})
	}
}

func TestRunReconnectsToEvents(t *testing.T) {
	f := newFakeRuntime(t, map[string]string{"a": "/one"})
	clk := testingclock.NewFakeClock(time.Now())
	r := newResolver(t, f.endpoint, WithClock(clk))
	startResolver(t, r)
	require.Eventually(t, func() bool { return f.streams.Load() == 1 }, 5*time.Second, 5*time.Millisecond)
	r.ContainerName("a")

	f.set(func(f *fakeRuntime) {
		close(f.closeC)
		f.closeC = make(chan struct{})
	})
	require.Eventually(t, clk.HasWaiters, 5*time.Second, 5*time.Millisecond)
	clk.Step(minEventsRetry)

	f.events <- `{"Type":"container","Action":"destroy","Actor":{"ID":"a"}}`
	assert.Eventually(t, func() bool { return !r.cached("a") }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, int32(2), f.streams.Load())
}

func TestRunReconnectsAfterMalformedEvent(t *testing.T) {
	f := newFakeRuntime(t, nil)
	clk := testingclock.NewFakeClock(time.Now())
	r := newResolver(t, f.endpoint, WithClock(clk))
	startResolver(t, r)

	f.events <- "not json"
	require.Eventually(t, clk.HasWaiters, 5*time.Second, 5*time.Millisecond)
	clk.Step(minEventsRetry)
	assert.Eventually(t, func() bool { return f.streams.Load() == 2 }, 5*time.Second, 5*time.Millisecond)
}

func (r *DockerResolver) cached(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.names[id]
	return ok
}
