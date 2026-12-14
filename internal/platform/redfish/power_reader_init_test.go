// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package redfish

import (
	"log/slog"
	"testing"
	"time"

	"github.com/stmcginnis/gofish/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	redfishcfg "github.com/sustainable-computing-io/kepler/config/redfish"
	"github.com/sustainable-computing-io/kepler/internal/platform/redfish/testutil"
)

func TestPowerReaderInitFailureLogout(t *testing.T) {
	for _, tc := range []struct {
		name       string
		forceError testutil.ErrorType
		watts      float64
		wantErr    string
	}{
		{"both APIs unavailable", testutil.ErrorMissingBothAPIs, 150, "neither PowerSubsystem nor Power API is available"},
		{"both APIs report zero watts", testutil.ErrorNone, 0, "neither PowerSubsystem nor Power API is available"},
		{"missing chassis", testutil.ErrorMissingChassis, 150, "failed to get chassis collection"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testutil.ServerConfig{
				Username:   "admin",
				Password:   "password",
				EnableAuth: true,
				ForceError: tc.forceError,
				PowerWatts: tc.watts,
			}
			server := testutil.NewServer(cfg)
			defer server.Close()

			reader := NewPowerReader(&redfishcfg.BMCDetail{
				Endpoint: server.URL(),
				Username: cfg.Username,
				Password: cfg.Password,
				Insecure: true,
			}, 30*time.Second, slog.New(slog.DiscardHandler))

			require.ErrorContains(t, reader.Init(), tc.wantErr)
			assert.Equal(t, []string{"login", "logout"}, server.SessionEvents())
			assert.Nil(t, reader.client)
			_, err := reader.ReadAll()
			require.ErrorContains(t, err, "BMC client is not initialized")
		})
	}
}

func TestPowerReader_determineStrategy_EdgeCases(t *testing.T) {
	for _, tc := range []struct {
		name    string
		chassis []*schemas.Chassis
		wantErr string
	}{
		{"empty chassis list", []*schemas.Chassis{}, "no chassis available for testing"},
		{"nil chassis in list", []*schemas.Chassis{nil, nil}, "neither PowerSubsystem nor Power API is available"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := NewPowerReader(&redfishcfg.BMCDetail{}, 30*time.Second, slog.New(slog.DiscardHandler))
			strategy, err := reader.determineStrategy(tc.chassis)
			require.ErrorContains(t, err, tc.wantErr)
			assert.Equal(t, UnknownStrategy, strategy)
		})
	}
}
