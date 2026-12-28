// SPDX-FileCopyrightText: 2025 The Kepler Authors
// SPDX-License-Identifier: Apache-2.0

package prometheus

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	prom "github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/sustainable-computing-io/kepler/config"
	"github.com/sustainable-computing-io/kepler/internal/monitor"
	"github.com/sustainable-computing-io/kepler/internal/platform/redfish"
)

// MockMonitor mocks the Monitor interface
type MockMonitor struct {
	mock.Mock
}

func (m *MockMonitor) Init() error {
	args := m.Called()
	return args.Error(0)
}

func (m *MockMonitor) Run(ctx context.Context) error {
	args := m.Called(ctx)
	return args.Error(0)
}

func (m *MockMonitor) Shutdown() error {
	args := m.Called()
	return args.Error(0)
}

func (m *MockMonitor) Name() string {
	args := m.Called()
	return args.String(0)
}

func (m *MockMonitor) Snapshot() (*monitor.Snapshot, error) {
	args := m.Called()
	if s := args.Get(0); s != nil {
		return s.(*monitor.Snapshot), args.Error(1)
	}
	return nil, args.Error(1)
}

func (m *MockMonitor) DataChannel() <-chan struct{} {
	args := m.Called()
	return args.Get(0).(<-chan struct{})
}

func (m *MockMonitor) ZoneNames() []string {
	args := m.Called()
	return args.Get(0).([]string)
}

// MockAPIRegistry mocks the APIRegistry interface
type MockAPIRegistry struct {
	mock.Mock
}

func (m *MockAPIRegistry) Register(endpoint, summary, description string, handler http.Handler) error {
	args := m.Called(endpoint, summary, description, handler)
	return args.Error(0)
}

func TestExporter_Name(t *testing.T) {
	mockMonitor := &MockMonitor{}
	mockMonitor.On("DataChannel").Return(make(<-chan struct{}))
	mockRegistry := &MockAPIRegistry{}

	exporter := NewExporter(mockMonitor, mockRegistry)

	assert.Equal(t, "prometheus", exporter.Name())
}

func TestExporter_Init(t *testing.T) {
	t.Run("starts successfully", func(t *testing.T) {
		mockMonitor := &MockMonitor{}
		mockMonitor.On("DataChannel").Return(make(<-chan struct{}))
		mockRegistry := &MockAPIRegistry{}

		// Setup the mock expectations
		mockRegistry.On("Register", "/metrics", "Metrics", "Prometheus metrics", mock.Anything).Return(nil)

		exporter := NewExporter(mockMonitor, mockRegistry)
		err := exporter.Init()
		assert.NoError(t, err)

		mockRegistry.AssertExpectations(t)
	})

	t.Run("registry returns error", func(t *testing.T) {
		mockMonitor := &MockMonitor{}
		mockMonitor.On("DataChannel").Return(make(<-chan struct{}))
		mockRegistry := &MockAPIRegistry{}

		// Setup the mock to return an error
		expectedErr := errors.New("register error")
		mockRegistry.On("Register", "/metrics", "Metrics", "Prometheus metrics", mock.Anything).Return(expectedErr)

		exporter := NewExporter(mockMonitor, mockRegistry)

		// Init should return the error immediately
		err := exporter.Init()

		assert.Error(t, err)
		assert.Equal(t, expectedErr, err)
		mockRegistry.AssertExpectations(t)
	})

	t.Run("with invalid collector", func(t *testing.T) {
		mockMonitor := &MockMonitor{}
		mockMonitor.On("DataChannel").Return(make(<-chan struct{}))
		mockRegistry := &MockAPIRegistry{}

		// Create an exporter with an unknown collector
		exporter := NewExporter(
			mockMonitor,
			mockRegistry,
			WithDebugCollectors([]string{"unknown_collector"}),
		)

		// Init should return an error
		err := exporter.Init()

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unknown collector: unknown_collector")
		mockRegistry.AssertNotCalled(t, "Register")
	})

	t.Run("with multiple valid collectors", func(t *testing.T) {
		mockMonitor := &MockMonitor{}
		mockMonitor.On("DataChannel").Return(make(<-chan struct{}))
		mockRegistry := &MockAPIRegistry{}

		mockRegistry.On("Register", "/metrics", "Metrics", "Prometheus metrics", mock.Anything).Return(nil)

		// Create an exporter with multiple valid collectors
		gauge := prom.NewGauge(prom.GaugeOpts{Name: "test_gauge"})
		exporter := NewExporter(
			mockMonitor,
			mockRegistry,
			WithDebugCollectors([]string{"go", "process"}),
			WithCollectors(map[string]prom.Collector{"test": gauge}),
		)

		err := exporter.Init()
		assert.NoError(t, err)
		mockRegistry.AssertExpectations(t)

		// All of them should end up in the registry that /metrics serves
		families, err := exporter.registry.Gather()
		assert.NoError(t, err)
		names := make([]string, 0, len(families))
		for _, family := range families {
			names = append(names, family.GetName())
		}
		assert.Subset(t, names, []string{"go_goroutines", "process_cpu_seconds_total", "test_gauge"})
	})
}

func TestWithOptions(t *testing.T) {
	t.Run("WithLogger", func(t *testing.T) {
		customLogger := slog.Default().With("custom", "logger")
		opts := DefaultOpts()

		WithLogger(customLogger)(&opts)

		assert.Equal(t, customLogger, opts.logger)
	})

	t.Run("WithDebugCollectors", func(t *testing.T) {
		opts := DefaultOpts()
		assert.True(t, opts.debugCollectors["go"]) // From default

		collectors := []string{"process", "custom"}
		WithDebugCollectors(collectors)(&opts)

		assert.False(t, opts.debugCollectors["go"]) // should override default
		assert.True(t, opts.debugCollectors["process"])
		assert.True(t, opts.debugCollectors["custom"])
	})

	t.Run("WithNodeName", func(t *testing.T) {
		opts := DefaultOpts()
		WithNodeName("test-node")(&opts)
		assert.Equal(t, "test-node", opts.nodeName)
	})

	t.Run("WithMetricsLevel", func(t *testing.T) {
		opts := DefaultOpts()
		WithMetricsLevel(1)(&opts)
		assert.Equal(t, config.Level(1), opts.metricsLevel)
	})

	t.Run("WithPlatformDataProvider", func(t *testing.T) {
		opts := DefaultOpts()
		// Any mock struct can be used, nil is fine for this interface check
		WithPlatformDataProvider(nil)(&opts)
		assert.Nil(t, opts.platformDataProvider)
	})
}

type mockPlatformProvider struct{}

func (m *mockPlatformProvider) Power() (*redfish.PowerReading, error) { return nil, nil }
func (m *mockPlatformProvider) NodeName() string                      { return "test-node" }
func (m *mockPlatformProvider) BMCID() string                         { return "test-bmc" }

func TestExporter_CreateCollectors(t *testing.T) {
	mockMonitor := &MockMonitor{}
	mockMonitor.On("DataChannel").Return(make(<-chan struct{}))

	// create Collectors
	coll, err := CreateCollectors(
		mockMonitor,
		WithLogger(slog.Default()),
		WithProcFSPath("/proc"),
		WithPlatformDataProvider(&mockPlatformProvider{}),
	)
	time.Sleep(50 * time.Millisecond)

	// Verify mocks
	mockMonitor.AssertExpectations(t)

	assert.NoError(t, err)
	assert.Len(t, coll, 5) // build_info, power, cpu_info, gpu_info, platform
}
