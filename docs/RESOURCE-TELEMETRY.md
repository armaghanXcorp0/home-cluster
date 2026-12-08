# Resource Telemetry — Current Coverage

## Scope

The Resources screen displays live measurements from the computer where the HomeCluster desktop app is open. It refreshes every five seconds. The local agent samples CPU use over a 200 ms window and reads memory and disk counters from the operating system.

This is **per-computer visibility only**. The current membership protocol does not yet distribute resource snapshots from other members, so the UI must not present these values as a combined cluster total.

## Platform coverage

| Measurement | Linux / Pop!_OS | Windows |
|---|---|---|
| CPU utilization | Supported via `/proc/stat` counter deltas | Supported via Windows `GetSystemTimes` counter deltas |
| Logical processor count | Supported | Supported |
| Physical memory total / available / used | Supported via `/proc/meminfo` | Supported via `GlobalMemoryStatusEx` |
| System volume total / free / available / used | Supported for root filesystem | Supported for the Windows system drive |
| Network received / sent byte counters | Supported for active non-loopback interfaces | Not available in this implementation |
| GPU model / utilization | Not implemented | Not implemented |
| Temperature / fan / power / battery | Not implemented | Not implemented |

Unavailable readings are shown as unavailable; they are not replaced with zero or estimates. If optional disk or network collection fails, the endpoint returns the other valid measurements with a warning.

## API and security

- Local endpoint: `GET http://127.0.0.1:38291/v1/resources`.
- Authentication: the same high-entropy per-user bearer token used by the other desktop-to-agent APIs.
- Network exposure: loopback only. The endpoint is not registered on the LAN TLS enrollment listener.
- The Tauri Rust host reads the token and calls the API; React does not receive the token.
- The response includes an UTC collection timestamp and platform warnings.

## What these values do not mean

- CPU and RAM are not merged across computers.
- No cluster-wide total is calculated.
- No resource limit or reservation is enforced.
- No GPU capability or workload compatibility is inferred.
- Network values are cumulative byte counters, not live transfer speeds.
- A system-volume reading does not mean the volume is shared with another computer.

## Tests

The node-agent resource package validates CPU utilization bounds, physical memory arithmetic, disk capacity arithmetic, timestamps and cancelled contexts. The loopback API test confirms that the endpoint requires the local token and returns host measurements. Linux and Windows CI jobs run the same package tests.

The test suite is an automated code check. Physical validation against the OS resource monitors remains required on supported Pop!_OS and Windows hardware.
