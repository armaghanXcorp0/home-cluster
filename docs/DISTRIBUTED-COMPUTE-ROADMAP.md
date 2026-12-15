# Distributed Compute and LLM Workload Roadmap

## Product objective

The long-term goal is to coordinate CPU and GPU work across Linux and Windows computers for defined distributed workloads, including experiments to build and train a language model. The implementation model is distributed task execution: independent computers do not become one machine with shared CPU, one GPU or one physical RAM address space.

## Current state

The agent reports local CPU, memory, system-volume and GPU model/vendor/PCI identity inventory and can optionally send member snapshots to the controller. On Linux it uses lspci with sysfs fallback; on Windows it uses WMI; NVIDIA driver, VRAM capacity/use, utilization and temperature are enriched from nvidia-smi when available; unavailable values are omitted, not guessed. The CPU worker path provides opt-in policies for controller and joined members, a persistent controller queue, mTLS task claim/completion, lease expiry/retry, cancellation and an allow-listed matrix-multiply benchmark split into row shards. The tiny byte-level CPU training path now uses that same authenticated worker queue: the controller creates one immutable model/data shard per rank, each opted-in machine computes its local gradient using its configured CPU worker count, and the controller independently recomputes and verifies every gradient before sample-weighted aggregation and one global SGD update. The controller persists the run/model state and saves a SHA-256-verified, cluster-visible checkpoint artifact after each committed step. A failed worker step does not advance the model and can be retried. The Workloads screen supports bounded automatic CPU runs of up to 10,000 global steps, queuing the next step only after the previous batch is independently verified, globally committed and checkpointed. Runs persist their target and pause state, can pause at a committed-step boundary, and resume from the last committed model. Each step now traverses every adjacent-byte sample once in deterministic run-seed/step-specific shuffled order, then shards pair boundaries across ranks. The input is a bounded UTF-8 multi-document byte corpus: blank-line-separated documents receive explicit internal boundaries, and the epoch sampler excludes cross-document pairs. Semantic document metadata, train/validation splits and subword tokenization are not implemented. Workers run in isolated processes under Linux systemd/cgroup v2 CPUQuota/MemoryMax or Windows Job Objects with hard CPU and process-memory limits. The task payload is sent only after the OS accepts the requested limits. If the backend is unavailable or rejects the resource properties, the task fails closed rather than running without limits. These limits apply only to the worker process, not unrelated applications or the machine's remaining RAM. A local fixed Transformer benchmark and CUDA/ROCm/DirectML forward/backward smoke test are now included for single-machine qualification. They do not provide a distributed GPU worker, a cluster Transformer trainer, model/tensor parallelism, shared physical RAM or physical multi-device acceptance.

## Target components

1. Hardware inventory: CPU features/cores, RAM, disks, GPU vendor/device ID, optional VRAM/driver metadata and network link. Basic GPU model/vendor/device detection, optional NVIDIA telemetry and fixed local CUDA/ROCm/DirectML forward/backward qualification are implemented. The Workloads screen also provides a bounded synthetic local Transformer benchmark. AMD telemetry, per-node workload compatibility, cluster GPU scheduling and a distributed GPU executor remain future work. Use explicit states: detected, driver-ready, backend-ready, workload-compatible, running and output-verified. Local smoke-test success is not a distributed GPU readiness state.
2. Contribution policy: per-node CPU budget, RAM safety reserve, GPU permission/VRAM budget, active hours, thermal/battery limits, pause and withdraw. Enforcement is implemented for isolated task processes using Linux systemd/cgroup v2 scopes and Windows Job Objects; physical qualification, cancellation and memory-pressure tests are still required. Never describe unavailable OS enforcement as active.
3. Authenticated worker protocol: versioned typed job envelopes, mTLS identity, worker capabilities, bounded inputs, deadlines, progress and cancellation. A first mTLS claim/completion protocol and allow-listed CPU matrix task are implemented. Heartbeats/leases recover abandoned work; running cancellation is observed when that bounded task completes. There is no arbitrary shell, PowerShell, Python or executable upload.
4. Controller scheduler: a persistent bounded FIFO queue, basic worker-pull admission by declared CPU/RAM capacity, task cancellation requests, lease recovery, retry attempts and bounded task history are implemented for the CPU prototype. Advanced placement by benchmark/accelerator capability, progress streaming, idempotent client retries and formal audit history remain open. Keep per-node memory separate.
5. Data/checkpoint transport: a first peer API and local store are implemented. Artifacts use a whole-file SHA-256 ID, fixed 1 MiB chunks, per-chunk hashes, final whole-file verification, idempotent retries, owner-only writes/deletes, explicit private/cluster visibility, a 1 GiB per-artifact limit and a 2 GiB per-node store quota. The desktop Artifacts screen, native file picker, local chunk-staging progress, agent publish/sync client and mTLS peer endpoints are implemented. Repeating the same chunk is safe after interruption, but dedicated remote-transfer progress/resume UI and transfer benchmarks remain open. Separate control traffic from bulk model data.
6. Distributed training adapters: the current Go byte-level CPU reference now supports mTLS task relay to separate opted-in nodes, local multi-CPU gradient computation, controller-side deterministic gradient verification, sample-weighted global aggregation, clipped SGD, persisted run/model state, lease-based retry and a verified checkpoint artifact after each committed step. The Workloads UI supports bounded automatic multi-step runs, step-boundary pause/resume and explicit retry of a failed uncommitted step. The model remains a 256-byte-vocabulary neural bigram. A verified checkpoint can manually reconstruct a missing run record when the controller authority and artifact store remain available, but it does not rebuild pairing or workload state after total authority-state loss. A fixed distributed PyTorch/Transformer runner, model/tensor parallelism and a GPU worker executor remain future work. The current PyTorch Transformer is a single-machine synthetic benchmark only. Encrypted control-plane backup/restore now recovers the controller signing identity, membership, policies, queue and training state on a clean computer; large artifact bytes remain separate and must be re-synced from an approved member. Manual reconstruction of a missing run record from a verified checkpoint is implemented when the authority key and artifact store remain available. The HCG1 binary gradient codec is included as a format prototype but is not yet the active mTLS transport encoding (the current worker queue uses bounded JSON inside TLS). Raw Gloo/TCPStore must not be exposed on the LAN.

