# HomeCluster

A local-first desktop application for connecting and coordinating computers on a private LAN.

> Complex technology underneath. Simple decisions and controls on the screen.

## Project status

The Phase 1 foundation includes a Tauri 2 + React desktop app, bundled Go node agent, authenticated loopback API, mDNS/DNS-SD discovery, persisted cluster authority, single-use signed LAN invitations, owner approval/rejection, signed membership certificates, revocation, and authenticated controller heartbeats.

The Linux DEB and Windows MSI installers package the matching native node agent. End users do not need to install Go or build the agent manually. On desktop launch, the app starts the bundled agent when it is not already running. The overview has an optional **Start HomeCluster when I sign in** setting for the current user; it is off by default.

The Resources screen displays real local CPU, memory, system-volume and detected GPU hardware details. Linux also reports cumulative network byte counters; Windows currently marks network counters unavailable. GPU inventory reports adapter model/vendor and PCI identity; NVIDIA driver telemetry also reports VRAM use, GPU utilization and temperature when a working `nvidia-smi` tool exposes those values. Missing readings remain unavailable rather than estimated. This telemetry is not proof that a GPU is compatible with a training backend or schedulable for workloads. A joined computer may explicitly opt in to share resource snapshots with the cluster owner. This setting is off by default on every joining computer. Opted-in reports are sent every 30 seconds over the member's TLS client-certificate connection and are shown separately per computer in the controller's Resources screen. They are not combined, pooled or treated as reserved compute capacity.

The main branch contains the Phase 1 foundation and audit fixes. The distributed-worker prototype branch adds an end-to-end CPU-only task path: a member must opt in, the controller records that policy over mTLS, opted-in workers pull allow-listed tasks, and a persistent controller queue tracks leases, retries, cancellation and independently verified results. The desktop Workloads screen currently offers a deterministic matrix-multiply benchmark (size 8–128), split into 8-row shards so multiple LAN workers can calculate different parts at the same time. The controller verifies and combines the output without arbitrary code execution. See [the workload prototype guide](docs/WORKLOAD-QUEUE-PROTOTYPE.md).

The distributed CPU prototype runs each built-in task in an isolated worker process. Linux uses a transient systemd scope with cgroup v2 CPUQuota and MemoryMax; Windows uses a Job Object with a CPU hard cap, process-memory ceiling, single-process limit and kill-on-close. A task starts only after the OS accepts its limits; an unavailable or rejected backend fails closed. Physical two-computer acceptance testing is still outstanding, including confirmation that the target Pop!_OS user session grants the required systemd controllers and that Windows Job Object limits behave as expected. Windows NTFS ACL behavior, sign-in startup behavior and reconnect/firewall edge cases also need real-device verification. A member can explicitly leave through an mTLS-authenticated controller revocation; an explicit pinned-controller rejection retires the matching protected local membership.

The distributed artifact-transfer milestone adds a private per-user content-addressed store and mTLS peer endpoints for dataset, model and checkpoint manifests plus 1 MiB resumable chunks. Each chunk and the final file are SHA-256 verified; per-node storage is capped at 2 GiB and visibility is either owner-only or cluster-wide. The protocol is implemented, but desktop file-picker/progress UI and the bundled agent's upload/download client are not yet wired. Not implemented: AMD telemetry where a compatible vendor tool is unavailable, GPU task execution, distributed model training/gradient synchronization, arbitrary remote shell, storage replication, and controller failover. CPU/RAM limits apply to HomeCluster's isolated task process only; they do not throttle other apps or reserve the machine's remaining RAM. NVIDIA utilization/temperature/VRAM telemetry is hardware monitoring only, not GPU execution. No fake device metrics are displayed.

## Layout

- `apps/desktop` — Tauri 2 + React + TypeScript desktop app.
- `services/node-agent` — Go node agent.
- `docs/PHASE-0-ARCHITECTURE.md` — Architecture baseline.
- `docs/PHASE-1-IMPLEMENTATION.md` — Phase 1 status and physical acceptance checks.
- `docs/RESOURCE-TELEMETRY.md` — Local and opt-in member telemetry coverage and limitations.
- `docs/LAN-PAIRING-QUICKSTART.md` — LAN discovery, invitation, approval and reconnect.
- `docs/AGENT-SERVICE.md` — Bundled agent and optional service lifecycle.
- `docs/DEVELOPMENT-SETUP.md` — Developer prerequisites.
- docs/ARCHITECTURE-AS-BUILT.md — Implemented architecture and boundaries.
- docs/DISTRIBUTED-COMPUTE-ROADMAP.md — Authenticated distributed workloads and LLM training roadmap.
- docs/WORKLOAD-QUEUE-PROTOTYPE.md — How to opt in and validate the first CPU worker workflow.
- docs/PHYSICAL-ACCEPTANCE-REPORT.md — Real-device test evidence template.
- tests/ — Automated tests for pure frontend helpers.

## Build installers

From the repository root:

    npm ci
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

The current distributed-worker implementation is on feat/distributed-worker-prototype pending CI and review. Do not treat successful software CI as a substitute for physical multi-device testing documented in docs/.
