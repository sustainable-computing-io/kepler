# ⚙️ Kepler Configuration Guide

Kepler supports configuration through both command-line flags and a configuration file. This guide outlines all available configuration options for configuring Kepler.

## 🛠️ Configuration Methods

Kepler supports two primary methods for configuration:

1. **Command-line flags**: For quick adjustments and one-time settings
2. **Configuration file**: For persistent and comprehensive configuration

> ⚡ **Tip:** Command-line flags take precedence over configuration file settings when both are specified.

## 🖥️ Command-line Flags

You can configure Kepler by passing flags when starting the service. The following flags are available:

| Flag                                          | Description                                                             | Default                         | Values                                                             |
|-----------------------------------------------|-------------------------------------------------------------------------|---------------------------------|--------------------------------------------------------------------|
| `--config.file`                               | Path to YAML configuration file                                         |                                 | Any valid file path                                                |
| `--log.level`                                 | Logging level                                                           | `info`                          | `debug`, `info`, `warn`, `error`                                   |
| `--log.format`                                | Output format for logs                                                  | `text`                          | `text`, `json`                                                     |
| `--host.sysfs`                                | Path to sysfs filesystem                                                | `/sys`                          | Any valid directory path                                           |
| `--host.procfs`                               | Path to procfs filesystem                                               | `/proc`                         | Any valid directory path                                           |
| `--monitor.interval`                          | Monitor refresh interval                                                | `5s`                            | Any valid duration                                                 |
| `--monitor.max-terminated`                    | Maximum number of terminated workloads to keep in memory until exported | `500`                           | Negative number indicates `unlimited` and `0` disables the feature |
| `--web.config-file`                           | Path to TLS server config file                                          | `""`                            | Any valid file path                                                |
| `--web.listen-address`                        | Web server listen addresses (can be specified multiple times)           | `:28282`                        | Any valid host:port or :port format                                |
| `--debug.pprof`                               | Enable pprof debugging endpoints                                        | `false`                         | `true`, `false`                                                    |
| `--exporter.stdout`                           | Enable stdout exporter                                                  | `false`                         | `true`, `false`                                                    |
| `--exporter.stdout.interval`                  | Stdout power table refresh interval                                     | `2s`                            | Any duration greater than zero                                     |
| `--exporter.prometheus`                       | Enable Prometheus exporter                                              | `true`                          | `true`, `false`                                                    |
| `--metrics`                                   | Metrics levels to export (can be specified multiple times)              | `node,process,container,vm,pod` | `node`, `process`, `container`, `vm`, `pod`                        |
| `--kube.enable`                               | Monitor kubernetes                                                      | `false`                         | `true`, `false`                                                    |
| `--kube.config`                               | Path to a kubeconfig file; out-of-cluster, use the `apiserver` informer | `""`                            | Any valid file path                                                |
| `--kube.node-name`                            | Name of kubernetes node on which kepler is running                      | `""`                            | Any valid node name                                                |
| `--kube.pod-name`                             | Name of the pod kepler is running in                                    | `""`                            | Any valid pod name                                                 |
| `--kube.pod-namespace`                        | Namespace of the pod kepler is running in                               | `""`                            | Any valid namespace                                                |
| `--kube.container-name`                       | Name of kepler's container in its pod                                   | `kepler`                        | Any valid container name                                           |
| `--kube.pod-informer-mode`                    | Pod informer mode; `kubelet` works only in-cluster                      | `kubelet`                       | `kubelet`, `apiserver`                                             |
| `--kube.pod-informer-poll-interval`           | How often the kubelet pod informer polls the kubelet                    | `15s`                           | Any non-negative duration; `0s` uses the default                   |
| `--experimental.platform.redfish.enabled`     | Enable experimental Redfish BMC power monitoring                        | `false`                         | `true`, `false`                                                    |
| `--experimental.platform.redfish.node-name`   | Node name for experimental Redfish platform power monitoring            | `""`                            | Any valid node name                                                |
| `--experimental.platform.redfish.config-file` | Path to experimental Redfish BMC configuration file                     | `""`                            | Any valid file path                                                |
| `--experimental.hwmon.force-enabled`          | Force hwmon as power meter, skipping RAPL auto-detection                | `false`                         | `true`, `false`                                                    |
| `--experimental.hwmon.zones`                  | hwmon zones to be enabled (can be specified multiple times)             | All available zones             | Any valid hwmon zone name                                          |
| `--experimental.gpu.enabled`                  | Enable experimental GPU power monitoring                                | `false`                         | `true`, `false`                                                    |
| `--experimental.gpu.idle-power`               | GPU idle power in Watts (0 = auto-detect)                               | `0`                             | Any non-negative float                                             |
| `--experimental.gpu.dcgm-endpoint`            | dcgm-exporter metrics endpoint for MIG power attribution                | `""` (auto-discover)            | URL (e.g., `http://10.0.0.1:9400/metrics`)                         |
| `--experimental.gpu.metrics-cache-ttl`        | dcgm-exporter metrics cache TTL for MIG power attribution               | `2s`                            | Non-negative Go duration; `0s` disables caching                    |