## Local training runtime probe

A bounded local probe is now included in the desktop Workloads view. It checks the Python interpreter already available on PATH and reports installed PyTorch, torch.distributed, Gloo/NCCL and local CUDA/ROCm/DirectML information. The probe executes a fixed built-in inspection snippet with a 20-second deadline and bounded output; it does not install software, download models, execute user code, launch training or expose collective ports.

This detection is local to each device. A reported backend or adapter is not evidence that it can train a HomeCluster workload or communicate with another OS/device. Real tensor-operation, memory-pressure and cross-node qualification remain required. Windows Gloo support remains experimental pending physical Windows testing.

## Hardware and network feasibility

The reported lab has two older Intel mobile laptops with 8 GB RAM each and a Windows computer reported with an AMD Radeon RX 5500 XT and 16 GB RAM. Exact CPU SKUs, NVIDIA GPU models/drivers, AMD runtime, VRAM and LAN speed must be detected before scheduling.

A wired 1 Gbps LAN is a sensible baseline for experiments exchanging tensors frequently. Wi-Fi or 100 Mbps links can bottleneck. Distributed training may be slower than one computer when synchronization and transfer costs exceed the added compute.

## Milestones and proof

| Milestone | Deliverable | Exit evidence |
|---|---|---|
| C0 | CPU/GPU capability inventory | Pop!_OS and Windows values match OS/vendor tools |
| C1 | Per-node contribution policy | Isolated worker process gets OS CPU quota and memory ceiling through systemd/cgroup v2 on Linux or Job Objects on Windows; verify runtime availability and physical limits on target devices |
| C2 | Authenticated worker and typed task API | Built-in matrix task runs over mTLS; controller independently verifies deterministic output; no shell route |
| C3 | Queue and basic scheduler | Persistent FIFO worker-pull queue, cancellation request, lease recovery/retry and verified outputs; smarter placement/progress remain |
| C4 | Model/checkpoint transport | Desktop import, local chunk staging, mTLS publish/sync and per-chunk/full-file verification implemented; dedicated remote progress UI, transfer benchmarks and physical multi-node verification remain |
| C5 | Distributed training adapter | mTLS gradient tasks, local CPU parallelism, deterministic controller verification, sample-weighted global SGD, persisted run/model state, bounded automatic target steps, pause/resume, sequential global-step scheduling, per-step checkpoint artifacts, manual per-run checkpoint reconstruction and restart/lease-recovery tests; physical node validation remains |
| C6 | Performance qualification | Single-node vs multi-node timing, network, memory and recovery benchmarks |

## Explicit non-goals

- Shared physical RAM or a universal address space.
- Making AMD hardware appear as NVIDIA CUDA.
- Automatically spreading arbitrary applications across PCs.
- GPU pooling without a compatible distributed framework/backend.
- Claiming LLM training works before a real multi-node training and recovery run passes.

