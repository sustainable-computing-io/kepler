// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sustainable-computing-io/kepler/test/common"
)

// Timing constants for workload tests.
// Based on Kepler's monitor.interval (3s) and CPU usage ratio lag.
const (
	// waitForLoad: wait for load to appear in metrics (2+ collection cycles)
	waitForLoad = 15 * time.Second

	// waitForStable: wait for stable baseline readings
	waitForStable = 12 * time.Second

	// proportionalEnergyWindow is 4 monitor intervals (3s). A single watts
	// scrape follows the latest refresh, which can be ~1.5s with 500ms
	// staleness; 75/25 CPU-time ratio stddev is ~0.12 over 1.5s and
	// ~0.01 over 12s.
	proportionalEnergyWindow = 12 * time.Second

	// proportionalRatioDelta is ±10% around the expected 3.0 high/low
	// ratio (band 2.7–3.3) of energy accumulated over
	// proportionalEnergyWindow.
	proportionalRatioDelta = 0.3
)

// TestPowerIncreasesUnderLoad verifies that node power increases when CPU load is applied
func TestPowerIncreasesUnderLoad(t *testing.T) {
	_, scraper := setupKeplerWithWorkloadSupport(t)

	require.True(t, WaitForValidCPUMetrics(t, scraper, 30*time.Second),
		"Kepler should have valid CPU metrics before test")

	baselineSnapshot, err := scraper.TakeSnapshot()
	require.NoError(t, err, "Failed to take baseline snapshot")

	baselinePower := baselineSnapshot.SumValues("kepler_node_cpu_watts", nil)
	baselineActive := baselineSnapshot.SumValues("kepler_node_cpu_active_watts", nil)
	baselineUsage, _ := baselineSnapshot.GetValue("kepler_node_cpu_usage_ratio", nil)

	t.Logf("Baseline: total=%.2f W, active=%.2f W, usage=%.2f%%",
		baselinePower, baselineActive, baselineUsage*100)

	StartWorkload(t,
		WithWorkloadName("load-test"),
		WithCPUWorkers(2),
		WithCPULoad(80),
	)

	time.Sleep(waitForStable)

	loadedSnapshot, err := scraper.TakeSnapshot()
	require.NoError(t, err, "Failed to take loaded snapshot")

	loadedPower := loadedSnapshot.SumValues("kepler_node_cpu_watts", nil)
	loadedActive := loadedSnapshot.SumValues("kepler_node_cpu_active_watts", nil)
	loadedUsage, _ := loadedSnapshot.GetValue("kepler_node_cpu_usage_ratio", nil)

	t.Logf("Under load: total=%.2f W, active=%.2f W, usage=%.2f%%",
		loadedPower, loadedActive, loadedUsage*100)

	t.Logf("Power delta: total=%.2f W, active=%.2f W",
		loadedPower-baselinePower, loadedActive-baselineActive)

	assert.Greater(t, loadedUsage, baselineUsage, "CPU usage ratio should increase under load")
}

// TestWorkloadPowerAttribution checks power and process metadata for each CPU worker.
func TestWorkloadPowerAttribution(t *testing.T) {
	_, scraper := setupKeplerWithWorkloadSupport(t)
	workload := StartWorkload(t,
		WithWorkloadName("attribution-test"),
		WithCPUWorkers(2),
		WithCPULoad(70),
	)

	workers := waitForWorkerMetrics(t, scraper, workload, "kepler_process_cpu_watts", "running")
	for pid, metric := range workers {
		assert.Contains(t, metric.Labels["comm"], "stress", "worker PID %d", pid)
		assert.NotEmpty(t, metric.Labels["exe"], "worker PID %d", pid)
	}
}

