# Distributed LLM Training Engine — Architecture Decision

**Status:** An experimental network-distributed CPU training step is implemented for the tiny Go byte-level reference model. It uses the existing mTLS worker task channel, local CPU parallelism, controller-side gradient verification/aggregation, a global SGD update, persisted training-run state and a verified checkpoint artifact for every committed step. A separate fixed two-layer PyTorch Transformer benchmark and GPU forward/backward smoke test now qualify one local CPU/CUDA/ROCm/DirectML backend; these synthetic local checks do not enter the cluster queue. No distributed PyTorch/Transformer runner, GPU worker executor, model/tensor parallelism, or physical multi-computer acceptance is shipped.

## Goal

Train a small language model from scratch using selected Windows and Linux computers in one HomeCluster. Each node may contribute its own CPU or a compatible accelerator. A node never contributes a shared physical RAM pool: every node keeps its own memory and storage.

The first CPU software milestone now has a distributed worker-queue implementation, global optimizer commit and per-step checkpoint artifacts. The next qualification gate is a real two-computer run with failure/restart testing on the target OSes before enabling any GPU backend. This remains separate from the existing matrix-multiply workload prototype.

## Current runtime detection

The desktop Workloads screen can inspect the existing Python 3 interpreter and report PyTorch, torch.distributed, Gloo/NCCL and local CUDA/ROCm/DirectML availability. The probe is bounded, executes only a fixed built-in inspection snippet, and does not install dependencies, execute user scripts or open distributed ports. See TRAINING-RUNTIME-PROBE.md. Its result is only a local capability hint; each node still needs a compatible fixed runner and a real tensor-operation test.

## T1 tiny CPU reference implementation

The Go package at services/node-agent/internal/trainingcore contains a deterministic byte-level neural bigram model (256-byte vocabulary, 16-dimensional embedding, 8,448 parameters), exact adjacent-byte sample sharding, per-rank cross-entropy gradients, sample-weighted aggregation, stale-model checks and clipped SGD. Its in-process reference harness compares one-rank and four-rank updates and tests that a small repeated corpus reduces loss. The mTLS worker queue now carries one bounded gradient task per rank to separate opted-in computers; each rank may further split its local shard across the CPU worker count selected for that machine. The controller recomputes each received gradient from its immutable task payload, rejects mismatches, aggregates every rank and applies one global SGD update only after the full step is complete.

A versioned checkpoint codec binds model weights, dataset/tokenizer digests, runner version, committed step, world size, data cursor and SGD configuration. Its SHA-256 envelope rejects tampering and unknown fields. The controller saves the updated run state and a cluster-visible content-addressed checkpoint artifact after every committed step. On controller restart, the persisted run/task state is loaded; lost worker leases are requeued or failed according to the existing retry policy. Encrypted controller backup/restore separately recovers the signing identity, membership, policies, queue and training-run state; large artifact bytes remain external and must be re-synced. A missing run record can be manually reconstructed from a verified checkpoint only while the original controller authority key and artifact store remain available. A checkpoint alone does not recreate cluster identity or pairing state.

This is an intentionally tiny math/protocol proof, not a Transformer or meaningful language generator. The desktop queues one global step at a time; it is not an unattended multi-epoch or production LLM trainer. See TINY-BYTE-LM-REFERENCE.md.

## Framework direction

Use PyTorch as the first framework adapter rather than implementing automatic differentiation, tensor kernels, optimizers and model formats inside the Go agent. The agent remains the controller, authenticated transport, scheduler and operating-system process supervisor. A fixed, versioned training runner handles the model and optimizer; it does not execute arbitrary uploaded Python.

PyTorch `DistributedDataParallel` is a data-parallel approach: each rank holds a model replica, and gradients are synchronized. It does not automatically split the input batch; the application must partition its dataset (for example with a distributed sampler). This is suitable for an initial small-model experiment only when the full model and optimizer state fit on every participating node. It is not model/tensor parallelism and does not combine RAM.

PyTorch lists Gloo as a CPU-capable backend and NCCL as a CUDA backend. Its distributed package documentation says Linux support is stable while Windows support is prototype. Therefore:
- First qualification target: Linux CPU training with Gloo semantics.
- Windows CPU training: experimental until the same integration suite passes on the target Windows build.
- GPU use is enabled only after a runtime probe confirms a compatible framework, driver, device and workload backend on that exact node.
- Mixed nodes must not be assumed to have interchangeable GPU runtimes.

