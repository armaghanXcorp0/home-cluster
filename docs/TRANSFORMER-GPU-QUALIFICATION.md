# Local Transformer and GPU Qualification

## What this milestone adds

The Workloads screen has a user-triggered local Transformer benchmark. It runs a fixed, built-in two-layer decoder-style Transformer using synthetic token IDs. The test is intentionally small:

- 256-token byte vocabulary
- 32-dimensional hidden state and two attention blocks
- batch size 4 and sequence length 24
- one warm-up update followed by 1–20 measured optimizer steps
- a 45-second execution deadline
- CPU thread count capped at two for this diagnostic

The benchmark reports the backend actually used, device name, PyTorch version, elapsed time, milliseconds per optimizer step, steps/second, tokens/second, final loss and peak CUDA/ROCm memory when the framework exposes it.

The **Automatic** mode tries a local CUDA/ROCm device, then DirectML, and falls back to CPU if the local GPU operation fails. **GPU only** never silently falls back to CPU. The app does not install Python/PyTorch, load a user-provided Python file, read the selected training corpus, fetch a model, upload data or save a model/checkpoint. The local API route is loopback-only and requires the generated bearer token.

The separate runtime readiness check now performs a tiny fixed forward/backward operation on the first CUDA/ROCm device and each DirectML adapter it can enumerate. An adapter reported as present but failing this check is shown as detected/unverified, not GPU-ready.

## What it does not prove

This is a local backend qualification and throughput baseline, not distributed GPU training. A successful result proves only that this particular small model step completed on one local backend. It does not prove:

- that a GPU can run every PyTorch model or operator;
- that two machines have compatible framework/device versions;
- that a GPU can be scheduled as a cluster worker;
- that model/optimizer state can be synchronized safely between nodes;
- that multiple GPUs/nodes scale faster than one machine;
- that a large Transformer fits in available VRAM/RAM;
- or that tensor/model parallelism is implemented.

The current HomeCluster distributed trainer is still the Go TinyByteLM CPU reference. Its mTLS worker queue and deterministic gradient verifier do not yet accept the Transformer model's parameter tensors. The Transformer benchmark is not sent to cluster members.

## Hardware notes for this lab

The reported Windows computer has an AMD Radeon RX 5500 XT. Do not mark this card as ROCm-supported based on model detection. AMD's current ROCm Radeon 7.2.1 Windows support matrix lists selected RDNA3/RDNA4 devices and does not list the RX 5500 XT: [AMD Windows ROCm compatibility matrix](https://rocm.docs.amd.com/projects/radeon-ryzen/en/latest/docs/compatibility/compatibilityrad/windows/windows_compatibility.html).

On Windows, PyTorch DirectML can run on DirectX 12-capable GPUs, but Microsoft's current documentation describes DirectML as being in maintenance mode, and the Microsoft PyTorch DirectML guidance documents support up to PyTorch 2.3.1. It must therefore be treated as an experimental local option and tested on the actual driver/device: [Microsoft PyTorch DirectML setup](https://learn.microsoft.com/en-us/windows/ai/directml/pytorch-windows), [DirectML project status](https://github.com/microsoft/DirectML).

For Linux, use an officially supported ROCm OS/GPU combination and validate the actual PyTorch operation. Pop!_OS is not itself named in every upstream ROCm support matrix; a supported Ubuntu base version alone does not prove a Pop!_OS GPU stack is supported. CPU training remains the fallback.

## Next engineering gates

1. Add a versioned fixed Transformer runner and a strict model/config/dataset manifest. Do not accept arbitrary uploaded scripts or Python pickle files.
2. Add a bounded gradient/tensor artifact protocol for this runner with exact run ID, step, model digest, tensor schema, sample count and finite-value validation.
3. Integrate the runner into the existing controller mTLS relay. The controller must independently validate/recompute or otherwise verify each worker contribution before committing an optimizer update. Never expose raw Gloo/TCPStore or NCCL peer ports to the LAN.
4. Add a scheduler that explicitly distinguishes CPU, CUDA, ROCm and DirectML workers; unsupported or unverified backends must not receive GPU tasks.
5. For true model/tensor parallelism, implement actual layer/parameter sharding and activation exchange over authenticated encrypted channels, including recovery and mixed-device tests. Data parallelism alone does not combine physical RAM.
6. Complete actual two-device acceptance and record evidence in [the physical acceptance report](PHYSICAL-ACCEPTANCE-REPORT.md). Include controller/worker restarts, link interruption, GPU memory pressure, OS CPU/RAM limits, and single-node versus multi-node timing.

## Acceptance of this milestone

Software acceptance is covered by Go input-validation/API tests and the frontend/desktop CI matrix. Hardware acceptance is still required separately on the target Pop!_OS laptops and Windows PC. Record the actual benchmark JSON and compare it with OS/GPU vendor telemetry; do not fill the physical acceptance sheet based only on CI.