### 💡 Examples

```bash
# Run with debug logging
kepler --log.level=debug

# Use a different procfs path and JSON logging
kepler --host.procfs=/custom/proc --log.format=json

# Load configuration from file
kepler --config.file=/path/to/config.yaml

# Use custom listen addresses
kepler --web.listen-address=:8080 --web.listen-address=localhost:9090

# Enable stdout exporter and disable Prometheus exporter
kepler --exporter.stdout=true --exporter.prometheus=false

# Print the power table every 10 seconds
kepler --exporter.stdout=true --exporter.stdout.interval=10s

# Enable Kubernetes monitoring from outside the cluster, with a kubeconfig and node name
kepler --kube.enable=true --kube.config=/path/to/kubeconfig --kube.node-name=my-node --kube.pod-informer-mode=apiserver

# Enable experimental Redfish BMC power monitoring
kepler --experimental.platform.redfish.enabled \
       --experimental.platform.redfish.config-file=/path/to/redfish-config.yaml \
       --experimental.platform.redfish.node-name=worker-node-1

# Force hwmon as power meter (skipping RAPL auto-detection)
kepler --experimental.hwmon.force-enabled=true

# Force hwmon with specific zones
kepler --experimental.hwmon.force-enabled=true \
       --experimental.hwmon.zones=power1 \
       --experimental.hwmon.zones=power2

# Enable experimental GPU power monitoring
kepler --experimental.gpu.enabled=true

# Enable GPU monitoring with configured idle power (e.g. when GPUs are always under load)
kepler --experimental.gpu.enabled=true --experimental.gpu.idle-power=17.5

# Export only node and container level metrics
kepler --metrics=node --metrics=container

# Export only process level metrics
kepler --metrics=process

# Set maximum terminated workloads to 1000
kepler --monitor.max-terminated=1000

# Disable terminated workload tracking
kepler --monitor.max-terminated=0

# Unlimited terminated workload tracking
kepler --monitor.max-terminated=-1
```

## 🗂️ Configuration File

Kepler can load configuration from a YAML file. The configuration file offers more extensive options than command-line flags.

Keys that Kepler does not recognize are ignored rather than rejected, so a config written for a different release still starts. Each ignored key is listed in a warning at startup:

```text
level=WARN msg="ignoring unknown config fields; check for typos or options from another release" fields="[dcgmEndpoint]"
```

### 🧾 Sample Configuration File

