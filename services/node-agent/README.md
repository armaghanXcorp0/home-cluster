# HomeCluster Node Agent

## Commands

Run from this directory:

    go mod tidy
    go test ./...
    go run ./cmd/homecluster-agent inventory
    go run ./cmd/homecluster-agent serve
    go run ./cmd/homecluster-agent discover --seconds 5

Inventory reports the real hostname, OS, architecture, logical CPU count and UTC collection time. The authenticated local API serves health, inventory, local resource telemetry, cluster state, discovery and owner-side pairing operations.

## Local API

- GET `/v1/health`
- GET `/v1/inventory`
- GET `/v1/resources`
- GET/POST `/v1/cluster`
- GET/POST `/v1/pairing/*`
- GET `/v1/discovery`
- POST `/v1/join`
- GET `/v1/join/status`
- GET `/v1/join/controller-health`

Every route requires `Authorization: Bearer <token>`. The per-user token is stored under the OS user configuration directory in `com.homecluster.desktop/agent.token`. The API rejects non-loopback peers, browser Origin headers, incorrect tokens and unsupported methods. Do not bind it to `0.0.0.0` or expose the token to browser JavaScript.

## Local resource telemetry

`GET /v1/resources` returns measurements for the machine running this agent only. It remains behind the authenticated loopback API and is not the LAN peer transport.

- Linux: CPU utilization sampled over 200 ms, physical memory, root filesystem capacity and cumulative byte counters for active non-loopback network interfaces.
- Windows: CPU utilization sampled over 200 ms, physical memory and the system drive. Network byte counters are explicitly marked unavailable.
- Unsupported operating systems return an explicit unsupported error.

Resource readings are not pooled across computers. They do not enforce CPU/RAM limits, reserve resources, detect compatible GPU workloads or start distributed jobs. Read [RESOURCE-TELEMETRY.md](../../docs/RESOURCE-TELEMETRY.md) for the exact coverage and limitations.

## Pairing

The pairing flow uses a persisted cluster authority key, expiring single-use invitations, TLS pinning, joining-device proof of possession, owner approval, cluster-signed membership certificates, heartbeat status and revocation. Discovery returns untrusted candidates only; it never grants membership.

No remote shell, arbitrary file access, resource enforcement, workload execution, shared storage or automatic trust of discovered devices is implemented.
