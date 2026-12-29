// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package collector

import (
	"errors"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/sustainable-computing-io/kepler/internal/platform/redfish"
)

const (
	// Prometheus namespace for Kepler platform metrics
	platformSubsystem = "platform"
)

// RedfishDataProvider defines the interface for getting platform power data
type RedfishDataProvider interface {
	Power() (*redfish.PowerReading, error) // On-demand method for all chassis
	NodeName() string                      // Node name
	BMCID() string                         // BMC identifier
}

// PlatformCollector collects platform power metrics from Redfish BMC
type PlatformCollector struct {
	logger  *slog.Logger
	redfish RedfishDataProvider

	// Static metadata
	nodeName string // Node identifier
	bmcID    string // BMC identifier

	// Metric descriptors
	wattsDesc *prometheus.Desc
}

// NewRedfishCollector creates a new platform collector
func NewRedfishCollector(redfish RedfishDataProvider, logger *slog.Logger) (*PlatformCollector, error) {
	if redfish == nil {
		return nil, errors.New("RedfishDataProvider cannot be nil - platform collector requires a data provider to function")
	}
	if logger == nil {
		logger = slog.Default()
	}

	return &PlatformCollector{
		logger:   logger,
		redfish:  redfish,
		nodeName: sanitizeLabelValue(redfish.NodeName()),
		bmcID:    sanitizeLabelValue(redfish.BMCID()),
		wattsDesc: prometheus.NewDesc(
			prometheus.BuildFQName(keplerNS, platformSubsystem, "watts"),
			"Current platform power in watts from BMC (PowerSubsystem or deprecated Power API)",
			[]string{"source", "node_name", "bmc_id", "chassis_id", "source_id", "source_name", "source_type"},
			nil,
		),
	}, nil
}

// Describe sends the descriptors of platform metrics to the provided channel
func (c *PlatformCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.wattsDesc
}

// Collect gathers platform power metrics and sends them to the provided channel
func (c *PlatformCollector) Collect(ch chan<- prometheus.Metric) {
	// Get all chassis power readings using the new simplified interface
	powerReading, err := c.redfish.Power()
	if err != nil {
		c.logger.Error("Failed to get chassis power readings", "error", err)
		return
	}

	// If no power reading is available, don't emit metrics
	if powerReading == nil || len(powerReading.Chassis) == 0 {
		c.logger.Debug("No platform power readings available")
		return
	}

	// Emit metrics for each power reading in each chassis (PowerSupply or PowerControl)
	for _, chassis := range powerReading.Chassis {
		for _, reading := range chassis.Readings {
			// Label order must match the descriptor: source, node_name, bmc_id, chassis_id, source_id, source_name, source_type
			labels := []string{
				"redfish",
				c.nodeName,
				c.bmcID,
				sanitizeLabelValue(chassis.ID),
				sanitizeLabelValue(reading.SourceID),
				sanitizeLabelValue(reading.SourceName),
				sanitizeLabelValue(string(reading.SourceType)),
			}

			// Emit current power metric (output from PowerSupply or consumption from PowerControl)
			ch <- prometheus.MustNewConstMetric(
				c.wattsDesc,
				prometheus.GaugeValue,
				float64(reading.Power.Watts()),
				labels...,
			)

			c.logger.Debug("Collected platform power metrics",
				"node.name", c.nodeName,
				"bmc.id", c.bmcID,
				"chassis.id", chassis.ID,
				"source.id", reading.SourceID,
				"source.name", reading.SourceName,
				"source.type", reading.SourceType,
				"power.watts", reading.Power,
				"age", time.Since(powerReading.Timestamp).Seconds())
		}
	}
}
