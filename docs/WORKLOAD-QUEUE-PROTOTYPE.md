# CPU Workload Queue Prototype

## What this prototype proves

This first distributed-compute slice validates a complete, authenticated CPU task round trip between one controller computer and one or more joined member computers:

1. A user explicitly enables compute sharing on a joined member.
2. The member synchronizes its CPU/RAM contribution policy with the controller over the existing mutual-TLS channel.
3. The controller stores that per-member opt-in and refuses workload claims from members without an enabled policy.
4. The member's background agent polls the controller and claims an allow-listed task only when the task's estimated memory fits the declared budget.
5. The member starts the built-in deterministic matrix-multiply task in an isolated child process after the operating system applies the selected CPU and memory limits.
6. The controller recomputes the expected digest independently before it marks the output completed.

No shell, PowerShell, Python, user script, or executable upload is exposed by this protocol.

## Use it from the desktop app

### 1. Set up the controller

On the computer that will own the cluster:

- Install and open HomeCluster.
- Create a cluster.
- Open **My computers** and create a pairing invitation.
- Join the other computer with that invitation.
- Approve the pending computer on the controller.

### 2. Opt in on the controller and workers

On the controller computer:

- Open **Resources**.
- Under **Use the controller computer as a worker**, enable **Allow HomeCluster to run approved compute tasks on this computer**.
- Choose CPU workers and a memory task budget, then save.

On every joining computer that should contribute:

- Open **Resources**.
- Under **Compute contribution**, enable **Allow HomeCluster to run approved compute tasks on this computer**.
- Choose CPU workers and a memory task budget, then save.

Compute sharing is off by default on every computer. The controller stores member opt-in policies and refuses task claims until the member has synchronized an enabled policy over mTLS. The controller host's own policy is stored in the protected cluster authority state. Disabling a policy prevents new claims. A short row-shard already being executed may finish before the worker observes the updated setting; controller-host tasks are also marked cancel-requested locally. If a worker disappears mid-task, its lease expires and the shard is requeued.

### 3. Queue a test job

On the controller computer:

- Open **Workloads**.
- Select a matrix size from 8 to 128.
- Choose a deterministic seed.
- Select **Add workload to queue**.

The Workloads screen shows one batch and its row-shard tasks. Different members can process separate row ranges concurrently. Each shard moves from **QUEUED** to **RUNNING** to **COMPLETED** when an eligible worker claims and finishes it. The controller independently recomputes every shard and only combines contiguous, verified row ranges into the final matrix digest; a mismatch or missing range cannot produce a successful batch.

A queued task can be cancelled immediately. A running task receives a cancellation request and is marked cancelled after the worker reports completion or its lease expires.

## Recovery and safety behavior

- The controller queue is stored in the protected local pairing-state file.
- Worker claims and completions require an approved membership certificate over mTLS.
- Each task has a bounded lease. An abandoned task is requeued after lease expiry, with a maximum of three attempts.
- Revoking a worker removes its compute policy and requeues its active task, unless a cancellation was already requested.
- A worker rechecks current CPU and available memory before claiming a task.
- The controller independently verifies matrix output before recording success.
- Only the built-in `matrix-multiply` kind is accepted. Payload size, matrix size, seed, result size and queue history are bounded.

## Experimental tiny byte-level CPU training

The current training branch also adds a first distributed CPU training path on the same authenticated worker queue. This is a deliberately tiny neural bigram model used to prove that separate computers can calculate and verify gradients before one global optimizer update.

### Run one global training step

1. On the controller, enable **Use the controller computer as a worker** in **Resources**.
2. On each additional computer, approve pairing and enable **Compute contribution**. The member agent checks that Linux systemd/cgroup v2 or Windows Job Object limits are available before saving the opt-in; unsupported machines cannot contribute. Keep the HomeCluster agent running and make sure those devices show online.
3. On the controller, open **Workloads** and inspect **Training runtime readiness**. This panel only detects installed local runtimes; it does not install PyTorch or enable GPU training.
4. In **Model training progress**, check the number of online opted-in devices. Choose a **Worker shards** value no greater than that number. The controller enforces one rank per distinct computer.
5. Enter a run ID and UTF-8 training text, then select **Queue training step**.
6. Watch **Model training progress**. A step is committed only after every assigned computer returns a gradient that passes controller-side verification. The controller sample-weights the gradients, applies one global clipped-SGD update and writes a verified checkpoint artifact.
7. To continue the same run, select **Queue training step** again with the same run ID, seed, worker count and text. The next step uses the previous committed model. Do not change those inputs for an existing run.

A missing training-run record can also be reconstructed manually from a verified checkpoint while the controller authority and local artifact store are still available. In **Artifacts**, copy the full SHA-256 of a completed checkpoint. In **Workloads**, enter the original run ID, paste that digest into **Restore checkpoint SHA-256**, provide the exact original training text, and select **Restore checkpoint**. The agent verifies the artifact and checkpoint envelopes, run ID, dataset digest, tokenizer fingerprint, model digest, runner version, data cursor and optimizer configuration before restoring the committed model and next-step counter. It will not overwrite an existing run or accept different training text. After restore, queue the next step as usual.