## Local Transformer and GPU qualification

The Workloads screen can run a fixed two-layer PyTorch Transformer benchmark locally on CPU or, when the selected local operation succeeds, CUDA/ROCm/DirectML. It uses synthetic token IDs, performs one warm-up update plus 1–20 measured steps, caps CPU threads at two and runs under a 45-second deadline. It does not read user data, save a model or enter the distributed worker queue. The runtime probe separately runs a tiny fixed forward/backward operation for each detected GPU backend. Adapter detection without a successful operation is shown as detected/unverified. See `docs/TRANSFORMER-GPU-QUALIFICATION.md`.

## Current prototype scope

The desktop **Workloads** screen can queue a CPU matrix-multiply benchmark, one manual step of the tiny byte-level language-model reference, or a bounded automatic training run of up to 10,000 global steps. Each joined computer must opt in from **Resources → Compute contribution**, choose CPU worker count and memory budget, then save. The controller itself must also have compute contribution enabled to start a training run. The selected training world size is the number of gradient ranks, not a shared CPU/RAM pool; every rank keeps its own model replica. The controller verifies worker gradients and commits the next model version only when every rank in the current step has completed. Automatic runs queue the next step only after that commit and checkpoint are durable; pause takes effect at the next committed boundary. This validates bounded distributed CPU training orchestration for the tiny reference model, not production LLM training or GPU compute.

The policy's memory value is both a bounded task-admission estimate and an OS process-memory ceiling for the isolated worker. The OS limit applies only to the worker process, not the desktop app or other applications. If the platform backend cannot apply CPU and memory limits, the worker does not run. Complete physical cancellation, OOM, cleanup and resource-measurement tests on the target Linux and Windows devices before production.

## Next implementation priorities

1. Complete physical Pop!_OS and Windows acceptance for the existing pairing, OS CPU/RAM limits, cancellation, multi-rank automatic TinyByteLM training, pause/resume, worker/controller restart and artifact re-sync workflows. Record only measured evidence.
2. Build the missing semantic data pipeline: explicit document metadata, deterministic train/validation split, pinned subword tokenizer, tokenized shard format and content-addressed manifests.
3. Implement a fixed, versioned distributed PyTorch/Transformer CPU runner over the authenticated mTLS relay. Bind every result to run, global step, rank, model digest, dataset/tokenizer digest, tensor schema and sample count; reject stale, duplicate, oversized and non-finite contributions.
4. Add a GPU executor only after the same runner is correct on CPU. Implement exact per-node CUDA/ROCm/DirectML compatibility checks, explicit VRAM budgets and unsupported-device rejection. Local smoke-test success must not automatically enable cluster scheduling.
5. Implement real model/tensor parallelism separately: parameter/layer sharding, encrypted activation exchange, distributed optimizer state and checkpoint resharding. Prove correctness for a model larger than any one participating node's available memory.
6. Improve scheduler placement/observability with capability-aware decisions, per-node progress, idempotent retries, formal audit history and thermal/memory/VRAM admission.
7. Complete durable artifact transfer management, including pause/resume across app restarts, throughput/interruption benchmarks, cleanup controls and verified re-sync after controller restore.
8. Benchmark single-node, multi-node CPU and each individually supported GPU over Ethernet and Wi-Fi. Publish step time/tokens per second, traffic, per-node CPU/RAM/VRAM and scaling efficiency.
9. Treat iOS/mobile compute as a separate scope decision. It is not part of the current Linux/Windows app.

## Encrypted controller backup and recovery

The desktop Resources screen can export a password-encrypted `.hcbak` file and restore it on a fresh HomeCluster installation. The backup includes the cluster metadata, Ed25519 controller authority private key and the complete validated authority state: approved/revoked membership records, display names, compute contribution policies, workload history/queue and training-run model/data/progress. The bundle uses PBKDF2-HMAC-SHA256 (310,000 iterations) to derive an AES-256-GCM key, authenticates the ciphertext, and is validated by loading it in a protected temporary directory before export or restore. Passwords are 12–1,024 printable ASCII characters without spaces.

Restore refuses to overwrite existing cluster metadata, signing keys or authority state. It writes protected files with restrictive permissions and rolls back partial writes. Only the authenticated loopback desktop API can invoke these actions. The password is not stored by HomeCluster; users must keep it separately from the backup file.

The controller backup does **not** include large dataset/model/checkpoint artifact bytes. Those remain in the separate content-addressed artifact store and must be re-synced from an approved member after restoring the controller. Keep at least one other copy of important artifacts. This is controller control-plane disaster recovery, not a backup of all user files on every node.
