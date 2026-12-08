# HomeCluster

A local-first desktop application for connecting and coordinating computers on a private LAN.

> Complex technology underneath. Simple decisions and controls on the screen.

## Project status

Phase 1 foundation: Tauri 2 + React desktop app, bundled Go node agent, authenticated loopback API, mDNS/DNS-SD discovery, persisted cluster authority, one-time signed LAN invitations, owner approval/rejection, signed membership certificates, revocation, and authenticated controller heartbeats.

The Linux DEB and Windows MSI build pipelines compile and package the matching native node agent. End users do not need to install Go or build the agent manually. On desktop launch, the app starts the bundled agent when it is not already running. Users may optionally enable **Start HomeCluster when I sign in** from the overview; this opens the desktop app for the current user at sign-in and remains off by default.

The app also includes an optional per-user sign-in startup setting (off by default). Physical two-computer acceptance testing, real-device confirmation of Windows NTFS ACL behavior, sign-in startup behavior, and reconnect/firewall edge cases remain to be verified before calling the milestone production-ready.

Not implemented: shared storage/file transfer, CPU/GPU pooling, workload scheduling/execution, arbitrary remote shell, storage replication, and controller failover. No fake device metrics are displayed.

## Layout
- apps/desktop — Tauri 2 + React + TypeScript desktop app.
- services/node-agent — Go node agent.
- docs/PHASE-0-ARCHITECTURE.md — Architecture baseline.
- docs/PHASE-1-IMPLEMENTATION.md — Status and acceptance tests.
- docs/LAN-PAIRING-QUICKSTART.md — LAN discovery, invitation, approval and reconnect.
- docs/AGENT-SERVICE.md — Bundled agent and optional service lifecycle.
- docs/DEVELOPMENT-SETUP.md — Developer prerequisites.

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

The local API binds only to 127.0.0.1:38291 and requires the generated per-user token. It is not the LAN peer transport.

## Boundaries

- Discovery never grants trust or cluster access.
- Membership requires explicit approval and secure pairing.
- No unrestricted remote shell.
- Only explicitly selected folders may be shared in a future storage milestone.
- No automatic disk formatting or repartitioning.
- CPU, RAM and GPU remain per-device; they are not transparently pooled.
- Mark a feature complete only after builds and physical Windows/Linux acceptance tests pass.

Keep main clean; current development branch: feat/phase-1-desktop-foundation.
