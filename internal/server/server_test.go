// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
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
