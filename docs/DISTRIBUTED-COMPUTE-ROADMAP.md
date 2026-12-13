# Distributed Compute and LLM Workload Roadmap

## Product objective

The long-term goal is to coordinate CPU and GPU work across Linux and Windows computers for defined distributed workloads, including experiments to build and train a language model. The implementation model is distributed task execution: independent computers do not become one machine with shared CPU, one GPU or one physical RAM address space.

## Current state

The agent reports local CPU, memory, system-volume and GPU model/vendor/PCI identity inventory and can optionally send member snapshots to the controller. On Linux it uses lspci with sysfs fallback; on Windows it uses WMI; NVIDIA driver, VRAM capacity/use, utilization and temperature are enriched from nvidia-smi when available; unavailable values are omitted, not guessed. A first CPU-only execution prototype now provides opt-in policies for both the controller host and joined members, a persistent controller queue, mTLS worker claim/completion APIs, lease expiry/retry, cancellation requests, and an allow-listed deterministic matrix-multiply benchmark split into independently claimable row shards. The controller host can process local shards while multiple joined members process other shards at the same time. The controller independently recomputes each shard, checks contiguous row coverage and publishes the combined matrix digest only when all shards pass. The worker validates the current CPU/RAM budget before claiming each task. These are application-level admission limits: CPU worker count limits HomeCluster goroutines and the memory budget rejects tasks whose estimated footprint is too large; neither cgroups nor Windows Job Objects currently enforce a hard process-wide limit. GPU execution, checkpoint transfer and distributed model training are not implemented.

## Target components

1. Hardware inventory: CPU features/cores, RAM, disks, GPU vendor/device ID, optional VRAM/driver metadata and network link. Basic GPU model/vendor/device detection and optional NVIDIA driver telemetry (VRAM use, utilization and temperature) are implemented; AMD telemetry, driver/runtime readiness, backend checks and workload compatibility remain future work. Use explicit states: detected, driver-ready, backend-ready, workload-compatible, running and output-verified. Current implementation detects adapter identity and optional NVIDIA telemetry; no GPU workload state or execution backend is available.
2. Contribution policy: per-node CPU budget, RAM safety reserve, GPU permission/VRAM budget, active hours, thermal/battery limits, pause and withdraw. Enforce Linux limits using tested cgroups v2 and Windows limits using tested Job Objects. Never describe an advisory setting as enforced.
3. Authenticated worker protocol: versioned typed job envelopes, mTLS identity, worker capabilities, bounded inputs, deadlines, progress and cancellation. A first mTLS claim/completion protocol and allow-listed CPU matrix task are implemented. Heartbeats/leases recover abandoned work; running cancellation is observed when that bounded task completes. There is no arbitrary shell, PowerShell, Python or executable upload.
4. Controller scheduler: a persistent bounded FIFO queue, basic worker-pull admission by declared CPU/RAM capacity, task cancellation requests, lease recovery, retry attempts and bounded task history are implemented for the CPU prototype. Advanced placement by benchmark/accelerator capability, progress streaming, idempotent client retries and formal audit history remain open. Keep per-node memory separate.
5. Data/checkpoint transport: not implemented. Add content-addressed chunks, checksums, quotas, resumable transfer and explicit storage permissions before moving model weights/checkpoints. Separate control traffic from bulk model data.
6. Distributed training adapters: begin with CPU preprocessing and deterministic validation tasks. Later add a named framework/backend with explicit data, tensor or pipeline parallelism, collective communication and verified checkpoints. A remote GPU is not automatically a local CUDA/HIP device.

## Hardware and network feasibility

The reported lab has two older Intel mobile laptops with 8 GB RAM each and a Windows computer reported with an AMD Radeon RX 5500 XT and 16 GB RAM. Exact CPU SKUs, NVIDIA GPU models/drivers, AMD runtime, VRAM and LAN speed must be detected before scheduling.

A wired 1 Gbps LAN is a sensible baseline for experiments exchanging tensors frequently. Wi-Fi or 100 Mbps links can bottleneck. Distributed training may be slower than one computer when synchronization and transfer costs exceed the added compute.

## Milestones and proof

| Milestone | Deliverable | Exit evidence |
|---|---|---|
| C0 | CPU/GPU capability inventory | Pop!_OS and Windows values match OS/vendor tools |
| C1 | Per-node contribution policy | CPU goroutine count and task estimated-memory admission checked before each claim; hard OS enforcement still requires cgroups v2 / Windows Job Objects and measurement |
| C2 | Authenticated worker and typed task API | Built-in matrix task runs over mTLS; controller independently verifies deterministic output; no shell route |
| C3 | Queue and basic scheduler | Persistent FIFO worker-pull queue, cancellation request, lease recovery/retry and verified outputs; smarter placement/progress remain |
| C4 | Model/checkpoint transport | Not started; content-addressed resumable chunks and checksums still required |
| C5 | Distributed training adapter | Named small model completes on heterogeneous nodes with checkpoints and numerical validation |
| C6 | Performance qualification | Single-node vs multi-node timing, network, memory and recovery benchmarks |

## Explicit non-goals

- Shared physical RAM or a universal address space.
- Making AMD hardware appear as NVIDIA CUDA.
- Automatically spreading arbitrary applications across PCs.
- GPU pooling without a compatible distributed framework/backend.
- Claiming LLM training works before a real multi-node training and recovery run passes.

## Current prototype scope

The desktop **Workloads** screen can queue a CPU matrix-multiply task (size 8–128, fixed seed). A joined computer must opt in from **Resources → Compute contribution**, choose CPU worker count and memory budget, then save. The agent polls the controller in the background and only runs this built-in task. The controller recomputes the expected digest before recording a completed result. This validates secure job dispatch and CPU execution across machines; it is not a distributed matrix algorithm, GPU compute, or LLM training.

The policy's memory value is an application-level admission estimate, not an OS-enforced RAM ceiling. A malicious or faulty worker can still exceed it outside the built-in runner. Before production, enforce quotas using cgroups v2 on Linux and Windows Job Objects, including cancellation and cleanup tests.

## First implementation slice

Complete hardware inventory validation and expose detected GPU adapters in the desktop Resources screen, then build safe CPU/RAM budgets, then an authenticated built-in remote task such as a deterministic checksum or matrix benchmark. Add a framework-specific training adapter only after worker transport, scheduling, checkpointing and output validation are stable.