```yaml
log:
  level: debug  # debug, info, warn, error (default: info)
  format: text  # text or json (default: text)

monitor:
  interval: 5s        # Monitor refresh interval (default: 5s)
  staleness: 500ms    # Duration after which data is considered stale (default: 500ms)
  maxTerminated: 500  # Maximum number of terminated workloads to keep in memory (default: 500)
  minTerminatedEnergyThreshold: 10  # Minimum energy threshold for terminated workloads (default: 10)

host:
  sysfs: /sys   # Path to sysfs filesystem (default: /sys)
  procfs: /proc # Path to procfs filesystem (default: /proc)

cpu:
  preferredMeters: ["rapl", "hwmon"]  # Ordered priority of CPU power-meter backends.
                             # Built-in backends: rapl, hwmon, fake.
                             # The first backend that initializes and reports zones is used.

rapl:
  zones: []     # RAPL zones to be enabled, empty enables all default zones

exporter:
  stdout:       # stdout exporter related config
    enabled: false # disabled by default
    interval: 2s   # Power table refresh interval; must be greater than zero
  prometheus:   # prometheus exporter related config
    enabled: true
    debugCollectors:
      - go
      - process
    metricsLevel:
      - node
      - process
      - container
      - vm
      - pod

debug:          # debug related config
  pprof:        # pprof related config
    enabled: false

web:
  configFile: "" # Path to TLS server config file
  listenAddresses: # Web server listen addresses
    - ":28282"

kube:           # kubernetes related config
  enabled: false    # Enable kubernetes monitoring (default: false)
  config: ""        # Path to kubeconfig file (optional if running in-cluster)
  nodeName: ""      # Name of the kubernetes node (required when enabled)
  podName: ""       # Name of the pod Kepler runs in (with podNamespace, attributes Kepler's own processes)
  podNamespace: ""  # Namespace of the pod Kepler runs in
  containerName: kepler  # Name of Kepler's container in its pod
  podInformer:      # Pod informer configuration
    mode: kubelet          # "kubelet" (default, in-cluster only) or "apiserver"
    pollInterval: 15s      # Poll interval for kubelet mode (default: 15s)

container:      # settings for containers outside Kubernetes pods
  runtime:
    enabled: false                          # Look up container_name through a Docker-compatible API (default: false)
    endpoint: unix:///var/run/docker.sock   # Unix socket of the Docker or Podman API

experimental:   # experimental features (no stability guarantees)
  platform:     # platform power monitoring
    redfish:    # redfish BMC power monitoring
      enabled: false                  # Enable Redfish BMC monitoring (default: false)
      nodeName: ""                    # Node identifier (auto-resolved if empty)
      configFile: ""                  # Path to BMC configuration file (required when enabled)
      httpTimeout: 5s                 # HTTP timeout for BMC requests (default: 5s)
  hwmon:        # hwmon power monitoring
    forceEnabled: false               # DEPRECATED: set cpu.preferredMeters: ["hwmon"] instead. Emits a deprecation warning when true.
    zones: []                         # hwmon zones to be enabled, empty enables all available zones
    chipRules: []                     # User-defined chip pairing rules (override/add to hardcoded defaults)
  gpu:          # GPU power monitoring
    enabled: false                    # Enable GPU power monitoring (default: false)
    idlePower: 0                      # GPU idle power in Watts, 0 = auto-detect (default: 0)
    dcgmEndpoint: ""                  # dcgm-exporter metrics URL for MIG (auto-discovered if empty)
    metricsCacheTTL: 2s               # dcgm-exporter metrics cache TTL for MIG, 0s disables cache (default: 2s)

# WARN: DO NOT ENABLE THIS IN PRODUCTION - for development/testing only
dev:
  fake-cpu-meter:
    enabled: false
    zones: []  # Zones to be enabled, empty enables all default zones
  fake-gpu-meter:
    enabled: false
    deviceCount: 1            # Number of fake GPUs to simulate (default: 1)
    sharingMode: time-slicing # GPU sharing mode: "exclusive" or "time-slicing" (default: "time-slicing")
```

## 🧩 Configuration Options in Detail

### 📝 Logging Configuration

```yaml
log:
  level: info   # Logging level
  format: text  # Output format
```

- **level**: Controls the verbosity of logging
  - `debug`: Very verbose, includes detailed operational information
  - `info`: Standard operational information
  - `warn`: Only warnings and errors
  - `error`: Only errors

- **format**: Controls the output format of logs
  - `text`: Human-readable format
  - `json`: JSON format, suitable for log processing systems

### 📊 Monitor Configuration

```yaml
monitor:
  interval: 5s
  staleness: 500ms
  maxTerminated: 500
  minTerminatedEnergyThreshold: 10
```