References:
- [PyTorch distributed communication and backend support](https://docs.pytorch.org/docs/stable/distributed.html)
- [PyTorch DistributedDataParallel](https://docs.pytorch.org/docs/stable/generated/torch.nn.parallel.DistributedDataParallel.html)
- [PyTorch Distributed Checkpoint](https://docs.pytorch.org/docs/stable/distributed.checkpoint.html)

## Security decision: do not expose PyTorch collectives directly

PyTorch's own security guidance states that its distributed primitives (including c10d, RPC and TCPStore) do not authenticate peers or encrypt messages, and that a network participant may execute workload with the privileges of the PyTorch process. Those ports must never be exposed directly to a home LAN or the public internet.

Reference: [PyTorch security — Using distributed features](https://github.com/pytorch/pytorch/blob/main/SECURITY.md#using-distributed-features).

The current HomeCluster CPU reference uses an **mTLS parameter-server relay** over the existing pinned member transport, rather than raw Gloo/TCPStore connections:
1. The controller creates a signed, immutable training-run specification referencing verified dataset, tokenizer and model artifacts by SHA-256 digest.
2. Only approved, non-revoked members with a current mTLS identity can join the run. The controller assigns each a rank and an input-data shard.
3. Every node downloads the exact verified model and data artifacts; the training runner is a built-in, versioned program, never an uploaded script.
4. Each worker computes a bounded number of local micro-batches against the same model-version digest and returns a typed gradient artifact over mTLS.
5. The controller checks run ID, global step, model digest, rank, tensor names/shapes/dtypes, sample count, size ceilings and finite numeric values. It rejects duplicate, stale, malformed or oversized gradients.
6. The controller aggregates gradients weighted by the number of valid samples, applies the optimizer update, writes a new model artifact, and starts the next step only after the previous global step is committed.
7. Workers do not advance to a later step using stale weights. If a worker disconnects, the run pauses or restarts the step under an explicit membership policy; it does not silently mix different model versions.

The current relay trades some bandwidth and throughput for authenticated, encrypted, auditable node-to-controller traffic. Each rank is a bounded allow-listed worker task inside the existing lease/retry system; every worker result is independently recomputed by the controller. The tiny model's local parallel-gradient tests and controller verifier compare against the serial numerical reference. The active relay payload is bounded JSON inside TLS; the HCG1 binary codec below is not yet used on the live path. A future direct-collective mode is allowed only after HomeCluster provides a mutually authenticated encrypted tunnel for every peer-to-peer collective socket and tests reject non-members.

## Gradient transport encoding

The CPU reference includes a fixed HCG1 binary gradient envelope for future mTLS relay use. It carries run/step/model digest/rank/sample count/loss in a strict versioned JSON header, followed by the built-in model's fixed-shape little-endian float64 tensors. The decoder rejects unknown fields, unsupported versions, wrong shapes, truncated or trailing bytes, invalid digests, out-of-range metadata and non-finite tensor values. The codec is bounded to 128 KiB per gradient.

This is a format prototype, not the active payload encoding. The live controller path uses per-task run/step/rank/model binding, member certificate authorization, bounded leases and deterministic re-verification over the existing mTLS worker queue. A measured migration to HCG1 is a future optimization; physical multi-computer acceptance is still pending.

## Training formats and data safety

- Model weights and gradient tensors: use a non-executable tensor format such as Safetensors, with a strict JSON sidecar declaring tensor names, shapes, dtypes, byte counts and digests.
- Dataset: use an explicitly supported, versioned token-ID shard format; reject arbitrary pickled Python objects, executable archives and path traversal.
- Tokenizer: pin its artifact digest in the run spec. Never let a worker silently substitute a tokenizer.
- Gradient payloads: validate bounds and reject NaN/Inf; treat gradients as sensitive because gradient updates can reveal information about training examples.
- Checkpoints: include model state, optimizer state, learning-rate scheduler, global step, RNG state, data-shard cursor, tokenizer/model/dataset digests, runner version and world-size metadata. Save atomically and verify digests before resume.
- Keep a completed immutable checkpoint at every configured recovery interval. A failed partial global step is discarded.

PyTorch Distributed Checkpoint can save state in parallel across ranks and supports loading with a different topology through resharding. It can be evaluated behind the verified HomeCluster transfer layer after the first CPU runner works. It must not bypass the artifact store's mTLS and digest verification.

Reference: [PyTorch Distributed Checkpoint](https://docs.pytorch.org/docs/stable/distributed.checkpoint.html).

## Phased implementation and exit criteria

| Step | Deliverable | Status at this snapshot | Remaining exit evidence |
|---|---|---|---|
| T0 | Local runtime capability probe | **Implemented locally**; fixed CUDA/ROCm/DirectML tensor smoke test and synthetic local Transformer benchmark are merged | Physical results on each target device; this is not cluster GPU readiness |
| T1 | Tiny language-model reference | **Implemented as Go TinyByteLM CPU prototype** with deterministic byte-pair training and local parallel gradients | Replace/extend with a useful fixed PyTorch Transformer runner; add semantic tokenizer and train/validation pipeline |
| T2 | Secure training-run protocol | **Implemented for TinyByteLM CPU path** through approved-member mTLS worker tasks, immutable per-rank payloads, leases and cancellation | Versioned Transformer run manifest and exact runner/model/dataset/tokenizer bindings |
| T3 | Gradient relay and optimizer coordinator | **Implemented for fixed TinyByteLM tensors**; controller independently recomputes worker results and commits one global update | PyTorch tensor schema, size/finite-value validation and numerical equivalence over two real computers |
| T4 | Checkpoint + resume | **Implemented for CPU reference** with per-step artifacts, persisted run state, restart/lease recovery and manual missing-run reconstruction from a verified checkpoint when controller identity and artifact store remain available | Physical controller/worker interruption tests; distributed Transformer optimizer/RNG/data-shard checkpointing |
| T5 | Heterogeneous backend qualification | **Local-only diagnostics implemented**; no GPU worker executor | Per-node compatibility admission, bounded GPU executor, explicit VRAM budgets and cluster CPU fallback tests |
| T6 | Model/tensor parallelism | **Not implemented** | Real parameter/layer sharding, encrypted activation exchange, reshardable optimizer/checkpoints and proof a model larger than one node's RAM/VRAM can train |
| T7 | Performance qualification | **Not complete** | Single-node and multi-node CPU/GPU timing, network traffic, RAM/VRAM and scaling-efficiency results over Ethernet/Wi-Fi |

## Hardware constraints for this lab

The reported Windows Radeon RX 5500 XT is not listed in AMD's current Windows ROCm PyTorch support table (which lists newer Radeon architectures/devices). Do not mark it as a supported training GPU from model detection alone. A Linux-specific compatibility check and actual runtime/device probe are still required. CPU training must remain available even when an accelerator is unsupported.

Reference: [AMD ROCm Radeon Windows compatibility matrix](https://rocm.docs.amd.com/projects/radeon-ryzen/en/latest/docs/compatibility/compatibilityrad/windows/windows_compatibility.html).

The laptops reportedly have 8 GB RAM each. The first training model must be small enough that its full model, gradients, optimizer state, activations and data loader fit safely on every node. Data parallelism does not solve per-node model-memory limits. Model/tensor parallelism is a separate later milestone.

## Non-goals for the first trainer

- Claiming a production-size LLM can be trained on the current home hardware.
- Treating CPU/GPU/RAM across PCs as a single unified device.
- Running arbitrary user scripts or model-provided code on joined workers.
- Sending plaintext Gloo/NCCL/TCPStore collective traffic over a LAN.
- Automatically enabling an AMD/NVIDIA backend because an adapter is detected.
- Marking training complete before numerical equivalence, interruption recovery and real two-computer tests pass.


## Deterministic epoch shuffling

The experimental Go reference trainer now builds an explicit context/target byte-pair set from every adjacent byte in the submitted UTF-8 training text. Before each global step, it deterministically shuffles the complete sample set using the persisted run seed and committed-step index. It then shards pair boundaries across ranks. This is one full pass over the submitted samples per global step, not random sampling with replacement; retries of an uncommitted step reproduce the same sample order. Local CPU worker threads split their rank's packed pair shard and reduce gradients in deterministic worker order. The controller recomputes the exact pair-shard gradient before aggregation.

The text field can contain multiple paragraphs/documents separated by newlines; newline bytes remain part of the byte-level corpus. This is still a single UTF-8 byte stream and a byte-level bigram model, not a semantic document loader, train/validation split, subword tokenizer, Transformer or production LLM pipeline.


## Multi-document sample boundaries

New v2 runs accept blank-line-separated UTF-8 documents. The controller canonicalizes them into an internal corpus with a reserved non-UTF-8 boundary marker. The deterministic epoch builder shuffles only valid within-document adjacent-byte samples and never creates a false cross-document prediction. The dataset digest pins the canonical corpus, and checkpoint restore reconstructs it from the original UI text. Existing v1 checkpoints and runs retain their legacy sequential byte stream.
