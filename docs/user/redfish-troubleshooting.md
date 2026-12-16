# Redfish Troubleshooting

⚠️ **Warning**: Redfish power monitoring is experimental and may change in future versions.

Use this guide when `kepler_platform_watts` is missing or drops out on a node that reads power from its BMC over Redfish.

## How Kepler Reads Platform Power

At startup Kepler logs in to the BMC configured for the node in the Redfish config file and picks one of two strategies. It logs the choice as `Power reading strategy determined` with `strategy=PowerSubsystem` or `strategy=Power`.

- `PowerSubsystem` reads every power supply under `/redfish/v1/Chassis/<chassis>/PowerSubsystem/PowerSupplies`. Kepler reports the `OutputPowerWatts` reading of the `PowerSupplyMetrics` resource each power supply links to. Readings have `source_type="PowerSupply"`.
- `Power` reads the deprecated Power API at `/redfish/v1/Chassis/<chassis>/Power` and reports `PowerConsumedWatts` of each `PowerControl` entry. Readings have `source_type="PowerControl"`.

Kepler tries the chassis in turn, first with `PowerSubsystem` and then with `Power`. The first strategy that returns a reading is used for all chassis until Kepler restarts. A BMC whose power supplies have no `Metrics` link, or read 0 W, ends up on `Power`, so its series have `source_type="PowerControl"` and report each chassis's `PowerConsumedWatts` instead of each power supply's output.

Each reading is exported as one `kepler_platform_watts` series. The `chassis_id` label holds the Redfish chassis ID, and `source_id` and `source_name` hold the power supply or `PowerControl` ID and name. See the [Metrics Reference](metrics.md#kepler_platform_watts).

## What Happens to the Metrics When a Read Fails

Kepler reads the BMC when Prometheus scrapes it and reuses a reading for 500 ms. A failed read is never replaced with an older reading, so the series is missing for that scrape.

| Situation                                                                                     | Effect on `kepler_platform_watts`                                                                                                                         | Log message                                                                                                                                                 |
|-----------------------------------------------------------------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------|
| BMC unreachable at startup, or no chassis returns a reading from either API, after 3 attempts | No series until Kepler restarts. Other power sources keep working.                                                                                        | `Power reader initialization failed, will retry` (INFO) for each attempt, then `BMC unreachable after retries, Redfish power monitoring unavailable` (WARN) |
| One power supply in a chassis fails to read, for example HTTP 500 or a timeout                | No series for that chassis on that scrape. Kepler does not report the chassis from its remaining power supplies, because that would understate its power. | `Failed to read power data from chassis` (WARN), with `chassis_id` and an error naming the power supply                                                     |
| Every chassis fails                                                                           | No series on that scrape                                                                                                                                  | `Failed to get chassis power readings` (ERROR)                                                                                                              |
| A power supply reads 0 W or has no `Metrics` link, for example a standby supply               | No series for that power supply. The chassis is still reported if another supply reads above 0.                                                           | `Power output reading is zero for power supply` (DEBUG)                                                                                                     |
| Every power supply in a chassis reads 0 W or has no `Metrics` link                            | No series for that chassis on that scrape                                                                                                                 | `Failed to read power data from chassis` (WARN), with `no valid power readings found from power supplies`                                                   |
| BMC rejects the session with HTTP 401, for example after a timeout or a BMC reset             | Kepler logs in again and retries the read once. Series continue if the new login works.                                                                   | `BMC session is no longer valid, logging in again` (INFO)                                                                                                   |
| Login after a 401 fails                                                                       | No series. Kepler waits 30 s before the next login attempt.                                                                                               | `failed to log in to BMC again after session was rejected` in the ERROR above, then `next login attempt in <n>s` until the 30 s pass                        |

If a series disappears and comes back, individual reads are failing. To catch this, alert on `absent(kepler_platform_watts{node_name="<node>"})` or graph the series count per node.

## Find the Kepler Logs

On Kubernetes, read the logs of the Kepler pod on the affected node:

```bash
kubectl -n kepler get pods -o wide --field-selector spec.nodeName=<node>
kubectl -n kepler logs <kepler-pod> | grep -iE 'redfish|bmc|chassis|power (supply|reader)'
```

With Docker Compose, run `docker compose logs <service>`, for example `docker compose logs kepler-dev` in `compose/dev`. For a binary, read its standard error.

Each successful read logs `Successfully collected power readings` (INFO) with `strategy`, `chassis_count`, and `total_readings`. Look for it after a fix to confirm that Kepler reads the BMC again.

The DEBUG messages, including each power supply reading, appear only with `--log.level=debug` or `log.level: debug` in the config file. Set it while you investigate and change it back afterwards.

## Check the BMC

Run these from the node, or from a host with the same network access to the BMC. Use the endpoint and credentials from the Redfish config file. Kepler logs in with a Redfish session. The commands below use basic auth instead. If the BMC has basic auth turned off, create a session with a `POST` to `/redfish/v1/SessionService/Sessions` and send the returned `X-Auth-Token` header.

1. Check that the BMC answers and the credentials work:

   ```bash
   curl -sk -u "$BMC_USER:$BMC_PASSWORD" https://<bmc>/redfish/v1/Chassis | jq '.Members'
   ```

   A 401 means the username or password is wrong, or the account is locked. A timeout means Kepler cannot reach the BMC either. Check routing, firewalls, and `httpTimeout` in the Kepler config, which defaults to 5 s.

2. List the power supplies of the chassis named in the log:

   ```bash
   curl -sk -u "$BMC_USER:$BMC_PASSWORD" https://<bmc>/redfish/v1/Chassis/<chassis>/PowerSubsystem/PowerSupplies | jq '.Members'
   ```

3. Read the power supply from the error message and its metrics:

   ```bash
   curl -sk -u "$BMC_USER:$BMC_PASSWORD" https://<bmc>/redfish/v1/Chassis/<chassis>/PowerSubsystem/PowerSupplies/<supply>/Metrics | jq '.OutputPowerWatts'
   ```

   An error or timeout on this request is the read that failed in Kepler. A `Reading` of 0 means the BMC reports no output for that power supply.

4. If the BMC has no `PowerSubsystem`, check the deprecated Power API, which Kepler uses as a fallback:

   ```bash
   curl -sk -u "$BMC_USER:$BMC_PASSWORD" https://<bmc>/redfish/v1/Chassis/<chassis>/Power | jq '.PowerControl[].PowerConsumedWatts'
   ```

If the BMC returns errors for a power supply that is installed and powered, check the BMC's own event log, update its firmware, or reset the BMC. Once the BMC is fixed, Kepler reads it again on the next scrape. Restart Kepler if it logged `Redfish power monitoring unavailable` at startup, or if the BMC now supports a different API than the strategy Kepler picked.
