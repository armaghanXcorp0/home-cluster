# Distributed Compute and LLM Workload Roadmap

## Product objective

The long-term goal is to coordinate CPU and GPU work across Linux and Windows computers for defined distributed workloads, including experiments to build and train a language model. The implementation model is distributed task execution: independent computers do not become one machine with shared CPU, one GPU or one physical RAM address space.

## Current state

The agent reports local CPU, memory, system-volume and GPU model/vendor/PCI identity inventory and can optionally send member snapshots to the controller. On Linux it uses lspci with sysfs fallback; on Windows it uses WMI; NVIDIA driver/VRAM data is enriched from nvidia-smi when available. It does not start remote jobs, reserve CPU/RAM, transfer model shards, schedule workloads or coordinate distributed gradients. Resource snapshots are visibility data, not worker capacity reservations.

## Target components

1. Hardware inventory: CPU features/cores, RAM, disks, GPU vendor/device ID, optional VRAM/driver metadata and network link. Basic GPU model/vendor/device detection is implemented; driver/runtime readiness, full VRAM reporting, backend checks and workload compatibility remain future work. Use explicit states: detected, driver-ready, backend-ready, workload-compatible, running and output-verified.
2. Contribution policy: per-node CPU budget, RAM safety reserve, GPU permission/VRAM budget, active hours, thermal/battery limits, pause and withdraw. Enforce Linux limits using tested cgroups v2 and Windows limits using tested Job Objects. Never describe an advisory setting as enforced.
3. Authenticated worker protocol: versioned typed job envelopes, mTLS identity, worker capabilities, bounded inputs, deadlines, progress and cancellation. Use an allow-list of built-in tasks; no arbitrary shell, PowerShell, Python or executable upload.
4. Controller scheduler: queue, admission control, placement by capability and budget, progress, cancellation, retries and audit history. Keep per-node memory separate; use idempotency keys for safe recovery.
5. Data/checkpoint transport: content-addressed chunks, checksums, quotas, resumable transfer and explicit storage permissions. Separate control traffic from bulk model data.
6. Distributed training adapters: begin with CPU preprocessing and deterministic validation tasks. Later add a named framework/backend with explicit data, tensor or pipeline parallelism, collective communication and verified checkpoints. A remote GPU is not automatically a local CUDA/HIP device.

## Hardware and network feasibility

The reported lab has two older Intel mobile laptops with 8 GB RAM each and a Windows computer reported with an AMD Radeon RX 5500 XT and 16 GB RAM. Exact CPU SKUs, NVIDIA GPU models/drivers, AMD runtime, VRAM and LAN speed must be detected before scheduling.

A wired 1 Gbps LAN is a sensible baseline for experiments exchanging tensors frequently. Wi-Fi or 100 Mbps links can bottleneck. Distributed training may be slower than one computer when synchronization and transfer costs exceed the added compute.

## Milestones and proof

| Milestone | Deliverable | Exit evidence |
|---|---|---|
| C0 | CPU/GPU capability inventory | Pop!_OS and Windows values match OS/vendor tools |
| C1 | Per-node contribution limits | CPU and memory limits measured as enforced on each OS |
| C2 | Authenticated worker and typed task API | Built-in remote task runs over mTLS; no shell route |
| C3 | Queue and scheduler | Placement, cancellation, stale-worker handling and verified outputs |
| C4 | Model/checkpoint transport | Interrupted transfers resume and checksums match |
| C5 | Distributed training adapter | Named small model completes on heterogeneous nodes with checkpoints and numerical validation |
| C6 | Performance qualification | Single-node vs multi-node timing, network, memory and recovery benchmarks |

## Explicit non-goals

- Shared physical RAM or a universal address space.
- Making AMD hardware appear as NVIDIA CUDA.
- Automatically spreading arbitrary applications across PCs.
- GPU pooling without a compatible distributed framework/backend.
- Claiming LLM training works before a real multi-node training and recovery run passes.

## First implementation slice

Complete hardware inventory validation and expose detected GPU adapters in the desktop Resources screen, then build safe CPU/RAM budgets, then an authenticated built-in remote task such as a deterministic checksum or matrix benchmark. Add a framework-specific training adapter only after worker transport, scheduling, checkpointing and output validation are stable.
