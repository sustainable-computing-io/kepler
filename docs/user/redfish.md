# Redfish BMC Power Monitoring

> ⚠️ **Experimental**: configuration keys, flags, and metric labels may change.

A [baseboard management controller (BMC)](https://github.com/openbmc/docs/blob/master/glossary.md) is a dedicated processor in a server that monitors and manages its hardware, independently of the operating system. Kepler can read whole-server power from a server's BMC through the [DMTF Redfish](https://www.dmtf.org/standards/redfish) API and report it as `kepler_platform_watts` (see: [Metrics](#metrics)). Unlike RAPL and hwmon readings, this includes fans and disks. Kepler doesn't attribute it to workloads.

Kepler can be used as a power exporter for Redfish with or without a Kubernetes cluster. For a Kubernetes installation, follow the [Helm setup](#setup-on-kubernetes-helm) below. For a standalone installation on a host, follow the [Kepler binary setup](#setup-without-kubernetes-binary) below.

Kepler reads the BMC on each Prometheus scrape, and each Kepler instance reads only its own node's BMC.

## Prerequisites

If you are new to Redfish, the [DMTF Redfish Developer Hub](https://redfish.dmtf.org/) has more information about the specification, its schemas, and some neat tutorials.

1. **A readonly BMC account for Kepler.** How you create it depends on the BMC vendor, usually through its web interface or through Redfish. Redfish defines [three standard roles](https://redfish.dmtf.org/schemas/DSP0266_1.11.0.html#privilege-model): `Administrator`, `Operator`, and `ReadOnly`. Kepler only reads data, so give it `ReadOnly`. In Redfish, accounts live under `/redfish/v1/AccountService/Accounts`.
2. **Network access from each node to its BMC.** BMCs often sit on a separate management network. From a node, `curl -sk https://<bmc>/redfish/v1/` should return JSON. If it times out, ask your network team to allow HTTPS from the nodes to the BMCs.
3. **Redfish power readings on the BMC.** With the account from step 1, check that either request returns a reading above zero:

   ```bash
   # PowerSubsystem: each power supply's Metrics resource
   curl -sk -u "$BMC_USER:$BMC_PASSWORD" https://<bmc>/redfish/v1/Chassis/<chassis>/PowerSubsystem/PowerSupplies/<supply>/Metrics | jq '.OutputPowerWatts.Reading'
   # Deprecated Power API
   curl -sk -u "$BMC_USER:$BMC_PASSWORD" https://<bmc>/redfish/v1/Chassis/<chassis>/Power | jq '.PowerControl[].PowerConsumedWatts'
   ```

   `https://<bmc>/redfish/v1/Chassis` lists the chassis IDs, and `.../PowerSubsystem/PowerSupplies` lists the power supplies. If neither request returns a reading above zero, update the BMC firmware or check its Redfish settings.

## Setup on Kubernetes (Helm)

### Step 1: Write the BMC configuration file

The BMC configuration file tells Kepler which BMC belongs to each node and how to log in to it. It has two sections:

- `nodes` maps each node name to a BMC ID. The node name is the Kubernetes node name, unless you set `nodeName`. The BMC ID is any name you choose.
- `bmcs` holds the connection details for each BMC ID: its Redfish address and login.

Kepler reads the file only at startup. See [`hack/redfish-production.yaml`](../../hack/redfish-production.yaml) for a full example.

```yaml
# redfish.yaml
nodes:
  worker-01: worker-01-bmc
  blade-01: chassis-01-cmc
  blade-02: chassis-01-cmc

bmcs:
  worker-01-bmc:
    endpoint: https://worker-01-bmc.mgmt.example.com
    username: kepler
    password: <password>
  chassis-01-cmc:
    endpoint: https://chassis-01-cmc.mgmt.example.com
    username: kepler
    password: <password>
```

| Field      | Required | Description                                                                                                |
|------------|----------|------------------------------------------------------------------------------------------------------------|
| `endpoint` | Yes      | Base URL of the BMC, without `/redfish/v1`. Include the port if it isn't 443 for `https` or 80 for `http`. |
| `username` | Yes      | BMC user name. Leave empty only for an emulator that needs no login.                                       |
| `password` | Yes      | BMC password. Leave empty only for an emulator that needs no login.                                        |
| `insecure` | No       | If `true`, Kepler doesn't verify the BMC's TLS certificate. Default `false`.                               |

### Step 2: Store the file in a Secret

The file holds credentials, so deploy it as a Secret in Kepler's namespace, named `redfish-config` in this example. Every Kepler pod can read every BMC's credentials in that Secret.

Each Secret key becomes a file when the Secret is mounted, so use the filename as the key, here `redfish.yaml`.

### Step 3: Configure the Helm values

Mount the Secret and enable Redfish in your Helm `values.yaml`. `configFile` is the mount path plus the Secret key. Don't mount the Secret under `/etc/kepler`, which holds the chart's ConfigMap. After you change the Secret, restart the Kepler pods.

```yaml
# values.yaml
daemonset:
  extraVolumes:
    - name: redfish-config
      secret:
        secretName: redfish-config
  extraVolumeMounts:
    - name: redfish-config
      mountPath: /etc/kepler-redfish
      readOnly: true

config:
  experimental:
    platform:
      redfish:
        enabled: true
        configFile: /etc/kepler-redfish/redfish.yaml
```

| Field         | Default    | Description                                                                                                                                               |
|---------------|------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------|
| `enabled`     | `false`    | Turns on Redfish power monitoring.                                                                                                                        |
| `configFile`  | none       | Path to the BMC configuration file. Required.                                                                                                             |
| `nodeName`    | Discovered | Name to look up under `nodes` in the BMC configuration file. Leave it empty and Kepler uses the Kubernetes node name, or the hostname outside Kubernetes. |
| `httpTimeout` | `5s`       | Timeout for each request to the BMC.                                                                                                                      |

## Setup without Kubernetes (binary)

Kepler can also run as a binary on a host, without a Kubernetes cluster.

1. Write the BMC configuration file as in [Step 1](#step-1-write-the-bmc-configuration-file), using the hostname as the node name. Keep it on the host with `0600` permissions.
2. Start Kepler with Redfish enabled:

   ```bash
   kepler --experimental.platform.redfish.enabled \
          --experimental.platform.redfish.config-file=/etc/kepler/redfish.yaml
   ```

To use a different node name, set `--experimental.platform.redfish.node-name`.

## Metrics

```text
kepler_platform_watts{source="redfish", node_name="worker-01", bmc_id="worker-01-bmc", chassis_id="1", source_id="PSU1", source_name="PS1", source_type="PowerSupply"} 212
```

`source_type` is `PowerSupply` for each power supply's output watts, or `PowerControl` for chassis power from the deprecated `Power` API. `PowerSupply` readings exclude power supply conversion losses, so they read lower than the power drawn at the wall. See the [Metrics Reference](metrics.md#kepler_platform_watts) for all labels.

- Sum power supplies for server power: `sum by (node_name) (kepler_platform_watts)`.
- Nodes that share a BMC all report its chassis. Take one reading per power supply before summing, to count each chassis once: `sum by (bmc_id, chassis_id) (max by (bmc_id, chassis_id, source_id) (kepler_platform_watts))`.
- Power supplies that read 0 W produce no series.

## Troubleshooting

Most Redfish failures leave `kepler_platform_watts` missing while Kepler exports its other metrics. Check the logs:

```bash
kubectl -n kepler logs <kepler-pod> | grep -iE 'redfish|bmc|chassis'
```

| Log message                                                                     | Fix                                                                     |
|---------------------------------------------------------------------------------|-------------------------------------------------------------------------|
| `unreadable Redfish config file`                                                | Kepler exits. Check the Secret mount and `configFile` path.             |
| `Redfish service unavailable` with `failed to parse BMC config file`            | Fix the YAML in the BMC configuration file.                             |
| `Redfish service unavailable` with `node <name> not found in BMC configuration` | Add the node name from `Using resolved node name` under `nodes`.        |
| `BMC unreachable after retries, Redfish power monitoring unavailable`           | Check the endpoint, network, credentials, and TLS, then restart Kepler. |
| `Failed to read power data from chassis`                                        | Kepler couldn't read power from a chassis. Check the logged error.      |
| `failed to log in to BMC again after session was rejected`                      | Check the credentials and whether the BMC account is locked.            |

`x509: certificate signed by unknown authority` means Kepler doesn't trust the BMC certificate. Install a trusted certificate on the BMC, or set `insecure: true`.

To check the BMC directly, run the checks in [Prerequisites](#prerequisites).

Add `--log.level=debug` to log each power supply reading.

To contribute to Redfish support, see the [Redfish developer guide](../developer/redfish.md).