Configure these in the Helm chart through its [values](../../manifests/helm/kepler/README.md#values).

- **interval**: The monitor's refresh interval. All processes with a lifetime less than this interval will be ignored. Setting to 0s disables monitor refreshes. The Helm chart sets it to `30s`.

- **staleness**: Duration after which data computed by the monitor is considered stale and recomputed when requested again (default: 500ms). Especially useful when multiple Prometheus instances are scraping Kepler, ensuring they receive the same data within the staleness window. Should be shorter than the monitor interval.

- **maxTerminated**: Maximum number of terminated workloads (processes, containers, VMs, pods) to keep in memory until the data is exported. This prevents unbounded memory growth in high-churn environments. Set 0 to disable. When the limit is reached, workloads with the lowest cumulative energy are removed first. Cumulative energy is the energy in the primary energy zone plus the GPU energy attributed to the workload (VMs have no GPU energy, so only the primary zone counts for them).

- **minTerminatedEnergyThreshold**: Minimum energy consumption threshold (in joules) for terminated workloads to be tracked. A terminated workload is tracked when its primary zone energy plus its GPU energy reaches this threshold, so a GPU job that uses little CPU is still kept. This helps filter out short-lived processes that consume minimal energy. Default is 10 joules.

#### Choosing the monitor and Prometheus scrape intervals

Two intervals affect how much Kepler sees and how much CPU it uses:

1. **Monitor interval** (`monitor.interval`): how often Kepler reads energy sensors and `/proc`, and attributes power to workloads.
2. **Prometheus scrape interval** (`serviceMonitor.interval` in the Helm chart): how often Prometheus reads metrics from Kepler.

##### 1. Monitor Interval

A shorter monitor interval catches shorter jobs but costs more CPU, because each refresh reads `/proc` for every process. Kepler misses jobs that start and exit between two refreshes, and the CPU energy a job uses after the last one, so pick an interval well below your job length.

- **Long-running services:** use `30s` or more. It has the lowest overhead.
- **Short batch jobs, such as scientific or HPC workloads:** use `15s` to `20s`, or as low as `1s`. `ms` values may work but haven't been verified. To read low-energy jobs, it is recommended to lower `minTerminatedEnergyThreshold` as well.

##### 2. Prometheus Scrape Interval

A couple of things to keep in mind about the Prometheus scrape interval:

- **Frequent Prometheus scrapes cost CPU.** A Prometheus scrape refreshes the data when it is older than `staleness`, so a Prometheus scrape every `5s` costs about as much as a `5s` monitor interval.
- **Infrequent Prometheus scrapes can drop jobs.** Kepler holds terminated workloads until something reads its metrics, up to `maxTerminated`. If more finish before that, Kepler drops the ones that used the least energy, so raise `maxTerminated` or shorten the Prometheus scrape interval. Every read clears them at the next refresh, so with a second Prometheus or the stdout exporter enabled, your Prometheus can miss them.

### 🗄️ Host Configuration

```yaml
host:
  sysfs: /sys    # Path to sysfs
  procfs: /proc  # Path to procfs
```

These settings specify where Kepler should look for system information. In containerized environments, you might need to adjust these paths.

### 🧮 CPU Power Meter Selection

```yaml
cpu:
  preferredMeters: ["rapl", "hwmon"]
```

`cpu.preferredMeters` is an ordered preference list. Kepler walks the list, builds each backend, runs `Init()`, and selects the first one that reports zones. If every backend fails, Kepler exits with the aggregated error.

Built-in backends:

- `rapl`: Intel RAPL via sysfs (default first choice)
- `hwmon`: hwmon power sensors (default second choice)
- `fake`: synthetic readings for development and testing

Examples:

```yaml
# Default order — try RAPL first, then hwmon
cpu:
  preferredMeters: ["rapl", "hwmon"]
```

```yaml
# Force hwmon, skip RAPL
cpu:
  preferredMeters: ["hwmon"]
```

```yaml
# Development mode
cpu:
  preferredMeters: ["fake"]
```

Two legacy keys still work but emit a deprecation warning:

- `dev.fake-cpu-meter.enabled: true` → translates to `cpu.preferredMeters: ["fake"]`
- `experimental.hwmon.forceEnabled: true` → translates to `cpu.preferredMeters: ["hwmon"]`

The legacy keys override `cpu.preferredMeters` when set, since operators who rely on them today expect that behavior. They will stop working in a future release. Per-backend tuning keys (`rapl.zones`, `experimental.hwmon.zones`, `experimental.hwmon.chipRules`, `dev.fake-cpu-meter.zones`) are unchanged.

### 🔋 RAPL Zones Configuration

```yaml
rapl:
  zones: []  # RAPL zones to be enabled
```

Running Average Power Limiting (RAPL) is Intel's power capping mechanism. By default, Kepler enables all available zones. You can restrict to specific zones by listing them.

Example with specific zones:

```yaml
rapl:
  zones: ["package", "core", "uncore"]
```

### 📦 Exporter Configuration

```yaml
exporter:
  stdout:       # stdout exporter related config
    enabled: false # disabled by default
    interval: 2s   # Power table refresh interval; must be greater than zero
  prometheus:   # prometheus exporter related config
    enabled: true
    debugCollectors:
      - go
      - process
    metricsLevel:
      - node
      - process
      - container
      - vm
      - pod
```

- **stdout**: Configuration for the stdout exporter
  - `enabled`: Enable or disable the stdout exporter (default: false)
  - `interval`: Power table refresh interval (default: `2s`); must be greater than zero. Increase this interval to print the power table less often. Snapshot reuse is controlled by `monitor.staleness`.

- **prometheus**: Configuration for the Prometheus exporter
  - `enabled`: Enable or disable the Prometheus exporter (default: true)
  - `debugCollectors`: List of debug collectors to enable (default: `["go"]`; available: "go", "process")
  - `metricsLevel`: List of metric levels to expose. Controls the granularity of metrics exported:
    - `node`: Node-level metrics (system-wide power consumption)
    - `process`: Process-level metrics (per-process power consumption)
    - `container`: Container-level metrics (per-container power consumption)
    - `vm`: Virtual machine-level metrics (per-VM power consumption)
    - `pod`: Pod-level metrics (per-pod power consumption in Kubernetes)

### 🐞 Debug Configuration

```yaml
debug:
  pprof:
    enabled: false
```

- **pprof**: Configuration for pprof debugging
  - `enabled`: When enabled, this exposes [pprof](https://golang.org/pkg/net/http/pprof/) debug endpoints that can be used for profiling Kepler (default: false)

### 🌐 Web Configuration

```yaml
web:
  configFile: ""  # Path to TLS server config file
  listenAddresses: # Web server listen addresses
    - ":28282"
```

- **configFile**: Path to a TLS server configuration file for securing Kepler's web endpoints
- **listenAddresses**: List of addresses where the web server should listen (default: [":28282"])
  - Supports both host:port format (e.g., "localhost:8080", "0.0.0.0:9090") and port-only format (e.g., ":8080")
  - Multiple addresses can be specified for listening on different interfaces or ports
  - IPv6 addresses are supported using bracket notation (e.g., "[::1]:8080")

Example TLS server configuration file content:

```yaml
# TLS server configuration
tls_server_config:
  cert_file: /path/to/cert.pem  # Path to the certificate file
  key_file: /path/to/key.pem    # Path to the key file
```

### 🩺 Health Probe Endpoints

Kepler always exposes two health endpoints on the web server, intended for
Kubernetes [liveness and readiness probes](https://kubernetes.io/docs/concepts/configuration/liveness-readiness-startup-probes/).
They require no configuration.

> **Note**: The probe endpoints were added in **v0.12.0**. Older images return
> `404` for `/probe/*`, so a liveness probe pointed at them keeps failing and
> the pod restart-loops. Keep your manifests and your image on the same release.

| Endpoint        | Probe     | Healthy response           | Unhealthy response                              |
|-----------------|-----------|----------------------------|-------------------------------------------------|
| `/probe/livez`  | Liveness  | `200` `{"status":"alive"}` | `503` `{"status":"unavailable","failures":{…}}` |
| `/probe/readyz` | Readiness | `200` `{"status":"ok"}`    | `503` `{"status":"unavailable","failures":{…}}` |

Both accept `GET` and `HEAD` and return `405` for any other method. The
`failures` object maps the name of each unhealthy service to the reason it
reported.

- **Liveness** succeeds as long as Kepler can answer the request, which proves
  the process is running and not dead-locked.
- **Readiness** fails with `503` until every service has been initialized and
  started, then succeeds.

Use these endpoints instead of `/metrics` for probes: each `/metrics` scrape
triggers a power computation, whereas the probes do no work beyond answering.
The shipped Kubernetes manifests and Helm chart are already configured this way:

```yaml
livenessProbe:
  httpGet:
    path: /probe/livez
    port: http
  initialDelaySeconds: 10
  periodSeconds: 60
readinessProbe:
  httpGet:
    path: /probe/readyz
    port: http
  initialDelaySeconds: 5
  periodSeconds: 10
```

When TLS is enabled via `web.configFile`, the probes must use HTTPS. Add
`scheme: HTTPS` under `httpGet` in both probes:

```yaml
livenessProbe:
  httpGet:
    path: /probe/livez
    port: http
    scheme: HTTPS
  initialDelaySeconds: 10
  periodSeconds: 60
readinessProbe:
  httpGet:
    path: /probe/readyz
    port: http
    scheme: HTTPS
  initialDelaySeconds: 5
  periodSeconds: 10
```

### 🐳 Kubernetes Configuration

```yaml
kube:
  enabled: false    # Enable kubernetes monitoring
  config: ""        # Path to kubeconfig file
  nodeName: ""      # Name of the kubernetes node
  podName: ""       # Name of the pod Kepler runs in
  podNamespace: ""  # Namespace of the pod Kepler runs in
  containerName: kepler  # Name of Kepler's container in its pod
  podInformer:
    mode: kubelet          # "kubelet" or "apiserver"
    pollInterval: 15s      # Poll interval for kubelet mode
```

- **enabled**: Enable or disable Kubernetes monitoring (default: false)
  - When enabled, Kepler will monitor Kubernetes resources and expose pod level information

- **config**: Path to a kubeconfig file (optional)
  - Required when running Kepler outside of a Kubernetes cluster, together with `podInformer.mode: apiserver`
  - When running inside a cluster, Kepler can use the in-cluster configuration
  - Must be a valid and readable kubeconfig file

- **nodeName**: Name of the Kubernetes node on which Kepler is running (required when enabled)
  - This helps Kepler identify which node it's monitoring
  - Must match the actual node name in the Kubernetes cluster
  - Required when `enabled` is set to `true`

- **podName**, **podNamespace**, **containerName**: Where Kepler itself runs (optional)
  - Set `podName` and `podNamespace` together, from the downward API; `containerName` defaults to `kepler`
  - Needed when Kepler runs unprivileged: its private cgroup namespace hides its own cgroup path, so Kepler finds its container through the pod informer instead and reports its own energy use under it
  - Only used when Kepler's own cgroup is the namespace root (a private cgroup namespace); in the host cgroup namespace (privileged, or cgroup v1) the setting has no effect and Kepler is attributed from its cgroup path as usual
  - Without them Kepler's own processes are counted as regular processes and its container and pod are missing from the `kepler_container_*` and `kepler_pod_*` series

- **podInformer**: Configuration for how Kepler discovers pod metadata
  - **mode**: Pod informer mode (default: `kubelet`; flag: `--kube.pod-informer-mode`)
    - `kubelet`: Polls the local kubelet `/pods` endpoint. Reduces API server load. The kubelet host and port are auto-discovered from the Node object at startup. It authenticates to the kubelet with the service account token of the pod Kepler runs in, so it works only in-cluster, in a pod that mounts its service account token. Without the token, Kepler fails at startup with an error that gives the fix for both cases.
    - `apiserver`: Watches the kube-apiserver for pod events via a shared informer cache. Use it when Kepler runs outside the cluster, with `config` pointing at a kubeconfig.
  - **pollInterval**: How often to poll kubelet for pod data (default: `15s`, kubelet mode only; flag: `--kube.pod-informer-poll-interval`). Must not be negative, in either mode; `0s` uses the default.

### 📛 Container Runtime Configuration

```yaml
container:
  runtime:
    enabled: false                          # Look up container names through the runtime API
    endpoint: unix:///var/run/docker.sock   # Unix socket of the Docker or Podman API
```

By default, `container_name` for a Docker or Podman container is the hostname found in the process environment, or the short container ID when there is none. With this option Kepler asks the runtime instead, so `container_name` matches `docker ps`, including for programs that overwrite their environment with a process title, such as nginx and redis.

- **enabled**: Look up container names through the runtime API (default: `false`)
  - Applies to Docker and Podman containers outside Kubernetes pods. Pod containers keep the name from the pod spec, and containerd and CRI-O containers are not looked up.
  - Each name is looked up once and kept until the container is removed, so a `docker rename` does not show up while the container is running.
  - If the socket does not answer when Kepler starts, Kepler logs one warning and continues without the lookup. Restart Kepler once the runtime is up.
  - If a lookup fails or takes longer than one second, that container keeps the name it would have without this option.
  - Turning this on changes `container_name` for running containers, which starts new Prometheus series.

- **endpoint**: Unix socket of a Docker-compatible API (default: `unix:///var/run/docker.sock`)
  - Only `unix://` endpoints are supported, and only one.
  - When Kepler runs in a container, mount the socket into it, for example `-v /var/run/docker.sock:/var/run/docker.sock`.
  - For Podman, enable the API socket with `systemctl enable --now podman.socket` and use `unix:///run/podman/podman.sock`. Rootless Podman has one socket per user, at `/run/user/<uid>/podman/podman.sock` (`systemctl --user enable --now podman.socket`).

> ⚠️ **Security**: Access to the Docker socket is equivalent to root on the host, even when the socket is mounted read-only, because the mount flag does not limit what the API accepts. Kepler itself only sends read requests.

### 🧪 Experimental Configuration

```yaml
experimental:
  platform:
    redfish:
      enabled: false
      nodeName: ""
      configFile: ""
      httpTimeout: 5s
  hwmon:
    forceEnabled: false
    zones: []
    chipRules: []
  gpu:
    enabled: false
    idlePower: 0
    dcgmEndpoint: ""
```

⚠️ **WARNING**: This section contains experimental features with no stability guarantees.

#### Redfish BMC Power Monitoring

- **enabled**: Enable experimental Redfish BMC power monitoring (default: false)
  - When enabled, Kepler will collect platform-level power metrics from BMC via Redfish API
  - Requires a valid BMC configuration file

- **nodeName**: Node identifier for power monitoring (auto-resolved if empty)
  - Priority: CLI flag → Kubernetes node name → hostname fallback
  - Must match the node identifier in your BMC configuration

- **configFile**: Path to BMC configuration file (required when enabled)
  - YAML file containing BMC endpoints, credentials, and node mappings
  - See [hack/redfish.yaml](../../hack/redfish.yaml) for example configuration

- **Readings**: Kepler reads each power supply's output watts from the `PowerSupplyMetrics` resource it links to under `PowerSubsystem`, and reports them in `kepler_platform_watts` with `source_type="PowerSupply"`
  - A power supply without a `Metrics` link, or with a reading of 0 W, is skipped
  - If no chassis reports power supply watts at startup, Kepler reads each chassis's `PowerConsumedWatts` from the deprecated `Power` API instead, with `source_type="PowerControl"`, until it restarts

- **httpTimeout**: HTTP timeout for BMC requests (default: 5s)
  - Maximum time to wait for BMC HTTP responses
  - Adjust based on your BMC's response time characteristics

See [Redfish BMC Power Monitoring](redfish.md) for the BMC configuration file format, deployment, and metrics.

#### hwmon Power Monitoring

- **forceEnabled**: Deprecated option to force hwmon instead of RAPL (default: false)
  - Use `cpu.preferredMeters: ["hwmon"]` instead
  - The default meter order tries hwmon if RAPL is unavailable
  - Forcing hwmon requires available hwmon power sensors

- **zones**: List of hwmon zones to enable (default: all available power zones)
  - By default, Kepler enables all available hwmon power zones
  - You can restrict to specific zones by listing them

- **chipRules**: User-defined chip pairing rules for voltage/current sensors (default: empty)
  - Allows overriding hardcoded chip rules or adding support for new chips
  - Useful when Kepler doesn't recognize your power monitoring chip or when default pairings are incorrect
  - Config rules take precedence over hardcoded defaults

`zones` and `chipRules` apply whenever hwmon is the selected meter, through `cpu.preferredMeters` or the fallback when RAPL is unavailable. They don't need `forceEnabled`.

**Chip Rule Fields:**

| Field          | Description                                                               |
|----------------|---------------------------------------------------------------------------|
| `name`         | Chip driver name from hwmon "name" file (e.g., "ina3221", "ltc2945")      |
| `pairings`     | Map of voltage index to current index (e.g., `{1: 1}` means in1↔curr1)    |
| `skipVoltages` | List of voltage indices to skip (shunt voltages, aux inputs)              |
| `skipCurrents` | List of current indices to skip (per-phase currents, diagnostic channels) |
| `useSameIndex` | If true, automatically pair in{N} with curr{N} (ignores pairings)         |

**Example with specific zones:**

```yaml
cpu:
  preferredMeters: ["hwmon"]
experimental:
  hwmon:
    zones: ["power1", "power2"]
```

**Example with chip rules (override and add new chips):**

```yaml
cpu:
  preferredMeters: ["hwmon"]
experimental:
  hwmon:
    zones: []
    chipRules:
      # Override existing chip rule (replaces hardcoded default)
      - name: "ina3221"
        useSameIndex: true
        skipVoltages: [4, 5, 6, 7]  # Skip shunt voltages and sum

      # Add support for a new chip not in hardcoded list
      - name: "my_custom_sensor"
        pairings:
          1: 1  # in1 pairs with curr1
          2: 2  # in2 pairs with curr2
        skipVoltages: [0]  # Skip shunt voltage at in0
```

#### GPU Power Monitoring

- **enabled**: Enable experimental GPU power monitoring (default: false)
  - When enabled, Kepler will collect power metrics from NVIDIA GPUs using NVML
  - Requires NVIDIA drivers and NVML library to be available
  - Supports per-process power attribution based on GPU compute utilization
  - Per-process, container and pod GPU power need Kepler in the host PID namespace (`hostPID: true`, the default in the manifests and Helm chart, `--pid=host` with `docker run`, or `pid: host` in Compose). Without it, NVML returns no GPU processes to Kepler, which then reports only node-level GPU metrics
- **idlePower**: GPU idle power in Watts (default: 0 = auto-detect)
  - When set to 0, Kepler auto-detects idle power by tracking the minimum power observed when no compute processes are running
  - Set to a non-zero value to override auto-detection (useful when GPUs are always under load and true idle cannot be observed)
- **dcgmEndpoint**: dcgm-exporter Prometheus metrics URL for activity-weighted MIG power attribution (default: auto-discover)
  - DCGM supplies activity measurements for weighted allocation across MIG instances. Kepler uses equal-share fallback when the DCGM backend is unavailable.
  - If empty, Kepler auto-discovers the local dcgm-exporter pod via K8s API; set an explicit URL when discovery is unavailable.
  - **Note**: When deploying with MIG, the Kepler container must have `NVIDIA_VISIBLE_DEVICES=all` and `NVIDIA_MIG_MONITOR_DEVICES=all` environment variables set for NVML to see all MIG devices. These are included in the default manifests and Helm chart.
- **metricsCacheTTL**: dcgm-exporter metrics cache TTL for MIG power attribution (default: 2s)
  - Prevents HTTP request storms when querying multiple MIG instances
  - Set to `0s` to disable caching and fetch metrics on every query
  - **Note**: YAML `experimental.gpu.*` settings are only applied when `experimental.gpu.enabled: true` is set in the same file. When enabling GPU monitoring with `--experimental.gpu.enabled`, use `--experimental.gpu.metrics-cache-ttl` instead of this key.

**Example:**

```yaml
experimental:
  gpu:
    enabled: true
    idlePower: 17.5  # Override idle power to 17.5W (0 = auto-detect)
    metricsCacheTTL: 1s
```

#### MIG Power Attribution

On a GPU in MIG mode, Kepler splits the GPU's active power across MIG instances using the `DCGM_FI_PROF_GR_ENGINE_ACTIVE` value that [dcgm-exporter](https://github.com/NVIDIA/dcgm-exporter) reports for each instance, then across the processes in each instance using NVML utilization. This depends on a second component, so check the following when you set it up:

- **dcgm-exporter must export `DCGM_FI_PROF_GR_ENGINE_ACTIVE`.** It is in dcgm-exporter's default metric lists. If you use a custom counters file, keep it in. Kepler reads no other dcgm-exporter metric.
- **Some GPUs don't report it.** dcgm-exporter has no `DCGM_FI_PROF_GR_ENGINE_ACTIVE` for MIG instances on H100 and H200 GPUs ([NVIDIA/DCGM#226](https://github.com/NVIDIA/DCGM/issues/226)). Kepler then finds no active MIG instance, logs `no active MIG instances found, skipping power attribution`, and doesn't attribute that GPU's active power to processes. Node-level GPU metrics such as `kepler_node_gpu_active_joules_total` are still reported.
- **Finding dcgm-exporter.** When `dcgmEndpoint` is empty, Kepler looks up a dcgm-exporter pod on its own node through the Kubernetes API, in any namespace, with the label `app=nvidia-dcgm-exporter` (GPU Operator) or `app.kubernetes.io/name=dcgm-exporter` (standalone chart). This needs `list` on pods across the cluster and the `NODE_NAME` environment variable, which the Helm chart and the manifests already set up. If no pod is found or it doesn't answer, Kepler tries `http://localhost:9400/metrics`, then `http://nvidia-dcgm-exporter.nvidia-gpu-operator.svc:9400/metrics`. Set `dcgmEndpoint` if dcgm-exporter runs anywhere else.
- **NetworkPolicy.** With `networkPolicy.enabled: true`, the chart's default `egress: []` blocks all outgoing traffic, so Kepler can reach neither dcgm-exporter nor the Kubernetes API server. Allow both. For dcgm-exporter on its default port:

  ```yaml
  networkPolicy:
    enabled: true
    egress:
      - to:
          - namespaceSelector: {}
            podSelector:
              matchLabels:
                app: nvidia-dcgm-exporter
        ports:
          - protocol: TCP
            port: 9400
  ```

- **MIG changes need a restart.** Kepler reads each GPU's MIG mode and its MIG instances once, at startup. After you enable or disable MIG, or change the MIG layout, restart the Kepler pod on that node. This includes the case where Kepler starts before the GPU Operator's MIG manager has finished configuring the GPUs.

When a piece is missing, Kepler keeps running and falls back as follows:

| Situation                                      | What Kepler reports                                                                                                                                                                                                                                                             |
|------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| dcgm-exporter not reachable when Kepler starts | The GPU's active power is split equally across all processes on the GPU, whatever MIG instance they run in. Kepler doesn't retry, so restart the pod once dcgm-exporter is up.                                                                                                  |
| dcgm-exporter stops responding later           | Collection intervals where the request fails get no per-process GPU power. After 3 failed requests in a row, Kepler switches to the equal split above and tries dcgm-exporter again every 30 seconds. Once it responds, Kepler goes back to splitting by MIG instance activity. |
| NVML fails to initialize                       | Kepler logs `GPU vendor init failed` and reports no GPU metrics on that node. CPU metrics are not affected.                                                                                                                                                                     |

### 🧑‍🔬 Development Configuration

```yaml
cpu:
  preferredMeters: ["fake"]
dev:
  fake-cpu-meter:
    zones: []
  fake-gpu-meter:
    enabled: false
    deviceCount: 1
    sharingMode: time-slicing
```

⚠️ **WARNING**: This section is for development and testing only. Do not enable in production.

- **fake-cpu-meter**: Synthesizes CPU power readings instead of reading real hardware
  - Select via `cpu.preferredMeters: ["fake"]` (preferred)
  - `dev.fake-cpu-meter.enabled: true` is **deprecated**: it overrides `cpu.preferredMeters` and emits a deprecation warning
  - `zones`: Specific zones to enable, empty enables all
- **fake-gpu-meter**: When enabled, uses a fake GPU backend instead of real NVIDIA hardware
  - `enabled`: Set to `true` to enable fake GPU meter. This takes precedence over `experimental.gpu.enabled`, so the experimental GPU flag does not also need to be enabled
  - `deviceCount`: Number of simulated GPUs. Must be greater than 0 (default: 1)
  - `sharingMode`: Set to `"exclusive"` or `"time-slicing"` (default: `"time-slicing"`). When fake GPU processes are present (stress-ng workers whose cwd matches `KEPLER_FAKE_GPU_WORKLOAD_DIR`), this changes attribution: exclusive splits active power equally across those PIDs, and time-slicing splits it by the fake utilization samples (80/20 for the first two PIDs).

## 📖 Further Reading

For more details see the [config file](../../hack/config.yaml)

Happy configuring! 🎉
