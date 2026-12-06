# HomeCluster

A local-first desktop application for connecting and coordinating computers on a private LAN.

> Complex technology underneath. Simple decisions and controls on the screen.

## Project status
Phase 1 foundation. The repository contains a Tauri 2 + React desktop shell, Go host inventory CLI, loopback-only token-authenticated local API, mDNS candidate discovery, and one-time invitation/device-proof pairing primitives with short-lived invitations and signed membership-certificate issuance. Pairing is not yet wired into a complete desktop workflow.

Not implemented: native desktop-to-agent bridge, managed background service installation, persisted cluster authority, approval UI, complete mutual-TLS peer transport, resource enforcement, shared-folder transfers, distributed workloads, storage replication, and controller failover. No fake device metrics are displayed.

## Layout
- apps/desktop — Tauri 2 + React + TypeScript desktop app.
- services/node-agent — Go node agent.
- docs/PHASE-0-ARCHITECTURE.md — Architecture baseline.
- docs/PHASE-1-IMPLEMENTATION.md — Status and milestones.
- docs/LAN-PAIRING-QUICKSTART.md — Step-by-step LAN discovery, invitation, approval and reconnect.
- docs/DEVELOPMENT-SETUP.md — Development prerequisites.

## Development
Prerequisites: Node.js 22.12+, Rust stable, Go 1.27.4, and Tauri platform prerequisites.
From root:
`npm install`
`npm run dev:desktop`
`npm run build:desktop`

Agent:
`cd services/node-agent`
`go mod tidy
go test ./...`
`go run ./cmd/homecluster-agent inventory`
`go run ./cmd/homecluster-agent serve`
`go run ./cmd/homecluster-agent discover --seconds 5`

The local API binds only to 127.0.0.1:38291 and requires the generated per-user token. It is not the LAN peer transport.

## Boundaries
- Discovery never grants trust or cluster access.
- Membership requires explicit approval and secure pairing.
- No unrestricted remote shell.
- Only explicitly selected folders may be shared.
- No automatic disk formatting or repartitioning.
- CPU, RAM and GPU remain per-device; they are not transparently pooled.
- Mark a feature complete only after builds and physical Windows/Linux acceptance tests pass.

Keep main clean; current development branch: feat/phase-1-desktop-foundation.