This is a per-run recovery path, not a replacement for the controller authority key/state backup: it does not recreate pairing membership, certificates, compute policies or the full workload queue after total loss of the authority state. Full-controller recovery and physical restore qualification remain open.

An in-flight run and task batch are stored in the controller authority state. Worker leases recover abandoned assignments. A failed or cancelled rank fails the whole global step without advancing the model; the same run can be submitted again to retry that step. The desktop shows the committed step count, last loss, model digest and latest checkpoint digest.

### What the model does and does not prove

- Architecture: 256-byte vocabulary, 16-dimensional embedding and linear next-byte softmax head (8,448 parameters).
- Input: raw UTF-8 bytes, maximum 16,384 bytes per training request.
- Parallelism: one data-parallel rank per participating computer; each node further uses its own configured local CPU worker count.
- Synchronization: gradients travel as bounded task JSON inside the existing mTLS connection. The controller recomputes each result against the immutable model/data shard, aggregates all ranks and advances a single global model version.
- Checkpointing: every committed step writes a versioned, SHA-256-verified checkpoint artifact and persists the run state. Controller authority-state restart restores the run and queue; restoring a run from a checkpoint after losing/corrupting the authority state is not yet implemented.
- This is a training/protocol proof, not a Transformer, useful language generator or production LLM.

## Exact limitations

This is a CPU task-dispatch prototype, not a distributed-memory machine or distributed LLM trainer:

- The matrix benchmark is split into independent row-range tasks which can run concurrently on multiple computers. This demonstrates distributed CPU scheduling, but it is not an LLM algorithm or a distributed training framework.
- Actual RAM remains separate on each computer.
- The CPU worker count is enforced as a process-level CPU quota: Linux systemd/cgroup v2 uses CPUQuota; Windows Job Objects use a hard CPU rate cap.
- The memory budget is an OS-enforced process-memory ceiling for the isolated task process, in addition to the task's admission estimate. It does not reserve RAM or throttle unrelated applications.
- If the Linux systemd user manager/controllers or Windows Job Object APIs cannot apply the limits, the worker fails closed and does not execute the task.
- Physical confirmation of CPU quota, memory pressure, cancellation, OOM handling and cleanup is still required on the actual Pop!_OS and Windows devices.
- GPU models are discovered; NVIDIA utilization, temperature and VRAM-use metrics are displayed when `nvidia-smi` exposes them. AMD telemetry and all GPU workload backends remain unimplemented.
- GPU workload execution (including AMD Radeon RX 5500 XT support), a fixed PyTorch/Transformer runner, tensor/model parallelism and pooled physical RAM are not implemented.
- The tiny Go bigram trainer queues one global step per desktop action. It is not an unattended multi-epoch trainer or a production LLM training stack.
- Checkpoint artifact fallback after authority-state loss/corruption, and physical multi-node checkpoint/restore qualification, remain outstanding.
- Physical LAN testing across the target Linux and Windows computers is still required. Passing CI alone does not prove router, firewall, sleep/resume or real-device behavior.

## Acceptance test checklist

Use at least one controller and one worker on the same private LAN. Record OS version, CPU model, available RAM, router/Wi-Fi or Ethernet mode, application build and test time in `PHYSICAL-ACCEPTANCE-REPORT.md`.

- [ ] Controller host cannot claim work before its own opt-in.
- [ ] Member remains unable to claim a task before opt-in.
- [ ] Disabled policy is synchronized to the controller and cannot claim work.
- [ ] Controller host and joined members can claim separate shards from the same batch concurrently.
- [ ] A valid matrix batch is split into row shards and different workers claim distinct ranges concurrently over mTLS.
- [ ] The controller joins ordered row ranges into the same digest as a single-computer matrix calculation.
- [ ] Controller verification accepts an unchanged result and rejects a tampered digest.
- [ ] CPU worker count above local logical processors is rejected.
- [ ] Linux worker process runs inside a transient systemd/cgroup v2 scope with the requested CPUQuota and MemoryMax.
- [ ] Windows worker process is assigned to a Job Object with the requested CPU hard cap and process-memory limit.
- [ ] A worker never executes the payload when OS resource-limit setup fails.
- [ ] A job exceeding the declared memory budget is not assigned.
- [ ] A queued task cancels immediately.
- [ ] A running task becomes cancelled after its worker reports completion.
- [ ] A worker process killed mid-task causes lease expiry and requeue.
- [ ] Revoking a worker requeues its active task and removes its opt-in.
- [ ] Controller restart restores the task queue and member compute policies.
- [ ] With two online opted-in computers, a two-rank training step assigns one rank to each computer; a single computer cannot claim both ranks, including concurrently.
- [ ] Local four-CPU gradient calculation matches the serial reference within the documented tolerance.
- [ ] The controller rejects a tampered, duplicate, stale or non-finite gradient.
- [ ] A complete training step applies exactly one global optimizer update and changes the model digest.
- [ ] Each committed step creates a complete verified checkpoint artifact.
- [ ] Repeating a run ID with identical inputs queues the next step from the committed model; changing the seed, data or worker count is rejected.
- [ ] A controller restart restores training runs and in-flight gradient tasks.
- [ ] A failed rank cancels sibling work, does not advance the global step and allows an explicit retry.
- [ ] Repeat all applicable tests over Wi-Fi and Ethernet, then on Linux and Windows.
