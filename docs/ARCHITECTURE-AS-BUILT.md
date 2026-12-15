# HomeCluster — Architecture as Built

Snapshot: 15 December 2026. This document describes the implementation on `main`; the roadmap and training design describe work that is not yet shipped.

## Current implementation

| Area | Implemented design | Boundary |
|---|---|---|
| Desktop | Tauri 2, Rust commands, React 19, TypeScript and Vite; Linux DEB and Windows MSI | A desktop client is shipped for Linux and Windows; there is no iOS/Android worker client |
| Local agent | Go node-agent bundled with both installers | Started by the desktop app; not a Windows Service Control Manager service |
| Desktop-to-agent | Authenticated HTTP on `127.0.0.1:38291` with a per-user bearer token | Loopback only; browser Origin requests are rejected |
| Discovery and pairing | mDNS/DNS-SD, signed one-use invitations, owner approval, Ed25519 node identities and membership certificates | Discovery never grants trust; owner approval is required |
| Peer transport | TLS on private interfaces, TCP 38292, pinned controller identity and mTLS member authentication | Not a public relay or internet-facing service |
| Presence | mTLS heartbeat and persisted membership status | ONLINE/OFFLINE and last-seen; not a high-availability membership service |
| Resource telemetry | Linux/Windows CPU, RAM, disk and GPU adapter inventory; optional NVIDIA telemetry when `nvidia-smi` is usable | Reported resources remain per-node; telemetry is not reserved capacity or a shared memory pool |
| Contribution policy | Explicit per-node opt-in, CPU worker count and memory budget | Enforcement applies to isolated HomeCluster worker processes only |
| CPU workload engine | Persistent bounded FIFO queue, allow-listed matrix task, mTLS claim/complete, leases, retries, cancellation and controller result verification | Not a general remote job runner; no shell, PowerShell or arbitrary Python execution |
| Process isolation | Linux transient systemd/cgroup v2 CPUQuota and MemoryMax; Windows Job Objects with CPU and process-memory limits | Fails closed when the OS refuses the required limits; physical qualification is still required |
| Artifacts | Private content-addressed store, 1 MiB chunks, per-chunk/full-file SHA-256, quotas and visibility rules; Artifacts UI, file picker, local staging, publish and sync | No generic folder replication, distributed filesystem or controller-side model registry |
| Distributed training | Experimental Go TinyByteLM CPU reference over the authenticated worker queue; controller verifies gradients and commits global SGD updates | 256-byte vocabulary / neural bigram prototype, not a practical Transformer or production LLM |
| Local GPU qualification | Fixed forward/backward smoke test for enumerated CUDA/ROCm and DirectML adapters; fixed synthetic two-layer PyTorch Transformer benchmark | Single-machine diagnostic only; no distributed GPU task execution or model/tensor parallelism |
| Controller recovery | Password-encrypted `.hcbak` backup/restore for controller identity, membership, policies, queue and training-run state | Large dataset/model/checkpoint artifact bytes are not embedded; re-sync and verify them separately |
| Persistence | Protected per-user JSON files and persisted signing identity | SQLite and controller high availability are not implemented |

## Training and compute boundaries

The distributed CPU reference sends a bounded, immutable per-rank task through the existing mTLS worker queue. Each opted-in node computes its local gradient using its configured CPU worker count. The controller independently recomputes and checks worker gradients, performs sample-weighted aggregation, applies one global SGD update and saves a verified checkpoint artifact at each committed step. Bounded automatic runs, pause at a committed-step boundary, resume, retry and run-state persistence are implemented.

The reference model is a tiny byte-level neural bigram. It does not provide semantic document metadata, a train/validation split, a subword tokenizer or a useful general-purpose LLM. The PyTorch Transformer benchmark introduced in December 2026 uses synthetic token IDs and runs locally; it is not connected to the distributed queue.

GPU adapter discovery and a successful local tensor operation do not make a GPU a cluster worker. A distributed GPU executor, per-node compatibility-aware scheduling and secure Transformer gradient/tensor relay are not implemented. True model/tensor parallelism must shard model parameters/layers and exchange activations; ordinary data parallelism keeps a full model replica on every node.

Physical CPU, GPU, RAM and storage are never pooled into one virtual computer. Each device retains its own memory address space, storage and failure boundary.

## Security boundaries

- The local API uses a generated per-user bearer token, loopback peer checks and browser-Origin rejection.
- The LAN listener binds private interfaces, not a public wildcard address.
- Pairing invitations are signed, expire and are single-use.
- The client pins the controller certificate identity from the signed invitation.
- Sensitive member operations require an active client certificate; revoked members cannot continue using member endpoints.
- Resource sharing and compute contribution are explicit opt-ins.
- Worker processes receive OS-enforced CPU and process-memory limits where supported; failure to apply required limits prevents task execution.
- Artifacts are content-addressed, chunk-verified, quota-limited and guarded by owner/visibility checks.
- There is no arbitrary remote shell or user-supplied executable runner.
- PyTorch Gloo/NCCL/TCPStore collective ports are not exposed directly to the LAN.

## CI versus physical acceptance

The local Transformer/GPU qualification change was merged as PR #7 after all pull-request CI jobs passed, including Go tests, Windows ACL tests, Linux DEB and Windows MSI builds, frontend checks and the fixed CPU-only PyTorch Transformer smoke test. That CI establishes software/build checks, not hardware compatibility.

The report in [PHYSICAL-ACCEPTANCE-REPORT.md](PHYSICAL-ACCEPTANCE-REPORT.md) is still an evidence template. No physical Pop!_OS/Windows two-computer results should be inferred from CI. Required manual checks include discovery/pairing, firewall and DHCP behavior, startup/reconnect, Windows ACL behavior, OS CPU/RAM limits, memory pressure, cancellation, revocation/rejoin, automatic multi-rank CPU training, restart/recovery, local GPU operation and installer/uninstall behavior.

## Planned, not shipped

- A fixed versioned distributed PyTorch/Transformer runner integrated with the HomeCluster mTLS worker relay.
- Semantic document ingestion, reproducible train/validation splits, a pinned subword tokenizer and tokenized dataset manifests.
- GPU worker executors and capability-aware scheduling for verified CUDA/ROCm/DirectML backends.
- Real model/tensor parallelism with parameter/layer sharding and encrypted activation exchange.
- Benchmark-based scheduling, progress streaming, idempotent client retries, formal audit history and scaling measurements.
- A dedicated remote artifact transfer manager, throughput benchmarks, storage cleanup controls and automatic artifact re-sync verification after controller restore.
- Physical end-to-end acceptance on actual Linux and Windows computers.
- SQLite, generic gRPC, a distributed filesystem, controller replication/failover and arbitrary remote command execution.

Use [IMPLEMENTATION-STATUS-AND-ACCEPTANCE.md](IMPLEMENTATION-STATUS-AND-ACCEPTANCE.md) as the single checklist for the remaining engineering and physical acceptance gates.
