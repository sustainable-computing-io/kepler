// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package redfish

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sustainable-computing-io/kepler/config"
	"github.com/sustainable-computing-io/kepler/internal/device"
	"github.com/sustainable-computing-io/kepler/internal/platform/redfish/testutil"
)

const testMonitorStaleness = 30 * time.Second // Test monitor staleness duration

// defaultRedfishConfig returns a default redfish config for testing
func defaultRedfishConfig(configFile string, nodeName string) config.Redfish {
	return config.Redfish{
		NodeName:    nodeName, // Pre-resolved NodeName
		ConfigFile:  configFile,
		HTTPTimeout: 5 * time.Second, // Use 5s HTTP timeout for testing
	}
}

func TestNewService(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	// Create a test server for valid endpoint URLs
	server := testutil.NewServer(testutil.ServerConfig{
		Username:   "admin",
		Password:   "password",
		PowerWatts: 150.0,
		EnableAuth: true,
	})
	defer server.Close()

	type expectation struct {
		error bool
	}

	tt := []struct {
		name          string
		configContent string
		nodeName      string
		expect        expectation
	}{{
		name: "ValidConfiguration",
		configContent: `
nodes:
  test-node: test-bmc
bmcs:
  test-bmc:
    endpoint: "` + server.URL() + `"
    username: "admin"
    password: "password"
    insecure: true
`,
		nodeName: "test-node",
		expect: expectation{
			error: false,
		},
	}, {
		name: "NodeNotFound",
		configContent: `
nodes:
  other-node: test-bmc
bmcs:
  test-bmc:
    endpoint: "` + server.URL() + `"
    username: "admin"
    password: "password"
    insecure: true
`,
		nodeName: "missing-node",
		expect: expectation{
			error: true,
		},
	}, {
		name: "InvalidConfigFile",
		configContent: `
invalid: yaml: content
`,
		nodeName: "test-node",
		expect: expectation{
			error: true,
		},
	}}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			// Create temporary config file
			tmpDir, err := os.MkdirTemp("", "service_test")
			require.NoError(t, err)
			defer func() { _ = os.RemoveAll(tmpDir) }()

			configFile := filepath.Join(tmpDir, "config.yaml")
			err = os.WriteFile(configFile, []byte(tc.configContent), 0644)
			require.NoError(t, err)

			redfishCfg := defaultRedfishConfig(configFile, tc.nodeName)
			service, err := NewService(redfishCfg, logger, WithStaleness(testMonitorStaleness))

			if tc.expect.error {
				assert.Error(t, err)
				assert.Nil(t, service)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, service)

			// Verify service properties
			assert.Equal(t, "platform.redfish", service.Name())
			// Client is now managed internally by PowerReader
			assert.NotNil(t, service.powerReader)
			// Verify configuration
			assert.Equal(t, testMonitorStaleness, service.staleness)
			assert.Equal(t, 5*time.Second, service.httpTimeout)

			assert.Equal(t, tc.nodeName, service.NodeName())
			assert.Equal(t, "test-bmc", service.BMCID())
		})
	}
}

func TestServiceConcurrentAccessPowerSubsystem(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	scenario := testutil.TestScenario{
		Config: testutil.ServerConfig{
			Username:   "admin",
			Password:   "password",
			PowerWatts: 180.0,
			EnableAuth: true,
			// PowerSubsystem API is used by default (ForceFallback: false)
		},
	}

	server := testutil.CreateScenarioServer(scenario)
	defer server.Close()

	// Create and initialize service
	service := createTestService(t, server, logger)
	service.staleness = time.Millisecond // so concurrent reads also hit the BMC, not only the cache
	err := service.Init()
	require.NoError(t, err)

	// Test that we can collect data on-demand
	readings, err := service.Power()
	assert.NoError(t, err)
	assert.NotEmpty(t, readings)

	// Test concurrent reads - PowerSubsystem API returns multiple power supply readings
	const numReaders = 10
	var wg sync.WaitGroup

	for range numReaders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				readings, err := service.Power()
				if err == nil && readings != nil && len(readings.Chassis) > 0 && len(readings.Chassis[0].Readings) > 0 {
					// With standardized mock server: each power supply reports full chassis power (180W)
					expectedPower := 180 * device.Watt // Each power supply reports the full chassis power for consistency
					assert.Equal(t, expectedPower, readings.Chassis[0].Readings[0].Power)
				}
			}
		}()
	}

	// Concurrent data collection
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 10 {
			_, _ = service.Power()
			time.Sleep(10 * time.Millisecond)
		}
	}()

	wg.Wait()

	// Cleanup
	err = service.Shutdown()
	assert.NoError(t, err)
}

