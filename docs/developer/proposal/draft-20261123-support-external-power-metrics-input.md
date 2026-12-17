# Support External Power Metrics Input

**Status**: Draft  
**Authors**: @brunnert @kfaseela @iacker  
**Reviewers**: @sthaha @bitflicker64 @nikimanoledaki  
**Approvers**: @sunya-ch  
**Editor**:  
**Created**:  
**Last Updated**:

## Summary

This proposal introduces a mechanism for Kepler to consume externally measured or vendor-reported power and energy metrics. External sources include Prometheus-compatible monitoring systems backed by power distribution units (PDUs), BMCs, and other infrastructure sensors, as well as standardized device energy metrics exposed through Kubernetes Dynamic Resource Allocation (DRA) drivers. The enhancement builds on the work in [PR #2390](https://github.com/sustainable-computing-io/kepler/pull/2390) and the motivation described in [issue #2543](https://github.com/sustainable-computing-io/kepler/issues/2543). It aims to reuse Kepler's existing power attribution and Prometheus export pipeline while preserving the distinction between directly measured values and estimated power attributed to workloads. The design should accommodate multiple input backends, retain existing native power meters as fallbacks, and avoid requiring Kepler to implement a separate integration for every hardware vendor.

## Problem Statement

Kepler collects hardware power measurements and attributes energy consumption to nodes, containers, pods, and processes. However, the availability, scope, and accuracy of power measurements depend on the underlying hardware and supported interfaces.

External infrastructure monitoring systems can already measure power at different boundaries. For example, a PDU or BMC may expose total node power through an exporter, with metrics collected and aggregated by Prometheus or VictoriaMetrics. Similarly, accelerator vendors may expose power, energy, utilization, and device characteristics through standardized interfaces such as future DRA energy-related attributes.

Currently, these sources are not integrated through a common external-input mechanism in Kepler. Supporting them independently risks introducing vendor-specific code, duplicate collection logic, and inconsistent attribution semantics.

Kepler already consumes one external, whole-node power source: the experimental Redfish BMC integration introduced in EP-001. Redfish chassis power is exported as platform-level power through separate collectors and is intentionally kept outside the CPU power attribution pipeline. As a result, Kepler can report whole-node power but cannot attribute it to workloads, nor reconcile it with component-level measurements such as RAPL. Out-of-band sources other than Redfish (e.g., IPMI) are not supported.

Two recent contributions encounter the same limitation from different directions. [PR #2390](https://github.com/sustainable-computing-io/kepler/pull/2390) proposes a Prometheus-based input that retrieves externally measured power and feeds it into Kepler's power monitoring pipeline. Its motivating use case is node power measured by PDUs and exported through Prometheus. Like Redfish, this measures the whole node rather than the CPU, so it does not fit the existing CPU meter semantics. [Issue #2543](https://github.com/sustainable-computing-io/kepler/issues/2543) identifies a complementary need: consuming vendor-reported GPU power and energy metrics through standardized DRA interfaces. These report device totals without per-process information, so they do not fit the existing GPU meter contract either.

These cases share a common gap. Kepler can ingest measurements at scopes other than the CPU package or a single GPU device, but it has no common model for describing a measurement’s scope, combining it with native meters, or attributing it to workloads.

### Current Limitations

1. **Hardware-dependent measurement availability**: Some systems lack supported interfaces such as RAPL or GPU-specific power APIs, limiting the availability of direct power measurements.  
2. **Vendor-specific integration burden**: Supporting additional accelerators and infrastructure sensors through dedicated implementations increases maintenance effort and reduces portability.  
3. **Limited external metric ingestion**: Power measurements already available in Prometheus-compatible systems cannot be consumed generically by Kepler without an appropriate input backend.  
4. **Scope mismatch with existing meters:** Whole-node sources (Redfish today; PDUs via Prometheus) are reported separately and not attributed, because Kepler’s attribution assumes CPU- or device-scoped measurements.

## Goals

* **Primary Goal**: Enable Kepler to consume external power-related metrics, including power, energy, and relevant device utilization metrics, from external sources.  
* **Primary Goal**: Integrate external measurements with Kepler's native measurement mechanisms, allowing external and native sources to complement each other while avoiding double counting and preserving measurement consistency.   
* **Secondary Goal**: Attribute power and energy consumption to the corresponding workloads and resources based on their usage and the applicable attribution hints or methods. The attribution method SHOULD account for the measurement source, scope, and available resource utilization information, while distinguishing directly measured values from attributed estimates.  
* **Secondary Goal**: Provide initial reference implementations and usage examples of pluggable external metric sources, demonstrating how external measurements can be integrated into Kepler's measurement and attribution pipeline. Initial examples SHOULD include a Prometheus-compatible source for externally measured power and a path for integrating vendor-reported device metrics through standardized interfaces.

## Non-Goals

* Supporting every vendor-specific power metric source out of the box.  
* Replacing existing native power measurement mechanisms.  
* Defining new power attribution algorithms beyond integrating external measurements with existing attribution methods.  
* Building a general-purpose external metrics collection or proxy system.

## Requirements

### Functional Requirements

* **FR-1**: Support configurable external sources of power-related metrics, including power, energy, and utilization.  
* **FR-2**: Integrate external metrics with native measurements while avoiding double counting.  
* **FR-3**: Attribute power and energy to workloads based on resource usage and the applicable attribution method or hints.  
* **FR-4**: Validate incoming metrics for correctness, freshness, units, and resource identity.  
* **FR-5**: Provide initial reference implementations and examples of pluggable metric sources.  
* **FR-6**: Preserve backward compatibility with existing configurations and measurement mechanisms.

### Non-Functional Requirements

* **Performance**: Minimize collection overhead and avoid blocking the monitoring pipeline.  
* **Reliability**: Handle unavailable, stale, or invalid external metrics gracefully.  
* **Security**: Protect credentials and validate external inputs.  
* **Maintainability**: Provide an extensible interface for adding new metric sources.  
* **Testability**: Include automated tests for integration, validation, and attribution behavior.

## Proposed Solution

### High-Level Architecture

Introduce a common measurement and attribution pipeline that integrates native and external power metrics into Kepler. Measurement sources provide power or energy data for specific hardware domains, while attribution methods determine how that consumption is assigned to workloads based on resource usage and attribution hints.

The solution brings Kepler’s external power sources under one model. It covers the existing [Redfish BMC integration (EP-001)](https://github.com/sustainable-computing-io/kepler/blob/main/docs/developer/proposal/EP-001-redfish-support.md), the Prometheus-based power input proposed in PR #2390, and future sources such as vendor-reported device metrics through DRA, as described in issue #2543. Redfish is in scope because it already provides externally measured whole-node power. Today that power is exported separately and not attributed to workloads. Aligning Redfish with the other external sources lets its measurements go through the same normalization, reconciliation, and attribution steps. The existing Redfish platform metrics stay unchanged.

```text
                     Measurement Sources
  ┌────────────────────┬──────────────────────────────┐
  │ Native/Internal    │ External (out-of-band)       │
  │ (in-band)          │                               │
  │ RAPL, hwmon, NVML  │ Redfish (existing, EP-001)   │
  │                    │ Prometheus (PR #2390)        │
  │                    │ DRA (future, #2543)          │
  └────────────────────┴──────────────────────────────┘
                            |
                            v
                Measurement Normalization
             (unit, timestamp, identity, scope)
                            |
                            v
           Domain Selection and Reconciliation
           (source precedence, overlap handling)
                            |
                            v
                    Power Attribution
               ┌────────────┴────────────┐
               │                         │
           Idle Power              Dynamic Power
            Baseline                Usage-based
           allocation               allocation
               │                         │
               └────────────┬────────────┘
                            v
                 Workload Power / Energy
                            |
                            v
                   Kepler Metric Export
```

The measurement source and attribution method SHOULD be independent concepts. This allows Kepler to reuse existing native attribution mechanisms for compatible external measurements while supporting alternative attribution methods when additional usage information is available.

### Measurement Integration

Native and external sources SHOULD provide normalized measurements to a common interface. Each measurement SHOULD identify its source, hardware domain, unit, timestamp, and associated node or device.

The integration MUST account for the scope of each measurement:

* **Complementary domains**: Measurements covering distinct hardware domains, such as CPU package energy from RAPL and GPU energy from an external source, MAY be attributed independently and combined at the appropriate aggregation level.  
* **Overlapping domains**: When multiple sources measure the same domain, Kepler MUST apply an explicit source-selection or reconciliation policy rather than adding the measurements together.  
* **Whole-node measurements**: External PDU measurements MAY be used for node-level reporting or workload attribution through an appropriate method. They MUST NOT be treated as CPU-only measurements or added to component measurements that they already include.

Where possible, Kepler SHOULD retain direct measurements at their original scope and distinguish them from workload-attributed estimates.

### Attribution Integration

Kepler SHOULD reuse its existing attribution methods when external measurements are compatible with the corresponding hardware domain and available usage information.

For external measurements that require a different attribution strategy, Kepler SHOULD support configurable attribution methods based on resource usage and available attribution hints.

Where appropriate, the attribution model MAY separate power into idle and dynamic components:

* **Idle power**: Determined using a zero baseline, a configured fixed value, or measurements collected during a verified idle period. The default allocation policy SHOULD distribute idle power equally among eligible workloads.  
* **Dynamic power**: Distributed proportionally to the relevant workload usage metric or attribution hint.

The implementation MUST define behavior when usage information is unavailable or total usage is zero. It MUST also preserve measurement scope and avoid double counting across overlapping domains.

The idle/dynamic model SHOULD complement existing attribution mechanisms ([https://github.com/sustainable-computing-io/kepler/blob/main/docs/developer/power-attribution-guide.md](https://github.com/sustainable-computing-io/kepler/blob/main/docs/developer/power-attribution-guide.md)) rather than replace them unconditionally. Source-specific methods, such as existing GPU attribution, SHOULD remain available when they are more appropriate.

### Key Design Choices

1. **Reuse existing attribution**: Follow the architecture and algorithms in the Power Attribution Guide.  
2. **Decouple sources from attribution**: Allow different measurement sources to use the same attribution method when their semantics are compatible.  
3. **Preserve measurement scope**: Distinguish CPU, GPU, and whole-node measurements to prevent incorrect aggregation and double counting.  
4. **Support pluggable inputs**: Provide an initial Prometheus-based source and an extension path for standardized device metrics such as DRA.  
5. **Provide reference examples**: Demonstrate how an external source integrates with native measurements and the existing attribution pipeline.

## Detailed Design

The package structure and interfaces below build on and enhance [draft-20260128-composition-based-power-meter.md](draft-20260128-composition-based-power-meter.md), Kepler's composition-based power meter EP, which replaces the native `CPUPowerMeter`/`GPUPowerMeter`/`EnergyZone` architecture with `meter.EnergySource`/`PowerSource`/`ResourceInformer`/`Meter`. The rest of this section refers to it as "the composition EP" rather than citing its PR number throughout.

### Package Structure

The exact file layout SHOULD follow the current Kepler architecture. The following is a proposed logical organization rather than a requirement to create every package immediately.

```
internal/
├── energy_source/
│   ├── local/                     # rename from meter (PR #2469, merged)
│   │   ├── rapl/
│   │   ├── hwmon/
│   │   └── gpu/
│   └── external/                 # the package this proposal introduces
│       └── prometheus/
├── telemetry/                    # the package this proposal introduces
│   └── normalize/
├── resource/                     # unchanged; workload/PID/pod discovery
├── monitor/                      # unchanged; single-writer collection + attribution loop
├── platform/
│   └── redfish/                  # unchanged; existing EP-001 BMC integration
├── exporter/
│   └── prometheus/                # unchanged
└── server/                       # unchanged
```

This builds on the composition EP's merged meter layout, renamed and regrouped under `energy_source/`: `energy_source/local` is the composition EP's `internal/device/meter/` (PR #2469), and `energy_source/external` is this proposal's own package. `telemetry/normalize` holds source-agnostic concepts such as `Domain`/`Kind` normalization, so the same normalization applies to local and external sources alike. `energy_source/external/` and `telemetry/normalize/` are the only new packages. `energy_source/external/` sits next to `energy_source/local/` rather than above or below it: both produce readings that `internal/monitor/` consumes. Neither package depends on the other.

* `energy_source/external/`: Defines the `ExternalSource` interface and `Measurement` type (see API/Interface Changes below). Owns connection lifecycle, polling, and per-backend parsing (acquisition).
  * `energy_source/external/prometheus/`: The Prometheus adapter from [PR #2390](https://github.com/sustainable-computing-io/kepler/pull/2390), reworked to implement `ExternalSource`.
  * A future DRA adapter is an example of what else could live under `energy_source/external/`, once the upstream DRA energy-attribute contract exists ([issue #2543](https://github.com/sustainable-computing-io/kepler/issues/2543)). No `dra/` folder is created by this proposal; it is not implemented until that contract lands.
* `resource/`, `monitor/`, `platform/redfish/`, `exporter/`, `server/`: Existing packages, unchanged by this proposal. `monitor/` is where normalization and reconciliation between external readings and local meter readings happens (processing and attribution, Phase 2), and where idle/dynamic attribution for external measurements would plug in alongside the existing attribution logic once [issue #2470](https://github.com/sustainable-computing-io/kepler/issues/2470) lands.

The implementation SHOULD avoid creating a second parallel monitoring pipeline if the existing meter interfaces can accommodate the required behavior.

### API/Interface Changes

The design below is written against the composition EP's architecture, not the native one it replaces.

Introduce a normalized measurement representation that captures the value, unit, source, identity, scope, and timestamp. `Domain` is defined under [draft-20260128-composition-based-power-meter.md](draft-20260128-composition-based-power-meter.md)'s attribution package, not in `energy_source/external`, so the same domain concept applies to local and external sources alike; the snippets below reference `Domain` as an imported type rather than redeclaring it. This proposal needs that package to recognize domains the composition EP has no native meter for:

```go
// attribution.Domain is an open string, matching meter.Meter.Category().
type Domain = string

const (
    DomainNode    Domain = "node"    // whole node power, e.g. PDU or Redfish
    DomainNetwork Domain = "network"
    DomainStorage Domain = "storage"
)
```

```go
// Kind says whether a Measurement is an instant power reading or a running
// energy counter. This maps directly to the composition EP's source split:
// KindEnergy sources back an EnergyToPowerAdapter, KindPower sources back
// a PowerToEnergyDeltaAdapter.
type Kind int

const (
    KindPower  Kind = iota // instant reading, in Watts
    KindEnergy             // running counter, in Joules
)

// Identity is the device or node a Measurement belongs to. UUID is used to
// match up readings from different sources that describe the same
// hardware, for example native NVML and an external DCGM exporter both
// reporting the same GPU.
type Identity struct {
    UUID   string
    Labels map[string]string // labels as reported by the source, e.g. Prometheus series labels
}
```

`WorkloadRef` lives in `internal/resource`, since workload identity is resource's concern rather than an external source's. `Measurement.Workload` below is typed as `*resource.WorkloadRef`, needing at least:

```go
// resource.WorkloadRef is the workload a Measurement belongs to, when the
// source already reports it per workload, for example a Prometheus query
// already grouped by pod. If nil, the Measurement is device or node level
// and still needs to be attributed to a workload.
type WorkloadRef struct {
    VMID          string
    PodName       string
    PodNamespace  string
    ContainerName string
    PID           uint32 // 0 when the source has no PID, e.g. DRA
}
```

```go
// internal/energy_source/external (new package)

// Measurement is one reading from an external source, in a common format.
type Measurement struct {
    Origin    string // name of the ExternalSource that produced this, from ExternalSource.Name()
    Domain    Domain
    Kind      Kind
    Identity  Identity
    Workload  *resource.WorkloadRef
    Value     float64
    Timestamp time.Time
    Reset     bool // true if the energy counter restarted since the last reading
}

// ExternalSource is implemented by each external backend, such as Prometheus
// or DRA. It only reports device or node level power. Per process
// attribution, where needed, is handled separately downstream.
// Implementations must be safe to call from multiple goroutines: Collect()
// runs on the source's own polling schedule, not the monitor's collection
// goroutine, so a Measurement handed to the monitor must be a safe,
// immutable snapshot at the point it is returned.
type ExternalSource interface {
    service.Service         // Name() returns the source name
    service.Initializer     // Init() connects to the source
    service.Shutdowner      // Shutdown() disconnects from the source
    service.LivenessChecker // IsAlive() reports whether the source is healthy

    // Collect returns new readings since the last call. If the source is
    // unavailable, it returns an error for that call instead of blocking or
    // panicking. There is no separate reconnect method: when IsAlive()
    // reports unhealthy, the caller calls Init() again.
    Collect() ([]Measurement, error)

    // CollectionPeriod is how often the source refreshes its data. This is
    // used to tell how old a reading is, since some sources, like
    // Prometheus, only know when they scraped a value, not when it
    // actually changed.
    CollectionPeriod() time.Duration
}
```

`meter.Meter.Read()` is called from the monitor's single-writer goroutine; native sources don't need their own concurrency. An `ExternalSource` still does, because polling an HTTP endpoint or a Kubernetes API has latency and failure modes sysfs/NVML reads don't. The boundary is: `ExternalSource` owns its own goroutine and produces immutable `Measurement` values; whatever adapts those into a `meter.EnergySource`/`PowerSource` for the monitor's single-writer loop reads the latest value without blocking, the same pattern the monitor already uses when reading a cache that a background poller updates.

`Measurement` does not carry a separate unit field. `Kind` already fixes the unit, `KindPower` is always Watts and `KindEnergy` is always Joules, the same way `device.Power` and `device.Energy` already fix their units today.

Unit conversion (scale, e.g. milliwatts vs. watts) is a separate concern from `Kind`, which only fixes the physical quantity (power vs. energy), not the scale. Where that conversion happens, in the adapter that produces a `Measurement` or as a separate normalization step before a `meter.EnergySource`/`PowerSource` is built, is an open question for this proposal.

`Origin` records which `ExternalSource` produced the measurement. This matters once measurements from more than one external backend are compared or merged, for example a Prometheus source and a DRA source both reporting the same node, so the caller can always tell where a given reading came from.

`meter.EnergySource` wraps around at a known `MaxEnergy()` value, because a hardware register has a fixed width, the same contract `EnergyZone` had previously. An external energy counter does not have a known maximum, it can restart from zero at any point, for example after a driver reload. So `Measurement.Reset` is not the same kind of event as a hardware wraparound. When `Reset` is true, the caller must not compute a delta against the previous reading for that `Identity`, and should start accumulating again from this value.

Two capabilities are deliberately left out of `ExternalSource` and shaped as separate, optional interfaces instead, following the existing pattern used by `IdlePowerConfigurable` and `DCGMEndpointConfigurable` in [internal/device/gpu/interface.go](../../../internal/device/gpu/interface.go):

```go
// ComponentIdentifiable is for sources that report power for more than one
// component. Whether one source can cover multiple components, or each
// component needs its own source, is the composition EP's own concern.
type ComponentIdentifiable interface {
    Components() []Domain
}

// AttributionSplit is for sources that can report idle and dynamic power
// separately. This is tracked in the idle power attribution issue (#2470).
type AttributionSplit interface {
    GetIdlePower(Identity) (device.Power, error)
    GetDynamicPower(Identity) (device.Power, error)
}
```

Component identification and idle/dynamic attribution are not redefined here. Component identification belongs to [draft-20260128-composition-based-power-meter.md](draft-20260128-composition-based-power-meter.md), and idle/dynamic attribution is tracked in [issue #2470](https://github.com/sustainable-computing-io/kepler/issues/2470). `ExternalSource` composes with whatever those efforts land on, the same way native meters do.

The composition EP's device composition table has CPU, DRAM, uncore, and platform as separate single-category `Meter`s even though they all read from the same RAPL sysfs tree, one `Meter` per category rather than one meter reporting many categories. Whether an `ExternalSource` implementing `ComponentIdentifiable` should follow the same one-meter-per-category split, or whether external sources need their own answer, is Niki/Leonor/Laura's call and is not resolved here.

`meter.ResourceInformer.Utilization()` is `map[uint32]float64`, keyed by PID. DRA/ResourceClaim attribution is pod/container-level, and DRA never gives Kepler a PID. A `WorkloadRef` with `PID == 0` and a pod/container name set cannot be turned into a `ResourceInformer` as that interface is written today. This needs either an extension to `ResourceInformer` (a second method keyed by pod/container ID) or a sibling interface for non-PID attribution, since it affects how any non-process-aware source, not just ours, can attribute power.

This `ExternalSource` interface does not change `meter.EnergySource`, `meter.PowerSource`, `meter.ResourceInformer`, or `meter.Meter`. `PowerMonitor` gets one new, optional field, `externalSources []external.ExternalSource`, the same way it already has `gpuMeters []gpu.GPUPowerMeter` today and will have `meters []meter.Meter` once the composition EP's Phase 6 lands. If no external source is configured, that list is empty, and nothing changes for existing installations. Comparing an `ExternalSource` reading against a native meter that covers the same domain and identity, for example DCGM versus NVML for the same GPU, is handled in Phase 2, not by this interface. Native meters do not need to implement `ExternalSource`: Phase 2 reads their `meter.MeterReading` values directly and compares them against `Measurement`s at reconciliation time, instead of forcing a native `Meter` to also produce `Measurement`s.

This interface is illustrative. The final interface MUST be aligned with the composition EP's power meter lifecycle, zone model, concurrency rules, and energy accumulation logic rather than the retired `CPUPowerMeter`/`GPUPowerMeter`/`EnergyZone` ones.

The design SHOULD also distinguish instantaneous power readings from cumulative energy counters rather than relying exclusively on the generic `Kind` field. A production interface may need explicit reading semantics, counter-reset information, freshness metadata, and support for multiple devices or zones.

The Prometheus adapter SHOULD use the official Prometheus HTTP API or an appropriately maintained compatible client. It MUST validate the response type, series cardinality, value, and timestamp before returning a measurement.

The DRA adapter SHOULD be developed separately once the relevant upstream interfaces and data contracts are sufficiently defined. It MUST NOT introduce a dependency on a hypothetical standardized DRA API before that API exists.

## Configuration

External input SHOULD be opt-in and configured through Kepler's existing configuration system. The Prometheus backend should be selectable through the current meter-selection mechanism where its semantics fit that mechanism.

### Main Configuration Changes

[ TODO ]

## Deployment Examples

### Kubernetes Environment

[ TODO ]

### Standalone Deployment

[ TODO ]

### Example External Metric Pipeline

[ TODO ]

## GPU reference case, dcgm-exporter and NVML

Same sensor. Kepler's NVIDIA meter reads nvmlDeviceGetPowerUsage and nvmlDeviceGetTotalEnergyConsumption. DCGM fills DCGM_FI_DEV_POWER_USAGE with the same nvmlDeviceGetPowerUsage call (DcgmCacheManager.cpp). I ran both on the CNCF A10. Kepler's GPU energy and the DCGM energy counter agreed within 0.1% over 99, 147 and 252 s windows, for example 14139 J against 14138 J.

[https://github.com/sustainable-computing-io/kepler/actions/runs/42029156886](https://github.com/sustainable-computing-io/kepler/actions/runs/42029156886)

So on one node they are one measurement read twice. They overlap fully, and Kepler should pick one per GPU UUID rather than add them.

### Where a GPU can be counted twice

* Native NVML and external DCGM both enabled for the same UUID.  
* Inside a node source. PDU or Redfish power includes the GPU boards, so node level attribution should only use what is left after CPU and GPU, clamped at zero.  
* In dcgm-exporter itself. With --kubernetes-virtual-gpus it copies the full device value to every pod sharing the GPU (kubernetes.go). A sum by pod then counts a shared GPU once per pod.

### Freshness

At the dcgm-exporter default collect interval of 30 s, its power lagged nvidia-smi by about 27 s on each load change. Through a Prometheus instant query it stayed at 149 W for 28 s after the GPU went idle. Meanwhile timestamp() said the sample was at most 14 s old. Prometheus only knows the scrape time. Over the 90 s load phase, the 30 s power gauge times the interval gave 28% less energy than the counter delta. The counter delta matched NVML.

### Proposal for the GPU source

* Key on the GPU UUID. Kepler exports gpu_uuid and dcgm-exporter exports UUID.  
* Native NVML first. DCGM only when Kepler can't use NVML.  
* With DCGM, take energy from the counter delta and handle a reset after a driver reload. Staleness has to come from the collect interval, since the Prometheus timestamp doesn't show it.  
* Idle stays at device level, as today. Only active power is split between processes.  
* DCGM has no per-process power, so without NVML the split would come from the pod mapping.

One input for the out-of-band interface. The GPU case needs one series per UUID, and #2390 currently accepts a single aggregated series.

Not covered yet. MIG (the A10 has none), DRA, nodes with several GPUs, and a Kubernetes deployment, since the runner used Docker.

## Testing Strategy

### Test Coverage

* **Unit Tests**:  
  * Validate configuration parsing, defaults, and invalid combinations.  
  * Validate successful Prometheus API responses.  
  * Validate malformed responses, empty results, and multiple series.  
  * Reject negative and non-finite power values where unsupported.  
  * Test request timeouts, authentication failures, TLS errors, and HTTP errors.  
  * Verify that sensitive information is redacted from logs and error messages.  
  * Test timestamp handling, stale readings, cumulative counter resets, and missing samples.  
  * Verify meter initialization and fallback behavior.  
  * Verify that external input selection does not accidentally discard explicitly configured fallback meters.  
  * Verify that measurements with incompatible scopes cannot be combined unintentionally.  
  * Test concurrent reads and shutdown behavior.  
* **Integration Tests**:  
  * Run Kepler against a mock Prometheus HTTP API.  
  * Verify that valid external power readings reach the monitoring pipeline and produce expected energy increments.  
  * Verify that endpoint failures do not corrupt existing energy counters.  
  * Verify that a failed external meter falls back to another configured meter when supported.  
  * Verify that node identity mapping selects the intended series.  
  * Verify that native and external meters do not double count overlapping measurement scopes.  
* **End-to-End Tests**:  
  * Validate an external power input using a reproducible test environment and mock or simulated measurements.  
  * Where hardware is available, validate a real PDU or BMC exporter integration.  
  * Add DRA-specific end-to-end coverage only after a stable upstream device metric contract and suitable test environment exist.  
* **Regression Tests**:  
  * Confirm that existing Kepler configurations work without external inputs.  
  * Confirm that existing native meter selection and exported metrics retain their established behavior.  
  * Confirm that missing or invalid external samples never cause non-finite energy values to be accumulated.

A numerical coverage percentage SHOULD be established after the relevant packages and interfaces are agreed upon. All new validation and failure-handling branches MUST be covered by automated tests.

### Test Infrastructure

The initial implementation SHOULD use Go's standard HTTP test server or an equivalent mock HTTP client to simulate the Prometheus API. Test fixtures SHOULD include valid scalar results, multiple time series, stale samples, malformed responses, and non-finite numeric values.

Hardware-based integration tests are useful for validating actual measurement boundaries and sampling behavior, but they MUST NOT be the only way to exercise the feature in CI.

DRA integration tests SHOULD use fixtures or a suitable fake device/resource interface, with optional hardware-backed testing in an appropriate development environment.

## Migration and Compatibility

### Backward Compatibility

The feature MUST be opt-in. Existing installations that do not select an external input MUST retain their current meter selection and metric behavior.

Existing native power meters SHOULD remain supported. When the external backend is added to a meter preference list, its behavior MUST follow the documented selection and fallback rules.

The implementation MUST NOT silently change the meaning of existing metrics. If an existing metric is extended to represent a different measurement scope or provenance, that change requires an explicit compatibility assessment. New metrics or labels SHOULD be introduced only when they provide necessary information and do not create unbounded cardinality.

The external input MUST NOT require all supported hardware to expose power through Prometheus or DRA.

### Migration Path

1. **Phase 1: No-change upgrade.** Users upgrade Kepler without enabling the external input. The existing native power collection continues unchanged.  
2. **Phase 2: Configure an external source.** Users configure the Prometheus endpoint and a query that resolves to the intended node or device.  
3. **Phase 3: Validate measurements.** Users verify the source's units, scope, identity mapping, timestamp behavior, and measurement freshness.  
4. **Phase 4: Enable the input.** Users add the external backend to the applicable meter-selection configuration and validate its startup behavior.  
5. **Phase 5: Validate attribution.** Users compare source measurements with Kepler's exported measurements and confirm that overlapping power domains are not counted twice.  
6. **Phase 6: Adopt future DRA inputs.** Users may enable standardized device inputs when supported by their Kepler version, DRA implementation, and vendor drivers.

### Rollback Strategy

1. Remove the external backend from the relevant meter-selection configuration.  
2. Restore the previously used native meter preference order.  
3. Restart or redeploy Kepler according to the deployment's configuration reload behavior.  
4. Verify that the previous metrics are available and energy counters are accumulating normally.  
5. Investigate the failed source using logs and diagnostics before attempting to re-enable it.

The external input MUST NOT require destructive changes to existing data or configuration. Operators SHOULD retain their previous configuration and Prometheus recording rules until the external input has been validated.

**Metrics Output**

[ TODO ]

## Implementation Plan

### Phase 1: Extend Package Structure, API/Interface Change, Configuration to support out-of-band power meter sources - Q1/2027

* Define a common interface for out-of-band sources (e.g., Prometheus, DRA API)  - Faseela, Andreas  
  * Update on [https://github.com/sustainable-computing-io/kepler/pull/2390](https://github.com/sustainable-computing-io/kepler/pull/2390)  
  * With communication establishment - Connect / Reconnect / Disconnect / Collect  
  * Given measurement granularity / type  
    * Gauge or counter  
    * Collection period  
    * Healthy collector  
    * Labels for vm (id) / pod (name/namespace) / container (name/namespace) / process (pid)  
* Extend to support component identification. Revisit [Composition-based power meter PR](https://github.com/sustainable-computing-io/kepler/pull/2469)  - Niki,  Leonor, Laura  
  * Design choices?  
    * One source - multiple components  
    * One component - one source  
* Extend to support idle/dynamic attribution where applicable. Revisit [Idle Power Attribution Issue](https://github.com/sustainable-computing-io/kepler/issues/2470) - Leonor   
  * GetDynamicPower  
  * GetIdlePower

### Phase 2: Introduce Measurement/Attribution Integration - Q2/2027

* Design how to integrate the external Prometheus source with existing meter selection. Depending on design choice of Phase 1 for composition-based power meter.  
* Handle measurement scope and overlapping sources  
  * Fulfilling missing attributions of dynamic value (network, storage)

### Phase 3: Demonstrate Reference Implementations - Q3/2027

* PDU (Rittal Exporter) (superset)  
* CoHDi DRA driver (disjoint)  
* GPU DCGM exporter (subset)

### Phase 4: Validation and Documentation

* Add unit and integration tests.  
* Document configuration, attribution behavior, and limitations.

## Risks and Mitigations

### Technical Risks

* **Overlapping measurements**: Prevent double counting through domain-aware source selection.  
* **Inaccurate attribution**: Use appropriate usage metrics and document estimation limitations.  
* **Unavailable or stale data**: Validate measurements and handle missing data gracefully.

### Operational Risks

* **Configuration complexity**: Provide sensible defaults and deployment examples.  
* **Source incompatibility**: Define a common interface and validate units, identity, and measurement scope.

## Alternatives Considered

### Alternative 1: Replace Native Meters

* **Description**: Use external measurements instead of native sources such as RAPL.  
* **Reason for Rejection**: Loses native measurement capabilities and may reduce accuracy.

### Alternative 2: Implement Source-Specific Attribution

* **Description**: Build a separate attribution pipeline for each external source.  
* **Reason for Rejection**: Duplicates existing logic and increases maintenance costs.

### Alternative 3: Expose External Metrics Only (current)

* **Description**: Export external measurements **without integrating them into attribution.**  
* **Reason for Rejection**: Does not support consistent workload-level power and energy accounting.

## Success Metrics

* **Functional**: Successfully ingest external power metrics and integrate them with native measurements and attribution.  
* **Attribution Accuracy**: Avoid double counting and produce consistent workload-level power and energy estimates.  
* **Extensibility**: Provide a working reference implementation and documented interface for adding external sources.  
* **Reliability**: Handle missing, stale, and invalid measurements without disrupting native monitoring.

## Open Questions

* How should Kepler select or reconcile multiple sources measuring the same hardware domain, especially when external measurements overlap with native meters like RAPL?  
* Should external measurements reuse existing attribution methods where applicable, or introduce a common idle/dynamic power model with configurable idle-power estimation and usage-based dynamic attribution?  
* How should idle power be determined and allocated among eligible workloads? Should alternative allocation policies be supported?  
* Which external metric sources and attribution methods should be included in the initial implementation?  
* How should Kepler handle missing, stale, or invalid external measurements while preserving reliable native monitoring?

**Deconstructing the Power Stack**

| Telemetry Tier | Source Layer | What it Captures | Key Limitations |
| :---- | :---- | :---- | :---- |
| **PDU (Rack Level)** | Smart PDU / Outlet | Total rack or server draw (AC input) | Includes **PSU conversion losses** (P_loss); lacks per-component granularity. |
| **IPMI / Redfish (Node Level)** | Baseboard Management Controller (BMC) | Total server draw, PSU telemetry, sometimes coarse rail data | Low sampling frequency (~1–5 Hz); aggregated board-level or chassis-level metrics. |
| **Kernel / OS (Component Level)** | RAPL, sysfs, eBPF, /proc | Estimated or measured sub-system power (P_cpu, P_mem, P_gpu) | Requires software modeling; P_residual absorbs motherboard, VRM, and fan overhead. |

### The Reconciliation Challenge

Related Proposal:

- composition-based power meter: [https://github.com/sustainable-computing-io/kepler/pull/2469](https://github.com/sustainable-computing-io/kepler/pull/2469)  
- 

When reconciling power models with hardware reality, the equation expands to account for conversion efficiency:

```text
P_PDU = (P_cpu + P_mem + P_net + P_storage + P_devices + P_residual) / η_PSU
```

Where **η_PSU** is the Power Supply Unit efficiency curve (which varies non-linearly based on load percentage), and **P_residual** encapsulates:

* **VRM (Voltage Regulator Module) losses:** DC-DC conversion heat loss on the motherboard.  
* **Fans and cooling circuitry:** Often overlooked until ambient temperatures spike.  
* **Uninstrumented ASICs & glue logic:** PCH, PCIe switches, and baseboard management overhead.

Modern enterprise servers (HPE, Dell, Lenovo, Supermicro) often expose real-time PSU metrics directly through the BMC via Redfish or IPMI. Instead of calculating efficiency from scratch, you can query the hardware's own internal sensors if the firmware supports it.

### The Two-Part Attribution Framework

Related issue:

- [https://github.com/sustainable-computing-io/kepler/issues/2470](https://github.com/sustainable-computing-io/kepler/issues/2470)

```text
P_total = P_common + P_dynamic

P_common  = Σ(P_idle_i) + P_residual
P_dynamic = P_cpu(%CPU) + P_mem(%MEM) + P_net(%BW) + P_storage(%IO)
```

### **1. The Common Part (P_common)**

This represents the tax of keeping the node alive, powered on, and capable of scheduling work. It includes component idle draws (P_idle_cpu, P_idle_mem, etc.) plus the structural P_residual (fans, PCH, VRMs, BMC).

* **Attribution Strategy:** Because this power is consumed regardless of whether a specific pod/container is actively computing or sitting idle, how should it be split across pods?  
  * **Static Allocation (Namespace / Request-based):** Proportional to CPU/Memory *requests* (guaranteed allocations), treating P_common as an infrastructure reservation fee.  
  * **Equal / Flat Distribution:** Spreading P_residual evenly across all running pods on the node as baseline overhead.  
  * **Exclusion from Workload Energy:** In many FinOps or carbon-accounting models, P_common is treated as "idle waste" or cluster-level overhead and reported separately from application efficiency metrics to incentivize higher cluster packing (bin-packing).  
* However, when a container runs in a cloud-native environment, it inherits the physical reality of the underlying node, but it should **never** subsidize hardware capabilities, accelerators, or subsystems that it has no architectural bindings to. If a pod cannot physically or logically access a component, its attributed idle power and dynamic power for that component must be strictly **0**:

```text
If U_p,i = 0 (pod has no resource request/allocation for this component):
    P_p(i) = 0

Otherwise:
    P_p(i) = P_idle_i × (1 / n(U | U_p,i > 0)) + Σ P_dynamic_i × (U_p,i / ΣU)
```

### **2. The Usage-Dependent Part (P_dynamic)**

This is the incremental energy burned *because* a pod is actively consuming hardware resources. Each component requires a specific telemetry mapping from utilization metrics to watts:

| Component | Telemetry Metric (u or rate) | Modeling Approach |
| :---- | :---- | :---- |
| **P_cpu** | CPU utilization / cycles / instructions (via RAPL / PMCounters) | Linear or multi-variable regression mapping active frequency (P_0 to TDP) against container CPU cgroup usage. |
| **P_mem** | Memory capacity allocated vs. active read/write bytes (or bytes allocated) | Dynamic scaling factor tied to active RAM chips and memory controller activity (e.g., RAPL DRAM domain). |
| **P_net** | Bandwidth usage (β_net in Gbps) | Linear coefficient mapping NIC link state and active packet throughput to power draws derived from hardware spec sheets. |
| **P_storage** | I/O read/write speed (IOPS / MB/s) | Empirical power model scaling with block device active states (NVMe/SSD active vs. idle power state watts). |

\* We shouldn’t introduce nodeMeter until we have all native meters + extended device meters available ? 

Each external device should define clearly what components are included in the power number and either the usage metrics together with idle power and dynamic power per unit or native meter must be provided.

### Estimating Network Power (P_net)

Network interface cards consume a relatively consistent baseline of power just to maintain link states, but power spikes as packets are processed and transferred over the bus.

**The Mathematical Model**

```text
P_net = P_net_idle + (Throughput_current / Throughput_max) × P_net_dynamic
```

**Step-by-Step Implementation**

1. **Find Hardware Coefficients (P_net_idle and P_net_dynamic):** Look up your server's NIC specification sheet or use standard defaults established by green computing models (like [Kepler](https://sustainable-computing.io/) or the [Green Software Foundation](https://greensoftware.foundation/)).  
   * *Example:* A typical 10Gbps PCIe NIC might have a P_net_idle of **4 Watts** and a P_net_dynamic peak of **5 Watts** under full load (9 Watts total). [[1](https://greensoftware.foundation/articles/how-to-measure-the-energy-consumption-of-your-backend-service/)]  
2. **Collect Real-Time Metrics:** Track the active data transfer rate. If you are tracking this inside a Kubernetes environment or host, query Prometheus for:  
   * **container_network_receive_bytes_total** and **container_network_transmit_bytes_total** (aggregated over a rate window, e.g., rate(...[1m])).  
3. **Calculate Utilization Ratio:** Divide your active throughput (converted to bits per second) by the maximum rated capacity of the interface (e.g., 10 Gbps). Multiply this ratio by your dynamic power coefficient and add the idle power.

---

[https://www.cl.cam.ac.uk/~awm22/publication/soham2010characterizing.pdf](https://www.cl.cam.ac.uk/~awm22/publication/soham2010characterizing.pdf)

### Estimating Storage Power (P_storage)

Storage power modeling depends greatly on whether the host is utilizing Solid State Drives (SSDs) or Hard Disk Drives (HDDs). For SSDs, power correlates directly with read/write operations per second (IOPS). For HDDs, mechanical platter spinning results in a much higher idle power baseline.

**The Mathematical Model**

```text
P_storage = P_storage_idle + (ReadSpeed × C_read) + (WriteSpeed × C_write)
```

*Where C_read and C_write are energy cost coefficients per byte or per I/O operation.*

**Step-by-Step Implementation**

1. **Identify Device Profiles:**  
   * **Enterprise NVMe SSD:** Low idle power (~2W–4W), active write peaks (~7W–10W).  
   * **Mechanical HDD:** High idle power (~5W–7W due to spindle motors), active seek peaks (~10W–15W).  
2. **Collect Real-Time Metrics:** Gather data on I/O operations and throughput from the OS kernel or cgroups. In Prometheus, track:  
   * **node_disk_read_bytes_total** / **node_disk_written_bytes_total** (for host level).  
   * **cgroup v2 io.stat** values (for specific containers or pods).  
3. **Apply the Activity Coefficients:**  
   * Calculate your active Read and Write throughput (Bytes/sec).  
   * Multiply them by the manufacturer's active energy cost per byte (often derived by dividing the peak operational wattage by

Key Differences: SSDs vs. HDDs

When analyzing these coefficients, C_read and C_write reflect the underlying physical mechanics of the storage media: 

| Metric | Solid State Drives (SSDs) | Hard Disk Drives (HDDs) |
| ----- | ----- | ----- |
| **Asymmetry** | **C_write ≫ C_read** Writing to flash storage requires a high-voltage electrical charge to clear and program blocks, making writes pull significantly more energy than reads. | **C_write ≈ C_read** Writing and reading both require flipping magnetic domains on a platter. The power draw is nearly identical for both operations. |
| **Primary Power Driver** | **Per-Byte Overhead** Silicon chips scale energy consumption cleanly with data throughput. | **Per-I/O Overhead** Mechanical arms must physically move (seek) across platters. Random IOPS dramatically drive up power. |

Are you planning to hardcode a **fixed coefficient** for a specific drive model into an estimation script, or do you need a way to let a framework dynamically **train and guess these values**?

| Component Component Type | Metric to Track | Approximate P_idle Baseline | Active/Dynamic Scale Factor |
| ----- | ----- | ----- | ----- |
| **SFP+ Fiber NIC** | Net Throughput | ~3W – 4W | ~0.1 to 0.5 Watts per Gbps |
| **10GBASE-T Copper NIC** | Net Throughput | ~6W – 8W | ~0.5 to 1.0 Watts per Gbps |
| **Enterprise NVMe SSD** | Bytes read/written | ~2W – 4W | ~1 to 1.5 Nanojoules per Byte |
| **Mechanical HDD** | IOPS (Drive Seeks) | ~6W – 8W | ~0.5 to 1.5 Watts per 100 IOPS |

### Train and Automate to find power coefficients

Instead of hardcoding manufacturer datasheet values—which do not account for real-world server environments—modern sustainability tools use **Linear Regression (Machine Learning)** to solve for the unknown coefficients dynamically.

**How the Automated Training Works:**

1. **Run a Benchmark:** Run stress tests specifically targeted at network stress (iperf) and disk stress (fio) on a test server while tracking the overall node wattage via an external power meter or IPMI.  
2. **Expose the Residual Power:** Measure your exact CPU and DRAM draw via Intel/AMD RAPL (node_rapl_*). Subtract them from the total power to isolate the combined power of your network, storage, and peripheral components.  
3. **Train the Model:** Use a basic Python tool or the estimator pipeline in a tool like **Kepler** to fit a regression line. The system isolates how many milliwatts are added for every network packet or storage block processed. Once those coefficients are learned, you can discard the hardware power meter and estimate P_net and P_storage strictly via software metrics going forward.

If you want to spin up a quick automated system, I can help you write a **Python regression script** using scikit-learn to process your existing Prometheus metrics and output the exact power coefficients for your specific server hardware. Would you like a template for that?

