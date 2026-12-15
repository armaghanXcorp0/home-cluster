# Implementation status and acceptance gates

Snapshot: 15 December 2026. This is the consolidated remaining-work checklist for `home-cluster`. It separates merged software from features that are still prototypes and from tests that require the owner's physical devices.

## Merged software baseline

The following capabilities are present on `main`:

- Tauri 2 desktop app and bundled Go node agent for Linux DEB and Windows MSI.
- LAN discovery, signed one-use pairing invitations, owner approval, node identity, mTLS membership and revocation.
- CPU/RAM/disk/GPU inventory; opt-in resource sharing.
- Authenticated local API and mTLS peer API.
- Allow-listed CPU work queue with leases, retry/cancellation, isolated worker processes and OS CPU/process-memory limits.
- Content-addressed artifact store and desktop import, local staging, publish and sync workflow.
- Experimental distributed CPU TinyByteLM training, controller gradient verification, global SGD commit, bounded automatic runs, pause/resume, checkpoint artifacts and run recovery.
- Encrypted controller control-plane backup/restore.
- Local GPU forward/backward qualification and synthetic local PyTorch Transformer benchmark; PR #7 merged after its complete CI matrix passed.

These are software implementation claims, not a statement that every combination of physical hardware has passed acceptance.

## Remaining engineering work

| ID | Workstream | Current state | Required completion evidence |
|---|---|---|---|
| E1 | Physical Linux/Windows acceptance | Not evidenced yet | Dated test results for all applicable rows in [PHYSICAL-ACCEPTANCE-REPORT.md](PHYSICAL-ACCEPTANCE-REPORT.md), including two-computer pairing, OS limits, restarts, cancellation and multi-rank CPU run |
| E2 | Semantic dataset pipeline | Not implemented | Versioned document metadata, deterministic train/validation split, pinned subword tokenizer, tokenized shard manifest, reproducible digests and leakage/boundary tests |
| E3 | Distributed PyTorch/Transformer CPU runner | Not implemented | Fixed signed/versioned runner; model/config/dataset/tokenizer digests; bounded training spec; mTLS relay integration; tensor schema validation; controller-verified contributions; numerical-equivalence tests and restart-safe checkpoints |
| E4 | GPU worker execution | Local-only qualification exists | Per-node runtime/backend compatibility state; explicit GPU contribution/VRAM budget; executor for an exact supported backend; capability-aware scheduler; negative tests proving unsupported devices are never assigned |
| E5 | Model/tensor parallelism | Not implemented | Actual layer/parameter sharding and encrypted activation exchange; distributed optimizer/checkpoint state; prove a model larger than one node's available memory can train correctly |
| E6 | Capability-aware scheduler and observability | Basic FIFO CPU queue exists | Benchmark-driven CPU/GPU placement, per-node task progress, idempotent client retries, formal audit history, thermal/VRAM/memory admission and worker recovery tests |
| E7 | Artifact transfer management | Basic transfer exists | Durable transfer queue, pause/resume UI, retry state across app restarts, throughput/interruption benchmarks, cleanup/quota controls and verified artifact re-sync after controller restore |
| E8 | Performance qualification | Not complete | Reproducible single-node, multi-node CPU, and each supported GPU benchmark over Ethernet and Wi-Fi; report wall time, tokens/sec, traffic, CPU/RAM/VRAM and scaling efficiency |
| E9 | iOS/mobile worker | Not part of current client matrix | Separate product/architecture decision; an iPhone does not contribute compute to the current Linux/Windows desktop cluster |

## Non-negotiable technical boundaries

1. CPU, GPU, RAM and storage remain physically distributed. The application may schedule tasks across devices; it cannot pool physical RAM into one address space.
2. Data parallelism keeps a full model replica on every rank. A model that does not fit on one computer requires real model/tensor parallelism, not merely more data-parallel workers.
3. Local GPU detection, a successful smoke test and a local benchmark do not mean the GPU is schedulable for a distributed workload.
4. Do not expose raw Gloo, NCCL or TCPStore ports. Distributed training traffic must use authenticated, encrypted HomeCluster transport or a separately reviewed secure tunnel.
5. Workers must run a fixed versioned runner, not arbitrary user Python or uploaded executables. Dataset/model/tokenizer manifests and all tensor payloads require explicit schemas, sizes and digests.
6. A worker contribution must be bound to the exact run, step, rank, model version and dataset shard. Reject stale, duplicate, malformed, oversized and non-finite values.
7. A failed/incomplete global step must not update the model or optimizer. Resume only from a verified committed checkpoint.

## Recommended implementation sequence

1. Complete E1 physical acceptance and preserve the evidence report. This validates the existing baseline before adding more layers.
2. Implement E2 dataset/tokenizer manifests and deterministic train/validation preparation in isolation with unit and reproducibility tests.
3. Implement E3 as a fixed CPU-only PyTorch runner first. Route it through the existing mTLS relay; keep Gloo/TCPStore ports private.
4. Add E4 for one explicitly supported backend at a time. Run CPU fallback and negative compatibility tests before adding additional devices.
5. Implement E5 as a separate architecture milestone; data parallelism is not a substitute.
6. Complete E6–E8 performance, transfer durability and scheduling observability.
7. Decide separately whether an iOS/mobile worker is worth the development and platform constraints.

## Current milestone state

- PR #7: merged after successful pull-request CI. It adds local GPU and Transformer qualification only.
- Physical acceptance: pending real-machine evidence.
- Distributed Transformer: pending.
- Distributed GPU worker/scheduler: pending.
- Model/tensor parallelism: pending.
- Shared physical RAM: not a feature and not a goal.