func TestServiceStalenessCache(t *testing.T) {
	server := testutil.NewServer(testutil.ServerConfig{
		Username:   "admin",
		Password:   "password",
		PowerWatts: 200,
	})
	defer server.Close()

	service := createTestService(t, server, slog.New(slog.DiscardHandler))
	require.NoError(t, service.Init())
	defer func() { assert.NoError(t, service.Shutdown()) }()

	assertPower := func(want Power) {
		t.Helper()
		reading, err := service.Power()
		require.NoError(t, err)
		require.NotNil(t, reading)
		require.NotEmpty(t, reading.Chassis)
		require.NotEmpty(t, reading.Chassis[0].Readings)
		assert.Equal(t, want, reading.Chassis[0].Readings[0].Power)
	}

	// Exercise both sides of the configured staleness limit without sleeping.
	ageCache := func(age time.Duration) {
		service.mu.Lock()
		defer service.mu.Unlock()
		service.cachedReading.Timestamp = time.Now().Add(-age)
	}

	assertPower(200 * device.Watt)
	server.SetPowerWatts(1)
	ageCache(testMonitorStaleness / 2)
	assertPower(200 * device.Watt)

	// A 1 W supply is valid and its refreshed reading must also be cached.
	ageCache(2 * testMonitorStaleness)
	assertPower(device.Watt)
	server.SetPowerWatts(300)
	assertPower(device.Watt)
}

func TestServiceShutdownIdempotent(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	scenario := testutil.TestScenario{
		Config: testutil.ServerConfig{
			Username:   "admin",
			Password:   "password",
			PowerWatts: 150.0,
			EnableAuth: true,
		},
	}

	server := testutil.CreateScenarioServer(scenario)
	defer server.Close()

	// Create and initialize service
	service := createTestService(t, server, logger)
	err := service.Init()
	require.NoError(t, err)

	// First shutdown
	err = service.Shutdown()
	assert.NoError(t, err)

	// Second shutdown should be safe
	err = service.Shutdown()
	assert.NoError(t, err)

	// Third shutdown should also be safe
	err = service.Shutdown()
	assert.NoError(t, err)
}

// Helper function to create a test service with mock server
func createTestService(t *testing.T, server *testutil.Server, logger *slog.Logger) *Service {
	// Create temporary config file
	tmpDir, err := os.MkdirTemp("", "service_test")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })

	configContent := `
nodes:
  test-node: test-bmc
bmcs:
  test-bmc:
    endpoint: "` + server.URL() + `"
    username: "admin"
    password: "password"
    insecure: true
`

	configFile := filepath.Join(tmpDir, "config.yaml")
	err = os.WriteFile(configFile, []byte(configContent), 0644)
	require.NoError(t, err)

	// Create service
	redfishCfg := defaultRedfishConfig(configFile, "test-node")
	service, err := NewService(redfishCfg, logger, WithStaleness(testMonitorStaleness))
	require.NoError(t, err)

	return service
}

func TestServiceGracefulDegradation(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	t.Run("Kepler continues when BMC is unreachable", func(t *testing.T) {
		// Simulate a BMC that rejects authentication (common scenario)
		server := testutil.NewServer(testutil.ServerConfig{
			Username:   "admin",
			Password:   "password",
			PowerWatts: 150.0,
			EnableAuth: true,
			ForceError: testutil.ErrorAuth,
		})
		defer server.Close()

		service := createTestService(t, server, logger)

		// Init should NOT fail - graceful degradation
		err := service.Init()
		assert.NoError(t, err, "Init should not fail for BMC connection issues")

		// Service should be marked unavailable
		assert.False(t, service.IsAvailable())

		// Power() should return informative error
		_, err = service.Power()
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "BMC was unreachable during initialization")
		assert.Zero(t, server.APICallCount("PowerSubsystem"))
		assert.Zero(t, server.APICallCount("Power"))

		// Shutdown should work normally
		err = service.Shutdown()
		assert.NoError(t, err)
	})

	t.Run("Service works normally when BMC is reachable", func(t *testing.T) {
		server := testutil.NewServer(testutil.ServerConfig{
			Username:   "admin",
			Password:   "password",
			PowerWatts: 200.0,
			EnableAuth: true,
		})
		defer server.Close()

		service := createTestService(t, server, logger)

		// Init should succeed
		err := service.Init()
		require.NoError(t, err)

		// Service should be available
		assert.True(t, service.IsAvailable())

		// Power() should return data
		readings, err := service.Power()
		require.NoError(t, err)
		require.NotNil(t, readings)
		require.NotEmpty(t, readings.Chassis)

		err = service.Shutdown()
		assert.NoError(t, err)
	})
}
