<!-- SPDX-FileCopyrightText: 2025 The Kepler Authors -->
<!-- SPDX-License-Identifier: Apache-2.0 -->

# Idle Power Attribution

- **Status**: Draft (unnumbered, for community review)
- **Author**: shashankxrm
- **Reviewers**: leonorfmartins, sunya-ch
- **Approvers**:
- **Editor**:
- **Created**: 2026-12-04
- **Last Updated**: 2026-12-25

Tracker: [sustainable-computing-io/kepler#2470](https://github.com/sustainable-computing-io/kepler/issues/2470).

## Summary

Kepler already splits node CPU energy into active and idle using node CPU usage, and it already keeps GPU idle as a device-level baseline. Workloads still receive only active power. This proposal defines idle, activation, and dynamic power for Kepler, catalogs four idle-extraction methods, and states what must be decided before implementation. It does not choose a first-cut method and does not change runtime behavior.

## Problem Statement

A CPU, GPU, or other meter continues to draw power when no workload is doing useful work. If that baseline is mixed into workload energy, jobs look more expensive than the work they caused. If it is dropped from the model entirely, chargeback and SCI-style accounting miss a large share of node power (the [Idle Power Matters](https://sustainable-computing.io/blog/idle-power-matters-kepler-metrics/) post cites SPECpower-style idle in the 20–60% range of power at max utilization). That 20–60% range fits older servers best: across the 270 compliant SPECpower_ssj2008 single-server results with hardware from 2009–2012, idle is a median 30% of full-load wall power (p10–p90 22–46%). On newer hardware the share is lower: across the 524 single-server results with hardware from 2017 or later, it is a median 21% (p10–p90 13–34%).

The 0.10 rewrite kept a node-level CPU idle series but stopped giving processes, containers, pods, and VMs an idle share. GPU monitoring (EP-003) uses a different idle rule: minimum power observed when the device has no compute processes, or a configured watt value. Those two stories are not the same method, and neither matches the extraction methods this proposal catalogs.

### Current Limitations

1. Node CPU idle is `total × (1 − node CPU usage ratio)` from `/proc/stat`, not a hardware idle baseline (`internal/monitor/node.go`).
2. Workload attribution uses only `ActivePower` (`internal/monitor/attribution.go`).
3. GPU idle is device-level min-observed-when-truly-idle or `experimental.gpu.idlePower` (EP-003 / `internal/device/gpu/nvidia/collector.go`).
4. There is no shared get-idle / get-dynamic contract across RAPL, GPU, Redfish, or future external meters.
5. No first-cut extraction method is agreed: intercept, constant, zero_usage, or measure.

## Goals

- **Primary**: Define idle vs activation vs dynamic for Kepler, with activation treated as part of dynamic (`dynamic = total − idle`).
- **Secondary**: Document four idle-extraction methods and their confidence trade-offs, without selecting one.
- **Secondary**: Align with get-idle / get-dynamic used by external metrics (#2720) and component-based metering (#2721), including that a method may be available only for some meters or domains.
- **Secondary**: Keep energy conservation: for a zone or device, idle + dynamic equals measured total (after activation is folded into dynamic).

## Non-Goals

- Implementing intercept, constant, zero_usage, or measure in this proposal.
- Choosing a first-cut method in this draft.
- External metrics ingestion without attribution (#2720).
- The composition-based power meter ([draft-20260128-composition-based-power-meter.md](draft-20260128-composition-based-power-meter.md), #2721, #2469).
- Replacing EP-003 GPU idle detection.
- Context-resident GPU baseline (#2773) and post-load GPU floor (#2654), except as related open question 8.

## Requirements

### Functional Requirements

- Kepler distinguishes idle power (zero-process / no useful work on that meter) from dynamic power.
- Activation energy that cannot be isolated from measurement is treated as part of dynamic (`total − idle`).
- Idle extraction may differ by meter or domain. One method is not required for RAPL, GPU, and platform meters.
- Node-level idle and workload-level idle are specified separately. Exporting one does not imply the other until that decision is made.
- Each implemented method states a confidence story (numeric formulas may change in review).
- GPU’s current baseline (configured idle, else min observed on true idle, else 0) remains valid until this proposal or EP-003 explicitly supersedes it.

### Non-Functional Requirements

- **Performance**: Extraction must not turn the default 5s collection loop into an unbounded regression over all history without a bound (window size is an open question).
- **Reliability**: If idle cannot be estimated, fail closed in the same spirit as GPU today: treat idle as 0 so all measured power is dynamic, rather than inventing a baseline.
- **Security**: The `measure` method (C-state / idle-state counters) may need privileges beyond Kepler’s usual read-only `/proc` and `/sys`. That must be called out before enabling it.
- **Maintainability**: Method code, if added later, should sit behind a small interface (get idle / get dynamic) rather than a CPU-only special case in `node.go`.
- **Testability**: Each method must be testable with fakes (no RAPL, no GPU) once implementation starts.

## Proposed Solution

### High-Level Architecture

```text
Meter reading (RAPL, GPU, hwmon, later external)
        |
        v
+-------------------+     idle watts (method-specific)
| Idle extraction   |---- confidence (optional)
| (per meter/domain)|
+-------------------+
        |
        v
dynamic = total - idle     (activation included in dynamic)
        |
        +--> node export: total, idle, dynamic
        |
        +--> workload attribution (OPEN):
               today: share of dynamic/active only
               options: keep that; or also split idle
```

Today:

- CPU/hwmon path: idle = total × (1 − CPU usage ratio); workloads get active only.
- GPU path: idle = configured or min-observed-on-true-idle; processes get active (total − idle).

This proposal replaces “CPU usage ratio is idle” as the *definition* of idle with an explicit extraction step. That step is not required in the same release as external metrics (#2720).

### Key Design Choices

1. **Activation is not a third exported series in the first design.** It is hard to isolate from measurement, so `dynamic = total − idle`.
2. **No first-cut method in this draft.** Four candidate methods are documented; none is selected.
3. **Idle attribution is parallel to external metrics (#2720), not a blocker.** Ingestion and republish can land without waiting for this extraction work.
4. **Per-meter preference is allowed** and is an open question, not a hidden default of “always intercept”.

## Detailed Design

### Definitions

| Term             | Meaning in this EP                                                                                                                              |
|------------------|-------------------------------------------------------------------------------------------------------------------------------------------------|
| Idle             | Power with zero processes / no useful work on that meter.                                                                                       |
| Activation       | Extra draw when the device leaves idle because *some* work exists (example: GPU leaving a deep P-state when a context exists). Hard to isolate. |
| Dynamic (active) | `total − idle`. Includes activation. This is what Kepler today calls active on the node split and on GPU.                                       |

### Package Structure

No new packages in this draft. Implementation layout is TBD after a first-cut method is chosen. Extraction should be callable per meter or domain rather than remaining a CPU-only split in `node.go`.

### API/Interface Changes

None in this draft.

A later implementation should match the get-idle / get-dynamic shape that #2720 and the composition draft settle on. This proposal only requires that idle extraction be callable per meter/domain and that `dynamic = total − idle`.

### Idle extraction methods

The following are candidate methods from working-group discussion. They are not Kepler defaults.

#### constant

- Estimate: `k × TDP` (typically k = 10–30%; ~10% TDP is a common round number).
- Confidence: fixed and low, typically 0.20–0.30.
- Trade-off: simple; environment-dependent; easy to be wrong on laptops vs servers.

#### zero_usage

- Estimate: power when utilization U ≈ 0, often a low percentile (for example 5%). This is the previous Kepler “min at idle” idea and is close in spirit to GPU min-observed-on-true-idle.
- Confidence: sample saturation × stability, form `((1 - e^{-n / n_0}) · (1 - CV_idle))`, typically 0.60–0.90. Sample saturation `1 - e^{-n / n_0}` grows with the true-idle sample count `n` toward the saturation scale `n_0`; measurement stability `1 - CV_idle` uses `CV_idle`, the coefficient of variation of the idle power samples. Confidence falls as U leaves 0.
- Trade-off: needs periods of true idle; busy nodes never update; GPU already implements a process-list version of this. A first min-observed sample can undercount later rest power: on an A10 in #2654 the baseline was 9.8 W before load and the card rested near 16 W after a job.

#### intercept

- Estimate: fit power P against utilization U and take the intercept at U = 0. Linear, piecewise-linear (`pwl_intercept`), or polynomial (`poly_intercept`) forms are all usable. A form of this was used in a previous Kepler cycle. On servers where power drops sharply only when nothing runs at all, a fit over active load points (for example 10–50%) misses that drop, so the intercept estimates idle plus activation rather than idle alone. Call this quantity extrapolated idle to distinguish it from the idle defined above; whether to rename it or drop it from the idle-extraction list is left open.
- Confidence: goodness-of-fit such as R² measures how well the curve fits the observed active-load readings, not how close the intercept is to idle. Across the 524 SPECpower_ssj2008 single-server results with hardware from 2017 or later, linear fits over 10–50% load have a median R² of 0.9985, yet the intercept is a median 42% above measured idle, because the step from idle to 10% load (median 67% of idle) is much larger than each later 10-point step up to 50% load (about 26%). A confidence story for an idle estimate needs actual near-idle observations.
- Growth is not necessarily linear; it is hardware-dependent. Linear is the simplest model.
- Trade-off: can produce an estimate on a busy node, but without near-idle readings that estimate includes activation; a linear fit can be wrong; needs a documented window and features (CPU util alone may be insufficient).

#### measure

- Estimate: hardware idle-state time (e.g. CPU C-states) to scale or identify idle power. C-state counters, such as Linux cpuidle `time` and Intel `MSR_*_C*_RESIDENCY`, report time spent in each state rather than watts, and RAPL reports total domain energy (idle and dynamic together), not idle-only energy. Turning residency into idle watts therefore still needs a per-state power model or calibration.
- Confidence: typically 0.95–1.00, as recorded for this method in the working-group notes. That value is about the residency-time reading itself; it does not cover the error of the power model that converts residency time into watts.
- Trade-off: residency can be read directly if the counters exist and Kepler may read them, but the idle-watt estimate is only as good as the power model or calibration behind it; highest privilege; not yet tried in Kepler.

### Alignment with current code

- Node CPU: usage-ratio split is **not** any of the four methods as specified. It tracks how busy the node is, not the zero-process wattage.
- GPU: closest to **zero_usage** (true idle via empty compute-process list) plus a **constant**-like override (`SetIdlePower` / `--experimental.gpu.idle-power`). Min-observed skips the first sample after processes exit so a cooldown reading is not stored as the baseline. On the same A10, power stayed near 60 W for about 2 s after kernels stopped, whether the CUDA context was kept or destroyed (#2654). That matches treating activation and cooldown as dynamic, not as a new idle series.
- Workloads: CPU path does not receive idle. GPU path also attributes only active to processes; idle stays on the device series.

## Configuration

No new flags in this draft. Exact names are an open question.

If a later implementation needs knobs, they should follow existing style (`config.yaml` + kingpin), stay opt-in where behavior would change metric meaning, and not silently redefine `kepler_node_cpu_idle_watts` without a migration note.

### Main Configuration Changes

Not proposed yet. Illustrative only:

```yaml
# not shipping; names are open questions
monitor:
  idle:
    # method: constant | zero_usage | intercept | measure
    # perMeter: {}
```

### Security Considerations

- `measure` may require extra privileges or kernel interfaces Kepler does not use today. Default Kepler should keep working with read-only `/proc` and `/sys`.
- Do not log RAPL or BMC credentials. This proposal does not add BMC access (EP-001 / #2720).

## Deployment Examples

No deployment change in this draft. After a future implementation:

### Kubernetes Environment

Same DaemonSet / Helm chart as today. New keys would appear under the existing config ConfigMap, similar to `experimental.gpu.idlePower`.

### Standalone Deployment

Same binary. New flags only after names are agreed.

## Testing Strategy

### Test Coverage

- **Unit Tests**: each method on synthetic (U, P) series; conservation `idle + dynamic = total`; fail-closed idle = 0.
- **Integration Tests**: fake CPU / fake GPU meters (existing e2e fakes).
- **End-to-End Tests**: assert node idle series still exist; if workload idle is added, assert names and that process + idle + (unattributed) does not double-count.

### Test Infrastructure

Reuse fake CPU and fake GPU. Do not require a real PDU or C-state host for CI.

## Migration and Compatibility

### Backward Compatibility

- Today’s `kepler_node_cpu_idle_watts` is a usage-ratio remainder. Changing its meaning without a new name or a documented break will surprise dashboards.
- Workload series today have no CPU idle. Adding them is additive if names are new.

### Migration Path

See Implementation Plan. Keep exporting the current node idle series until extraction is behind a flag or a sibling metric whose meaning is the extracted baseline.

### Rollback Strategy

Feature flag or previous metric names. Default path should remain “idle = 0 for extraction failure” plus the existing usage-ratio series until it is deprecated on purpose.

## Metrics Output

No new series in this draft. Series that already exist and are in scope for later meaning changes:

```prometheus
# Current node CPU idle (usage-ratio remainder). Meaning may change or a sibling series may be added.
kepler_node_cpu_idle_watts{zone="package",path="..."} 12.3
kepler_node_cpu_idle_joules_total{zone="package",path="..."} 4567

# Current GPU idle (device baseline).
kepler_node_gpu_idle_watts{gpu="0",gpu_uuid="...",gpu_name="...",vendor="nvidia"} 17.5
```

Workload idle metric names are an open question. Do not add `kepler_container_cpu_idle_*` in this draft.

## Implementation Plan

### Phase 1: Idle contract

- Freeze idle vs activation vs dynamic (`dynamic = total − idle`) and the four candidate extraction methods (constant, zero_usage, intercept, measure) as the shared contract.
- First-cut method and workload idle split stay open. No runtime change in this phase.

### Phase 2: Core Functionality

- Agree a first-cut method or agree idle = 0 until calibrated.
- Implement get-idle / get-dynamic behind tests.
- Decide whether `kepler_node_cpu_idle_*` is reused or renamed.
- Keep exporting current node idle until the extracted number is the same quantity or a sibling series exists.

### Phase 3: Workload idle (optional)

- Split idle onto process/container/pod/VM only after export shape is agreed.

### Phase 4: Per-meter preference (optional)

- Allow extraction preference per meter or domain if still wanted.

## Risks and Mitigations

### Technical Risks

- **Risk**: Linear intercept is a poor model for some hardware.
  - **Mitigation**: Document linear vs piecewise vs polynomial, but a different curve does not fix the overestimate: on the 524 SPECpower_ssj2008 single-server results with hardware from 2017 or later, a second-degree fit over 10–50% load is still a median 42.5% above measured idle, because the activation step happens below 10% load. Treat an intercept from active-load readings as idle plus activation unless near-idle observations are available, and do not ship intercept as the only option.
- **Risk**: zero_usage never updates on always-busy nodes.
  - **Mitigation**: GPU already has a configured override; CPU would need the same.
- **Risk**: `measure` is unusable in default installs.
  - **Mitigation**: Keep it optional; fail closed.

### Operational Risks

- **Risk**: Redefining idle watts breaks existing PromQL.
  - **Mitigation**: New name or explicit deprecation.
- **Risk**: Overlap with #2773 (context-resident GPU draw) and #2654 (post-load GPU floor vs first min-observed).
  - **Mitigation**: Keep activation inside dynamic; treat those as open question 8 rather than a third series in this draft.
- **Risk**: The SPECpower_ssj2008 figures cited here are whole-server wall power rather than RAPL package/DRAM domains.
  - **Mitigation**: CPU idle share and intercept behavior need live RAPL measurements before choosing a default.

## Alternatives Considered

### Alternative 1: Restore legacy equal idle split on workloads with no new extraction

- **Description**: Keep usage-ratio node idle; divide idle across processes (pre-0.10 Kepler).
- **Reason for Rejection**: Does not address extraction quality. The rewrite dropped workload idle because the split was hard to validate (#2470). Methods need to be specified first.

### Alternative 2: Implement GPU min-observed idle for CPU in the same change as this EP

- **Description**: Copy `minObservedPower` from the NVIDIA collector to RAPL zones.
- **Reason for Rejection**: Attribution-model changes need an accepted EP. Four methods are cataloged and none is chosen. RAPL has no equivalent of NVML’s empty compute-process list on the package.

### Alternative 3: Idle = 0 everywhere until a method is proven

- **Description**: Treat all power as dynamic (GPU’s uncalibrated fallback).
- **Reason for Rejection**: Valid as a first-cut implementation after this EP, but it is not a substitute for documenting the methods. Listed as an open question, not selected.

## Success Metrics

- **Functional**: An implementation can report node idle that is not a CPU usage-ratio remainder, while `idle + dynamic = total` for each zone or device.
- **Compatibility**: Existing `kepler_node_cpu_idle_*` series either keep their current meaning or are migrated with a documented rename.
- **Adoption**: A first-cut extraction method, or an explicit idle = 0 until calibrated, is recorded before implementation. Optional workload idle series only if that export shape is agreed.

## Open Questions

1. What is the first-cut method, if any? (constant / zero_usage / intercept / measure / idle = 0) This draft does not select one. Review suggested the fallback order the GPU collector already uses: a configured value, then the lowest reading observed while the node is truly idle, otherwise 0. That order is recorded here, not adopted. The SPECpower_ssj2008 comparison behind the review is whole-server wall power on a Java throughput benchmark, with load as a share of maximum throughput rather than `/proc/stat` CPU usage, so CPU RAPL on real hosts still needs to be measured before a first-cut method is chosen.
2. Should extraction preference be per power meter or domain?
3. Equal split of idle onto workloads vs idle = 0 for workloads vs node-only idle export vs both unsplit and split series?
4. Shared-GPU idle and time-slicing: who pays the device baseline?
5. Exact config keys and Prometheus names (reuse `kepler_node_cpu_idle_watts` or add a new series)?
6. Intercept model family: linear vs piecewise vs polynomial; window; features beyond CPU util.
7. How this proposal’s get-idle / get-dynamic relates to the external-metrics interface (#2720) without blocking it.
8. GPU floor above first min-observed idle: #2773 (context-resident / P0 while a CUDA context is held) and #2654 (A10 rest ~16 W after load vs 9.8 W min-observed before load). A 4080 Super does not show the A10’s step after load: it is back at about 28 W right after a job stops, though its min-observed baseline still sits about 1.5 W under its usual rest, so the post-load step is board-dependent. Third series, or part of dynamic/activation as defined here?

## References

- Issue: [sustainable-computing-io/kepler#2470](https://github.com/sustainable-computing-io/kepler/issues/2470)
- Working-group notes: [Kepler External Power Metrics (CodiMD)](https://notes.cncf.io/N6UQAonNSNioSOBjFZgh_g)
- Blog (migrated): [Idle Power Matters](https://sustainable-computing.io/blog/idle-power-matters-kepler-metrics/)
- IEEE: [document 10254956](https://ieeexplore.ieee.org/document/10254956/)
- CNCF rewrite post: [Kepler, re-architected](https://www.cncf.io/blog/2026/06/30/kepler-re-architected-improved-power-accuracy-and-a-community-call-to-action/)
- Sibling: [EP-003 GPU Power Monitoring](EP-003-GPU-Power-Monitoring.md)
- Neighbor EPs/issues: #2720 external metrics, #2721 / [draft-20260128-composition-based-power-meter.md](draft-20260128-composition-based-power-meter.md), #2773, #2654
