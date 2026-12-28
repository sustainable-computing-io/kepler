// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMetricsHaveRequiredLabels verifies that metrics have their required labels
func TestMetricsHaveRequiredLabels(t *testing.T) {
	_, scraper := setupKeplerForTest(t)

	require.True(t, WaitForValidCPUMetrics(t, scraper, 30*time.Second),
		"Kepler should have valid CPU metrics before testing labels")

	tests := []struct {
		name           string
		metricName     string
		requiredLabels []string
	}{
		{
			name:           "node metrics have zone labels",
			metricName:     "kepler_node_cpu_watts",
			requiredLabels: []string{"zone"},
		},
		{
			name:           "process metrics have required labels",
			metricName:     "kepler_process_cpu_watts",
			requiredLabels: []string{"pid", "comm", "exe", "type", "state", "zone"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			metrics, err := scraper.ScrapeMetric(tc.metricName)
			require.NoError(t, err, "Failed to scrape %s", tc.metricName)
			require.NotEmpty(t, metrics, "Should have %s metrics", tc.metricName)

			for _, m := range metrics {
				for _, label := range tc.requiredLabels {
					assert.Contains(t, m.Labels, label,
						"%s should have %s label", tc.metricName, label)
				}
			}

			// Log sample data for debugging
			if tc.metricName == "kepler_node_cpu_watts" {
				zones := make(map[string]bool)
				for _, m := range metrics {
					zones[m.Labels["zone"]] = true
				}
				t.Logf("Found RAPL zones: %v", zones)
			}
			if tc.metricName == "kepler_process_cpu_watts" {
				t.Logf("Sample processes found:")
				for i, m := range metrics {
					if i >= 5 {
						break
					}
					t.Logf("  PID=%s comm=%s power=%.4f W",
						m.Labels["pid"], m.Labels["comm"], m.Value)
				}
			}
		})
	}
}

// TestMetricsArePositiveOrZero verifies that power metrics are non-negative
func TestMetricsArePositiveOrZero(t *testing.T) {
	_, scraper := setupKeplerForTest(t)

	require.True(t, WaitForValidCPUMetrics(t, scraper, 30*time.Second),
		"Kepler should have valid CPU metrics before testing values")

	snapshot, err := scraper.TakeSnapshot()
	require.NoError(t, err, "Failed to take snapshot")

	nodeWatts := snapshot.GetAllWithName("kepler_node_cpu_watts")
	for _, m := range nodeWatts {
		assert.GreaterOrEqual(t, m.Value, float64(0), "Node CPU watts should be >= 0")
	}

	processWatts := snapshot.GetAllWithName("kepler_process_cpu_watts")
	for _, m := range processWatts {
		assert.GreaterOrEqual(t, m.Value, float64(0), "Process CPU watts should be >= 0")
	}

	nodeJoules := snapshot.GetAllWithName("kepler_node_cpu_joules_total")
	for _, m := range nodeJoules {
		assert.GreaterOrEqual(t, m.Value, float64(0), "Node CPU joules should be >= 0")
	}

	t.Logf("Verified %d node watts, %d process watts, %d node joules metrics are non-negative",
		len(nodeWatts), len(processWatts), len(nodeJoules))
}
