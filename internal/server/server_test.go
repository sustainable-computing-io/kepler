// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAPIServer(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	addresses := []string{":8080", ":8081"}
	server := NewAPIServer(WithLogger(logger), WithListenAddress(addresses))

	assert.Equal(t, "api-server", server.Name())
	assert.Equal(t, addresses, server.listenAddrs)
	server.logger.Info("test message")
	assert.Contains(t, logs.String(), "test message")

	assert.Equal(t, []string{":28282"}, NewAPIServer().listenAddrs)
}

func TestAPIServer_Shutdown(t *testing.T) {
	server := NewAPIServer()

	err := server.Shutdown()
	assert.NoError(t, err)
}

func TestAPIServer_InitWithNoListenAddr(t *testing.T) {
	server := NewAPIServer(WithListenAddress([]string{}))
	err := server.Init()
	assert.Error(t, err, "Init should fail with no listen address")
	assert.Contains(t, err.Error(), "no listening address provided")
}

// TestAPIServer_PortConflict tests that the API server correctly fails to start
// when another server is already listening on the same port
func TestAPIServer_PortConflict(t *testing.T) {
	port := findFreePort()
	addr := fmt.Sprintf(":%d", port)

	// Init a HTTP server that listens on the same port as the API server
	blockingServer := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
	}

	listener, err := net.Listen("tcp", addr)
	require.NoError(t, err, "Failed to create listener for blocking server")

	go func() {
		_ = blockingServer.Serve(listener)
	}()

	// cleanup on test completion
	t.Cleanup(func() {
		// Use a short timeout for shutdown
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = blockingServer.Shutdown(ctx)
		_ = listener.Close()
	})

	// Create our API server with the same port
	apiServer := NewAPIServer(WithListenAddress([]string{addr}))

	// Initing the API server on the same port should fail due to port conflict
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = apiServer.Run(ctx)
	assert.Error(t, err, "API server should fail to start due to port conflict")

	// The error should contain a specific message indicating port is in use: from log output
	// nc -l -p 2828i2; ./bin/kepler produces
	// ... level=ERROR source=internal/server/server.go:113
	// ... msg="HTTP server returned an error"
	// ... service=api-server
	// ... error="listen tcp :28282: bind: address already in use"
	assert.Contains(t, err.Error(), "in use", "Error should indicate port is already in use")
}

func findFreePort() int {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		panic(err)
	}
	defer func() {
		// ignore error
		_ = l.Close()
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func waitForServer(t *testing.T, addr string) {
	t.Helper()
	client := &http.Client{
		Timeout:   200 * time.Millisecond,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	require.Eventually(t, func() bool {
		resp, err := client.Get(fmt.Sprintf("http://%s/", addr))
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 2*time.Second, 10*time.Millisecond, "server did not become ready on %s", addr)
}

func TestNewAPIServer_Timeouts(t *testing.T) {
	s := NewAPIServer()
	assert.Equal(t, defaultReadHeaderTimeout, s.server.ReadHeaderTimeout)
	assert.Equal(t, defaultIdleTimeout, s.server.IdleTimeout)
	assert.Zero(t, s.server.WriteTimeout, "WriteTimeout must remain unset for long pprof profiles")
	assert.NotNil(t, s.server.ErrorLog)
}

func TestAPIServer_ReadHeaderTimeout(t *testing.T) {
	addr := fmt.Sprintf("127.0.0.1:%d", findFreePort())
	s := NewAPIServer(WithListenAddress([]string{addr}))
	s.server.ReadHeaderTimeout = 50 * time.Millisecond
	require.NoError(t, s.Init())

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- s.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-errCh)
	})

	waitForServer(t, addr)

	conn, err := net.DialTimeout("tcp", addr, time.Second)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = conn.Write([]byte("GET / HTTP/1.1\r\n"))
	require.NoError(t, err)

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
	buf := make([]byte, 1)
	_, err = conn.Read(buf)
	require.Error(t, err, "server should close connection when headers time out")
	var netErr net.Error
	if errors.As(err, &netErr) {
		assert.False(t, netErr.Timeout(), "expected server-initiated close, got client read timeout")
	}
}

func TestAPIServer_RunReleasesPortOnContextCancel(t *testing.T) {
	addr := fmt.Sprintf("127.0.0.1:%d", findFreePort())
	s := NewAPIServer(WithListenAddress([]string{addr}))
	require.NoError(t, s.Init())

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- s.Run(ctx)
	}()

	waitForServer(t, addr)

	cancel()
	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after context cancellation")
	}

	ln, err := net.Listen("tcp", addr)
	require.NoError(t, err, "port %s should be released before Run returns", addr)
	assert.NoError(t, ln.Close())
}

func TestAPIServer_RunCleanExitOnExternalShutdown(t *testing.T) {
	addr := fmt.Sprintf("127.0.0.1:%d", findFreePort())
	s := NewAPIServer(WithListenAddress([]string{addr}))
	require.NoError(t, s.Init())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- s.Run(ctx)
	}()

	waitForServer(t, addr)

	require.NoError(t, s.Shutdown())

	select {
	case err := <-errCh:
		assert.NoError(t, err, "Run should treat http.ErrServerClosed as a clean exit")
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit after external Shutdown")
	}
}

func TestAPIServer_PreCancelledContextDoesNotBind(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	s := NewAPIServer(WithListenAddress([]string{ln.Addr().String()}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	assert.NoError(t, s.Run(ctx))
}

func TestAPIServer_ShutdownIdempotent(t *testing.T) {
	s := NewAPIServer()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- s.Shutdown()
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		assert.NoError(t, err)
	}
	assert.NoError(t, s.Shutdown())
}