// TestTerminatedWorkloadTracking checks that stopped workers retain their
// energy for export and no longer draw power as running processes.
func TestTerminatedWorkloadTracking(t *testing.T) {
	_, scraper := setupKeplerWithWorkloadSupport(t)
	require.True(t, WaitForValidCPUMetrics(t, scraper, 30*time.Second))

	workload := StartWorkload(t,
		WithWorkloadName("terminated-test"),
		WithCPUWorkers(2),
		WithCPULoad(80),
	)

	waitForWorkerMetrics(t, scraper, workload, "kepler_process_cpu_watts", "running")
	require.NoError(t, workload.Stop())
	waitForWorkerMetrics(t, scraper, workload, "kepler_process_cpu_joules_total", "terminated")

	after, err := scraper.TakeSnapshot()
	require.NoError(t, err)
	afterPower, _ := FindWorkloadPower(after, workload)
	assert.Zero(t, afterPower, "stopped workers should no longer draw running power")
}

// TestProportionalPowerAttribution verifies workloads with higher CPU get proportionally more power,
// and that process power still sums to node active power under load
func TestProportionalPowerAttribution(t *testing.T) {
	_, scraper := setupKeplerWithWorkloadSupport(t)

	// Start two workloads with different CPU loads
	// Using 25% vs 75% for a 3:1 ratio
	workloadLow := StartWorkload(t,
		WithWorkloadName("low-load"),
		WithCPUWorkers(1),
		WithCPULoad(25),
	)

	workloadHigh := StartWorkload(t,
		WithWorkloadName("high-load"),
		WithCPUWorkers(1),
		WithCPULoad(75),
	)

	ctx, cancel := context.WithTimeout(context.Background(), waitForLoad)
	defer cancel()

	var first *common.MetricsSnapshot
	err := common.WaitForCondition(ctx, time.Second, func() bool {
		s, snapErr := scraper.TakeSnapshot()
		if snapErr != nil {
			return false
		}
		_, lowFound := FindWorkloadEnergy(s, workloadLow)
		_, highFound := FindWorkloadEnergy(s, workloadHigh)
		if !lowFound || !highFound {
			return false
		}
		first = s
		return true
	})
	require.NoError(t, err, "both workloads should appear in kepler_process_cpu_joules_total")

	time.Sleep(proportionalEnergyWindow)

	second, err := scraper.TakeSnapshot()
	require.NoError(t, err, "Failed to take second snapshot")

	lowStart, _ := FindWorkloadEnergy(first, workloadLow)
	highStart, _ := FindWorkloadEnergy(first, workloadHigh)
	lowEnd, lowFound := FindWorkloadEnergy(second, workloadLow)
	highEnd, highFound := FindWorkloadEnergy(second, workloadHigh)

	lowDelta := lowEnd - lowStart
	highDelta := highEnd - highStart

	t.Logf("Low load (25%%): found=%v, delta=%.4f J", lowFound, lowDelta)
	t.Logf("High load (75%%): found=%v, delta=%.4f J", highFound, highDelta)
	t.Logf("Energy window: %s", proportionalEnergyWindow)

	require.True(t, lowFound, "Low-load workload should be detected in metrics")
	require.True(t, highFound, "High-load workload should be detected in metrics")
	require.Greater(t, lowDelta, 0.0, "Low-load workload should have positive energy delta")
	require.Greater(t, highDelta, 0.0, "High-load workload should have positive energy delta")

	assert.Greater(t, highDelta, lowDelta,
		"Higher CPU load should result in higher energy attribution")

	ratio := highDelta / lowDelta
	t.Logf("Energy ratio (high/low): %.2f over %s (expected ~3.0 for 75%%/25%%)", ratio, proportionalEnergyWindow)
	assert.InDelta(t, 3.0, ratio, proportionalRatioDelta, "Energy ratio should be ~3.0 for 75%/25% CPU load")

	// Zone totals alone would still balance if both workers' watts were assigned to one PID.
	for _, workload := range []*Workload{workloadLow, workloadHigh} {
		watts, found := FindWorkloadPower(second, workload)
		require.True(t, found, "missing kepler_process_cpu_watts for %s (PIDs %v)", workload.name, workload.PIDs())
		assert.Greater(t, watts, 0.0, "expected positive power for %s (PIDs %v)", workload.name, workload.PIDs())
	}
	assertProcessPowerSumsToNodeActive(t, second)
}
