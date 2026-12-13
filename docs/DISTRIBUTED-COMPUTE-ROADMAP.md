# Distributed Compute and LLM Workload Roadmap

## Product objective

The long-term goal is to coordinate CPU and GPU work across Linux and Windows computers for defined distributed workloads, including experiments to build and train a language model. The implementation model is distributed task execution: independent computers do not become one machine with shared CPU, one GPU or one physical RAM address space.

## Current state

The agent reports local CPU, memory, system-volume and GPU model/vendor/PCI identity inventory and can optionally send member snapshots to the controller. On Linux it uses lspci with sysfs fallback; on Windows it uses WMI; NVIDIA driver, VRAM capacity/use, utilization and temperature are enriched from nvidia-smi when available; unavailable values are omitted, not guessed. A first CPU-only execution prototype now provides opt-in policies for both the controller host and joined members, a persistent controller queue, mTLS worker claim/completion APIs, lease expiry/retry, cancellation requests, and an allow-listed deterministic matrix-multiply benchmark split into independently claimable row shards. The controller host can process local shards while multiple joined members process other shards at the same time. The controller independently recomputes each shard, checks contiguous row coverage and publishes the combined matrix digest only when all shards pass. The worker validates current local capacity before claiming a task, then starts the allow-listed task in a separate executable process. Linux uses a transient systemd scope with cgroup v2 CPUQuota and MemoryMax; Windows assigns the child process to a Job Object with a hard CPU rate, process-memory limit, one-process limit and kill-on-close. The task payload is sent only after the OS accepts the requested limits. If the backend is unavailable or rejects the resource properties, the task fails closed rather than running without limits. The limits apply to the worker process, not unrelated applications or the machine's remaining RAM. GPU execution and network-distributed model training are not implemented. Verified dataset/model/checkpoint artifact storage and mTLS transfer are implemented; the first tiny byte-level CPU model, in-process sample sharding/gradient aggregation and bounded checkpoint codec now exist as a numerical reference. Automatic checkpoint commits, crash recovery and physical multi-node gradient exchange remain open.

## Target components

1. Hardware inventory: CPU features/cores, RAM, disks, GPU vendor/device ID, optional VRAM/driver metadata and network link. Basic GPU model/vendor/device detection and optional NVIDIA driver telemetry (VRAM use, utilization and temperature) are implemented; AMD telemetry, driver/runtime readiness, backend checks and workload compatibility remain future work. Use explicit states: detected, driver-ready, backend-ready, workload-compatible, running and output-verified. Current implementation detects adapter identity and optional NVIDIA telemetry; no GPU workload state or execution backend is available.
2. Contribution policy: per-node CPU budget, RAM safety reserve, GPU permission/VRAM budget, active hours, thermal/battery limits, pause and withdraw. Enforcement is implemented for isolated task processes using Linux systemd/cgroup v2 scopes and Windows Job Objects; physical qualification, cancellation and memory-pressure tests are still required. Never describe unavailable OS enforcement as active.
3. Authenticated worker protocol: versioned typed job envelopes, mTLS identity, worker capabilities, bounded inputs, deadlines, progress and cancellation. A first mTLS claim/completion protocol and allow-listed CPU matrix task are implemented. Heartbeats/leases recover abandoned work; running cancellation is observed when that bounded task completes. There is no arbitrary shell, PowerShell, Python or executable upload.
4. Controller scheduler: a persistent bounded FIFO queue, basic worker-pull admission by declared CPU/RAM capacity, task cancellation requests, lease recovery, retry attempts and bounded task history are implemented for the CPU prototype. Advanced placement by benchmark/accelerator capability, progress streaming, idempotent client retries and formal audit history remain open. Keep per-node memory separate.
5. Data/checkpoint transport: a first peer API and local store are implemented. Artifacts use a whole-file SHA-256 ID, fixed 1 MiB chunks, per-chunk hashes, final whole-file verification, idempotent retries, owner-only writes/deletes, explicit private/cluster visibility, a 1 GiB per-artifact limit and a 2 GiB per-node store quota. The desktop Artifacts screen, native file picker, local chunk-staging progress, agent publish/sync client and mTLS peer endpoints are implemented. Repeating the same chunk is safe after interruption, but dedicated remote-transfer progress/resume UI and transfer benchmarks remain open. Separate control traffic from bulk model data.
6. Distributed training adapters: the security and implementation decision is documented in `DISTRIBUTED-TRAINING-ENGINE-DESIGN.md`. The tiny Go byte-level CPU model is an in-process numerical reference only: sample sharding, typed gradients, sample-weighted aggregation, clipped SGD, numerical-equivalence tests and a versioned checkpoint codec are implemented. The fixed PyTorch runner, authenticated mTLS gradient relay between physical nodes, automatic committed-step checkpointing, crash recovery, model/tensor parallelism and GPU execution are still future work. Raw Gloo/TCPStore must not be exposed on the LAN.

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
| C5 | Distributed training adapter | Tiny in-process CPU reference and checkpoint codec exist; secure mTLS gradient relay between separate nodes, fixed runner, committed-step persistence and recovery tests remain |
| C6 | Performance qualification | Single-node vs multi-node timing, network, memory and recovery benchmarks |

## Explicit non-goals

- Shared physical RAM or a universal address space.
- Making AMD hardware appear as NVIDIA CUDA.
- Automatically spreading arbitrary applications across PCs.
- GPU pooling without a compatible distributed framework/backend.
- Claiming LLM training works before a real multi-node training and recovery run passes.

## Current prototype scope

The desktop **Workloads** screen can queue a CPU matrix-multiply task (size 8–128, fixed seed). A joined computer must opt in from **Resources → Compute contribution**, choose CPU worker count and memory budget, then save. The agent polls the controller in the background and only runs this built-in task. The controller recomputes the expected digest before recording a completed result. This validates secure job dispatch and CPU execution across machines; it is not a distributed matrix algorithm, GPU compute, or LLM training.

The policy's memory value is both a bounded task-admission estimate and an OS process-memory ceiling for the isolated worker. The OS limit applies only to the worker process, not the desktop app or other applications. If the platform backend cannot apply CPU and memory limits, the worker does not run. Complete physical cancellation, OOM, cleanup and resource-measurement tests on the target Linux and Windows devices before production.

## First implementation slice

Complete hardware inventory validation and expose detected GPU adapters in the desktop Resources screen, then build safe CPU/RAM budgets, then an authenticated built-in remote task such as a deterministic checksum or matrix benchmark. Add a framework-specific training adapter only after worker transport, scheduling, checkpointing and output validation are stable.
