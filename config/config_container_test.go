// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"
)

func TestContainerRuntimeDefaults(t *testing.T) {
	runtime := DefaultConfig().Container.Runtime
	assert.False(t, ptr.Deref(runtime.Enabled, true), "the lookup must be opt-in")
	assert.Equal(t, "unix:///var/run/docker.sock", runtime.Endpoint)
}

func TestContainerRuntimeYAML(t *testing.T) {
	cfg, err := Load(strings.NewReader(`
container:
  runtime:
    enabled: true
    endpoint: " unix:///run/podman/podman.sock "
`))
	require.NoError(t, err)
	assert.True(t, *cfg.Container.Runtime.Enabled)
	assert.Equal(t, "unix:///run/podman/podman.sock", cfg.Container.Runtime.Endpoint)

	cfg, err = Load(strings.NewReader("container: {runtime: {enabled: true}}"))
	require.NoError(t, err)
	assert.Equal(t, "unix:///var/run/docker.sock", cfg.Container.Runtime.Endpoint)
}

func TestContainerRuntimeEndpointValidation(t *testing.T) {
	for _, endpoint := range []string{"", "/var/run/docker.sock", "tcp://127.0.0.1:2375", "unix://", "unix://docker.sock", "unix://var/run/docker.sock"} {
		t.Run(endpoint, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Container.Runtime.Endpoint = endpoint
			assert.NoError(t, cfg.Validate(SkipHostValidation), "the endpoint is unused when disabled")

			cfg.Container.Runtime.Enabled = ptr.To(true)
			assert.ErrorContains(t, cfg.Validate(SkipHostValidation), "invalid container.runtime.endpoint")
		})
	}
}
