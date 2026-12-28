// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package redfish

import (
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	redfishcfg "github.com/sustainable-computing-io/kepler/config/redfish"
	"github.com/sustainable-computing-io/kepler/internal/device"
	"github.com/sustainable-computing-io/kepler/internal/platform/redfish/testutil"
)

func TestPowerReaderFallbackToPowerAPI(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  testutil.ServerConfig
	}{
		{"missing power subsystem", testutil.ServerConfig{ForceFallback: true}},
		{"missing power supply metrics", testutil.ServerConfig{ForceError: testutil.ErrorMissingPowerSupplyMetrics}},
		{"no power supply metrics links", testutil.ServerConfig{NoPowerSupplyMetricsLinks: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			cfg.Username = "admin"
			cfg.Password = "password"
			cfg.EnableAuth = true
			cfg.PowerWatts = 150
			server, reader := newSessionServerWithConfig(t, cfg)
			require.Equal(t, PowerStrategy, reader.strategy)

			// Read a fresh, fractional value through the deprecated Power API.
			server.SetPowerWatts(189.5)
			chassis, err := reader.ReadAll()
			require.NoError(t, err)
			require.NotEmpty(t, chassis)
			require.NotEmpty(t, chassis[0].Readings)
			reading := chassis[0].Readings[0]
			assert.Equal(t, PowerControlSource, reading.SourceType)
			assert.Equal(t, "0", reading.SourceID)
			assert.Equal(t, "System Power Control", reading.SourceName)
			assert.Equal(t, 189.5*device.Watt, reading.Power)
		})
	}
}

func TestPowerReaderStrategyConsistency(t *testing.T) {
	server, reader := newSessionServerWithConfig(t, testutil.ServerConfig{
		Username:   "admin",
		Password:   "password",
		EnableAuth: true,
		PowerWatts: 150.5,
	})
	require.Equal(t, PowerSubsystemStrategy, reader.strategy)

	chassis, err := reader.ReadAll()
	require.NoError(t, err)
	require.NotEmpty(t, chassis)
	require.NotEmpty(t, chassis[0].Readings)
	reading := chassis[0].Readings[0]
	assert.Equal(t, PowerSupplySource, reading.SourceType)
	assert.Equal(t, 150.5*device.Watt, reading.Power)

	// A failure after initialization must not switch the selected API.
	server.SetError(testutil.ErrorMissingPowerSubsystem)
	_, err = reader.ReadAll()
	require.ErrorContains(t, err, "no chassis with valid power readings found")
	assert.Zero(t, server.APICallCount("Power"))
}

func TestPowerReaderFailsChassisWhenPowerSupplyMetricsFail(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	server := testutil.NewServer(testutil.ServerConfig{
		Username:   "admin",
		Password:   "password",
		PowerWatts: 200.0,
		EnableAuth: true,
	})
	defer server.Close()

	powerReader := NewPowerReader(&redfishcfg.BMCDetail{
		Endpoint: server.URL(),
		Username: "admin",
		Password: "password",
		Insecure: true,
	}, 30*time.Second, logger)
	require.NoError(t, powerReader.Init())
	defer powerReader.Close()
	require.Equal(t, PowerSubsystemStrategy, powerReader.strategy)

	// PS2 starts failing after Init picked PowerSubsystem. Reporting PS1 alone
	// would understate the chassis power, so the chassis is dropped.
	server.SetFailingPowerSupplyMetrics("PS2")

	chassisList, err := powerReader.ReadAll()
	require.Error(t, err)
	assert.Empty(t, chassisList)
}

func TestPowerReaderInitFallsBackWhenPowerSupplyMetricsFail(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	server := testutil.NewServer(testutil.ServerConfig{
		Username:                  "admin",
		Password:                  "password",
		PowerWatts:                200.0,
		EnableAuth:                true,
		FailingPowerSupplyMetrics: "PS2",
	})
	defer server.Close()

	powerReader := NewPowerReader(&redfishcfg.BMCDetail{
		Endpoint: server.URL(),
		Username: "admin",
		Password: "password",
		Insecure: true,
	}, 30*time.Second, logger)
	require.NoError(t, powerReader.Init())
	defer powerReader.Close()
	assert.Equal(t, PowerStrategy, powerReader.strategy)

	chassisList, err := powerReader.ReadAll()
	require.NoError(t, err)
	require.Len(t, chassisList, 1)
	require.Len(t, chassisList[0].Readings, 1)
	assert.Equal(t, PowerControlSource, chassisList[0].Readings[0].SourceType)
	assert.Equal(t, Power(200.0)*device.Watt, chassisList[0].Readings[0].Power)
}

func TestPowerReaderFailsChassisWhenPowerSupplyMetricsReadZero(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	server := testutil.NewServer(testutil.ServerConfig{
		Username:   "admin",
		Password:   "password",
		PowerWatts: 200.0,
		EnableAuth: true,
	})
	defer server.Close()

	powerReader := NewPowerReader(&redfishcfg.BMCDetail{
		Endpoint: server.URL(),
		Username: "admin",
		Password: "password",
		Insecure: true,
	}, 30*time.Second, logger)
	require.NoError(t, powerReader.Init())
	defer powerReader.Close()

	chassisList, err := powerReader.ReadAll()
	require.NoError(t, err)
	require.Len(t, chassisList, 1)
	for _, reading := range chassisList[0].Readings {
		assert.Equal(t, PowerSupplySource, reading.SourceType)
		assert.Equal(t, Power(200.0)*device.Watt, reading.Power)
	}

	// The supplies go idle. PowerSupplyMetrics reads 0, so every supply is
	// skipped and the chassis has no reading.
	server.SetPowerWatts(0)

	chassisList, err = powerReader.ReadAll()
	require.Error(t, err)
	assert.Empty(t, chassisList)
}
