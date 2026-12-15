# Resource Telemetry — Current Coverage

## Scope

The Resources screen displays real measurements from the computer where the HomeCluster desktop app is open. It refreshes every five seconds. The local agent samples CPU use over a 200 ms window and reads memory and system-volume counters from the operating system.

A joined computer can separately choose to share its resource snapshot with the cluster owner. Sharing is **off by default** on every joining computer and can be enabled or disabled from that computer's Resources screen. No resource data is sent while this setting is off.

The controller shows each reporting computer separately, with its latest report time and stale status. Readings are not added together, pooled or shown as available cluster capacity.

## Platform coverage

| Measurement | Linux / Pop!_OS | Windows |
|---|---|---|
| CPU utilization | Supported via `/proc/stat` counter deltas | Supported via Windows `GetSystemTimes` counter deltas |
| Logical processor count | Supported | Supported |
| Physical memory total / available / used | Supported via `/proc/meminfo` | Supported via `GlobalMemoryStatusEx` |
| System volume total / free / available / used | Supported for root filesystem | Supported for the Windows system drive |
| Network received / sent byte counters | Supported for active non-loopback interfaces | Not available in this implementation |
| GPU model / vendor / PCI device identity | Supported via lspci with sysfs fallback | Supported via Windows WMI device inventory |
| NVIDIA driver / total VRAM | Included when nvidia-smi responds; some Linux sysfs drivers expose VRAM for other vendors | Included when nvidia-smi responds; otherwise VRAM is not claimed |
| GPU utilization / temperature / fan / power | Not implemented | Not implemented |
| Temperature / fan / power / battery | Not implemented | Not implemented |

Unavailable readings are shown as unavailable; they are not replaced with zero or estimates. If optional disk or network collection fails, the endpoint returns the other valid measurements with a warning.

## Sharing and reporting

- Preference endpoint on the joining computer: `GET/POST http://127.0.0.1:38291/v1/resources/sharing`.
- The preference is stored in the joining computer's protected membership file and defaults to `false`.
- When enabled, the member agent collects a snapshot after successful controller heartbeat checks and reports it roughly every 30 seconds.
- Reports travel over TLS using the member's client certificate. The controller checks the member certificate against the cluster authority and rejects unknown, expired or revoked membership.
- The controller validates percentage ranges, memory/disk arithmetic, message sizes and report timestamps before storing a report.
- Reports more than three minutes old or more than one minute in the future are rejected. The UI marks a stored report stale after 90 seconds without an update.
- Revoking a member removes its stored resource snapshot.
- The controller stores only the latest snapshot for each active member; no history/analytics pipeline is implemented.

Opted-in sharing includes CPU, memory, system-volume, detected GPU identity/optional metadata and supported network counters. It does not enable remote desktop, remote shell, reading folders, file transfer, process inspection or hardware control.

## Local API and security

- Local endpoint: `GET http://127.0.0.1:38291/v1/resources`.
- Local preference endpoint: `GET/POST http://127.0.0.1:38291/v1/resources/sharing`.
- Both are protected by the same high-entropy per-user bearer token as the other desktop-to-agent APIs.
- The local agent API is loopback only. It is not the LAN peer transport.
- The Tauri Rust host reads the local token and calls the API; React does not receive the token.
- Member reports use the separate private-LAN TLS endpoint and approved client certificates.

## What these values do not mean

- CPU and RAM are not merged across computers.
- No cluster-wide total is calculated.
- These telemetry readings do not themselves reserve capacity or schedule work. Separate contribution policies enforce CPU and process-memory limits for HomeCluster's isolated worker tasks; they do not pool or reserve the machine's remaining RAM.
- GPU model detection does not mean a driver/runtime is ready or that an adapter can execute a selected workload.
- Network values are cumulative byte counters, not live transfer speeds.
- A system-volume reading does not mean the volume is shared with another computer.

## Tests and remaining validation

The node-agent resource package validates CPU utilization bounds, physical memory arithmetic, disk capacity arithmetic, timestamp freshness and cancelled contexts. Loopback API tests check authentication and the sharing opt-in state. Pair-transport tests check an approved member's report, a missing certificate and revocation cleanup. Linux and Windows CI jobs run the relevant packages.

GPU inventory is best-effort hardware discovery and must be compared with lspci/Device Manager and vendor tools on the actual lab devices. Current Linux/Windows CI exercises the resource and peer-report code. Physical acceptance is still required: validate local readings against OS resource monitors on the supported Pop!_OS and Windows computers and confirm opt-in, opt-out, reconnect and revocation behavior with two real devices.
