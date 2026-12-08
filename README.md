# HomeCluster

A local-first desktop application for connecting and coordinating computers on a private LAN.

> Complex technology underneath. Simple decisions and controls on the screen.

## Project status

The Phase 1 foundation includes a Tauri 2 + React desktop app, bundled Go node agent, authenticated loopback API, mDNS/DNS-SD discovery, persisted cluster authority, single-use signed LAN invitations, owner approval/rejection, signed membership certificates, revocation, and authenticated controller heartbeats.

The Linux DEB and Windows MSI installers package the matching native node agent. End users do not need to install Go or build the agent manually. On desktop launch, the app starts the bundled agent when it is not already running. The overview has an optional **Start HomeCluster when I sign in** setting for the current user; it is off by default.

The Resources screen displays real local CPU, memory and system-volume measurements. Linux also reports cumulative network byte counters; Windows currently marks network counters unavailable. A joined computer may explicitly opt in to share resource snapshots with the cluster owner. This setting is off by default on every joining computer. Opted-in reports are sent every 30 seconds over the member's TLS client-certificate connection and are shown separately per computer in the controller's Resources screen. They are not combined, pooled or treated as reserved compute capacity.

The telemetry changes are in the current feature branch and their latest CI run is being checked. Do not consider this branch build-verified until the current Linux and Windows tests and installer jobs complete successfully.

Physical two-computer acceptance testing, real-device confirmation of Windows NTFS ACL behavior, sign-in startup behavior, and reconnect/firewall edge cases remain before calling the LAN milestone production-ready.

Not implemented: shared storage/file transfer, CPU/GPU pooling, resource scheduling/enforcement, distributed workload execution, arbitrary remote shell, storage replication, and controller failover. No fake device metrics are displayed.

## Layout

- `apps/desktop` — Tauri 2 + React + TypeScript desktop app.
- `services/node-agent` — Go node agent.
- `docs/PHASE-0-ARCHITECTURE.md` — Architecture baseline.
- `docs/PHASE-1-IMPLEMENTATION.md` — Phase 1 status and physical acceptance checks.
- `docs/RESOURCE-TELEMETRY.md` — Local and opt-in member telemetry coverage and limitations.
- `docs/LAN-PAIRING-QUICKSTART.md` — LAN discovery, invitation, approval and reconnect.
- `docs/AGENT-SERVICE.md` — Bundled agent and optional service lifecycle.
- `docs/DEVELOPMENT-SETUP.md` — Developer prerequisites.

## Build installers

From the repository root:

    npm install
    npm run build:desktop:linux       # Linux .deb + bundled node agent
    npm run build:desktop:windows     # Windows .msi + bundled node agent

Go 1.27.4 is needed by the developer/CI machine to build the packaged agent. It is not required on the user's computer.

## Run the agent manually (development only)

    cd services/node-agent
    go test ./...
    go run ./cmd/homecluster-agent inventory
    go run ./cmd/homecluster-agent serve
    go run ./cmd/homecluster-agent discover --seconds 5

The local API binds only to `127.0.0.1:38291` and requires the generated per-user token. It is not the LAN peer transport.

## Boundaries

- Discovery never grants trust or cluster access.
- Membership requires explicit approval and secure pairing.
- The local resource endpoint is protected by the loopback bearer token; it is not exposed as a LAN telemetry API.
- A member sends resource readings only after its user explicitly opts in.
- Resource reports use approved membership certificates; they do not enable remote control or file access.
- No unrestricted remote shell.
- Only explicitly selected folders may be shared in a future storage milestone.
- No automatic disk formatting or repartitioning.
- CPU, RAM and GPU remain per-device; they are not transparently pooled.
- Mark a feature complete only after builds and relevant physical Windows/Linux acceptance tests pass.

Keep main clean; current development branch: `feat/phase-1-desktop-foundation`.
