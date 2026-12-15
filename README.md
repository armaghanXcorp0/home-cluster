# HomeCluster

A local-first desktop application for connecting and coordinating computers on a private LAN.

> Complex technology underneath. Simple decisions and controls on the screen.

## Project status

The Phase 1 foundation includes a Tauri 2 + React desktop app, bundled Go node agent, authenticated loopback API, mDNS/DNS-SD discovery, persisted cluster authority, single-use signed LAN invitations, owner approval/rejection, signed membership certificates, revocation, and authenticated controller heartbeats.

The Linux DEB and Windows MSI installers package the matching native node agent. End users do not need to install Go or build the agent manually. On desktop launch, the app starts the bundled agent when it is not already running. The overview has an optional **Start HomeCluster when I sign in** setting for the current user; it is off by default.

The Resources screen displays real local CPU, memory, system-volume and detected GPU hardware details. Linux also reports cumulative network byte counters; Windows currently marks network counters unavailable. GPU inventory reports adapter model/vendor and PCI identity; NVIDIA driver telemetry also reports VRAM use, GPU utilization and temperature when a working `nvidia-smi` tool exposes those values. The Workloads screen now performs a fixed local GPU forward/backward smoke test when CUDA/ROCm or DirectML is detected; an adapter is not marked locally usable unless the operation succeeds. Missing readings remain unavailable rather than estimated. This is local qualification only, not proof that a GPU is schedulable as a distributed worker. A joined computer may explicitly opt in to share resource snapshots with the cluster owner. This setting is off by default on every joining computer. Opted-in reports are sent every 30 seconds over the member's TLS client-certificate connection and are shown separately per computer in the controller's Resources screen. They are not combined, pooled or treated as reserved compute capacity.

The main branch contains the Phase 1 foundation, authenticated CPU worker queue, content-addressed artifact transfer and the experimental tiny byte-level CPU training path. An opted-in member receives allow-listed tasks over mTLS; the persistent controller queue tracks leases, retries, cancellation and independently verified results. The desktop Workloads screen offers a deterministic matrix-multiply benchmark (size 8–128), split into 8-row shards, plus manual and bounded automatic training runs using the same worker channel. It also includes a bounded, single-machine PyTorch Transformer benchmark with CPU/CUDA/ROCm/DirectML selection; this uses synthetic tokens and is not yet a distributed Transformer workload. See [the workload and training quickstart](docs/WORKLOAD-QUEUE-PROTOTYPE.md) and [the Transformer/GPU qualification guide](docs/TRANSFORMER-GPU-QUALIFICATION.md).

The distributed CPU prototype runs each built-in task in an isolated worker process. Linux uses a transient systemd scope with cgroup v2 CPUQuota and MemoryMax; Windows uses a Job Object with a CPU hard cap, process-memory ceiling, single-process limit and kill-on-close. A task starts only after the OS accepts its limits; an unavailable or rejected backend fails closed. Physical two-computer acceptance testing is still outstanding, including confirmation that the target Pop!_OS user session grants the required systemd controllers and that Windows Job Object limits behave as expected. Windows NTFS ACL behavior, sign-in startup behavior and reconnect/firewall edge cases also need real-device verification. A member can explicitly leave through an mTLS-authenticated controller revocation; an explicit pinned-controller rejection retires the matching protected local membership.

The Artifacts screen can import a dataset, model-weight file or checkpoint through the native desktop file picker, hash it in bounded 1 MiB chunks, and stage it in the current user's private artifact store. A user can publish an artifact to the paired controller or download a visible artifact from the controller. Peer transfer uses the existing pinned mTLS member identity; chunk and whole-file SHA-256 checks are repeated before an artifact is marked complete. Each file is limited to 1 GiB, with a 2 GiB per-node store quota and explicit owner-only or cluster-visible permissions. Identical completed cluster-visible content is deduplicated without changing its original owner. The experimental CPU training path now includes a tiny byte-level model, per-node parallel gradient computation, secure task relay over the existing mTLS worker channel, controller-side gradient verification/aggregation, a global SGD update, persistent run state and a verified checkpoint artifact after each committed step. The Workloads screen supports both a manual single global step and a bounded automatic run of 1–10,000 global steps. Automatic runs queue one distributed batch at a time, verify every rank, commit and checkpoint each global update, and expose pause-after-current-step, resume and retry for a failed uncommitted step. Run target and pause state persist across controller restarts; a missing run record can be reconstructed from a verified checkpoint when the original authority key and artifact store remain available. An incomplete automatic run restored from a checkpoint is deliberately paused until the user resumes it. Each global step traverses every adjacent-byte sample once in deterministic run-seed/step-specific shuffled order; retries reproduce the same order, and rank shards preserve context/target pairs. The trainer accepts blank-line-separated UTF-8 documents, canonicalizes their boundaries and excludes cross-document byte pairs. It still has no semantic document metadata, train/validation split or subword tokenizer. This is a small bigram protocol prototype, not a useful production LLM or Transformer. GPU task execution (including the Radeon RX 5500 XT), model/tensor parallelism, mixed-accelerator scheduling and physical Windows/Pop!_OS multi-device qualification remain outstanding. See [the training engine design](docs/DISTRIBUTED-TRAINING-ENGINE-DESIGN.md) and [the compute roadmap](docs/DISTRIBUTED-COMPUTE-ROADMAP.md). Also not implemented: arbitrary remote shell, storage replication and controller failover. CPU/RAM limits apply to HomeCluster's isolated task process only; they do not throttle other apps or reserve the machine's remaining RAM. NVIDIA utilization/temperature/VRAM telemetry is hardware monitoring only, not GPU execution. No fake device metrics are displayed.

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
- docs/DISTRIBUTED-COMPUTE-ROADMAP.md — Authenticated distributed workloads and LLM training roadmap.\n- docs/DISTRIBUTED-TRAINING-ENGINE-DESIGN.md — Secure PyTorch-based training architecture, transport decision and acceptance milestones.
- docs/WORKLOAD-QUEUE-PROTOTYPE.md — How to opt in and validate the first CPU worker workflow.
- docs/PHYSICAL-ACCEPTANCE-REPORT.md — Real-device test evidence template.
- docs/IMPLEMENTATION-STATUS-AND-ACCEPTANCE.md — Consolidated shipped status and remaining engineering/physical gates.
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

The content-addressed artifact transfer, CPU worker foundation and experimental distributed tiny-model CPU trainer are merged on `main`. The trainer includes bounded automatic multi-step orchestration, pause/resume, retry, per-step checkpointing and encrypted controller backup/restore. The latest pre-merge Linux/Windows/frontend/installer CI matrix passed. Post-merge CI is run against the merge commit; physical multi-device acceptance on the target Pop!_OS and Windows computers remains a separate required gate. Do not treat software CI as a substitute for the physical test evidence documented in `docs/PHYSICAL-ACCEPTANCE-REPORT.md`.


Controller recovery now has a password-encrypted desktop backup/restore for the signing identity, approved membership, compute policies, workload queue and training runs. Large content-addressed dataset/model/checkpoint files are not embedded in that controller backup and must be re-synced separately after restore.
