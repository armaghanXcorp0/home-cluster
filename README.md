# HomeCluster

A local-first desktop application for connecting and coordinating computers on a private LAN.

> Complex technology underneath. Simple decisions and controls on the screen.

## Project status

HomeCluster is in early Phase 1 development. This branch contains the desktop application scaffold, the first setup-flow UI, and a Go host-inventory CLI foundation.

Not implemented yet: background service installation, local IPC between the desktop and agent, LAN discovery, secure pairing, resource enforcement, shared-folder transfers, distributed workloads, storage replication, and controller failover. The UI intentionally does not display fabricated device metrics or claim that these capabilities are available.

## Repository layout

- apps/desktop — Tauri 2 + React + TypeScript desktop app.
- services/node-agent — Go node-agent foundation and host inventory probe.
- docs/PHASE-0-ARCHITECTURE.md — Architecture baseline and security boundaries.
- docs/PHASE-1-IMPLEMENTATION.md — Current implementation status and next milestones.
- docs/DEVELOPMENT-SETUP.md — Development prerequisites and commands.

## Development prerequisites

- Node.js 22.12+ (or 20.19+) and npm.
- Rust stable toolchain.
- Tauri platform prerequisites for the operating system.
- Go 1.27.4 for the node-agent module.

Read the development setup guide before building.

## Desktop app

From the repository root, run:

    npm install
    npm run dev:desktop

Build the native desktop application:

    npm run build:desktop

## Go node-agent foundation

From the repository root, run:

    cd services/node-agent
    go test ./...
    go run ./cmd/homecluster-agent inventory

The inventory command currently reports only real host facts collected by the Go runtime and operating system: hostname, OS, architecture, logical processor count, and collection time. It does not yet report RAM, GPU, disk, network, temperature, or cluster membership.

## Security and product boundaries

- LAN discovery will never automatically trust a computer.
- Cluster membership requires explicit secure pairing and approval.
- No unrestricted remote shell is part of the product design.
- Only explicitly selected folders may be shared.
- No disk is formatted or repartitioned automatically.
- CPU, RAM, and GPU capacity remains per-device; they are not transparently pooled.
- A feature is not complete until it builds and passes the relevant tests on physical Windows/Linux devices.

## Branching

The architecture baseline is on docs/phase-0-architecture. Phase 1 foundation work is on feat/phase-1-desktop-foundation. Keep main clean until a reviewed milestone is ready.
