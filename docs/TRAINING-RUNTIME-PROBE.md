# Training runtime and local GPU qualification

The Workloads screen contains two separate, user-triggered local diagnostics: **Training runtime readiness** and the **Transformer benchmark**. Neither diagnostic installs runtimes, accesses the user's training corpus or adds the local machine to a distributed GPU worker pool.

## Runtime readiness probe

The probe asks the local Go agent to inspect the Python 3 interpreter already available on PATH. It reports:

- Python executable/version and whether PyTorch imports.
- PyTorch version and presence of `torch.distributed`.
- Gloo and NCCL availability in that installed build.
- PyTorch CUDA/ROCm device and runtime information when exposed.
- Local `torch-directml` availability and enumerated DirectML adapters, where supported.
- Device names and VRAM information when the framework exposes those values.

The inspection has a 20-second execution limit, a 16 KiB output limit and a bounded device list. It executes a fixed built-in snippet; it does not install packages, download models, execute uploaded code, launch training or expose collective ports.

## Real local tensor smoke test

For detected accelerator adapters, the runtime readiness path attempts a small fixed forward/backward tensor operation. A device is reported as locally verified only when the operation succeeds. An adapter that is merely enumerated, or whose operation fails, remains detected/unverified. This check is per local device and is not a scheduler capability or proof of cross-node compatibility.

## Local Transformer benchmark

The Workloads screen can run a fixed, built-in, two-layer decoder-style PyTorch Transformer benchmark using generated synthetic token IDs. It provides Automatic, CPU-only and GPU-only selection. Automatic may fall back to CPU with an explicit reason; GPU-only must not silently fall back.

The benchmark performs one warm-up update and 1–20 measured optimizer steps, caps CPU threads at two and has a 45-second execution deadline. It reports the backend/device actually used, PyTorch version, elapsed time, step/token throughput, final loss and CUDA/ROCm peak memory when available. It does not load a user model, read a dataset, execute user Python, download a checkpoint or save a trained model.

## Interpretation

| Result | Meaning |
|---|---|
| Python not found | No Python 3 executable was found on PATH. |
| Python only | Python 3 exists, but PyTorch is not importable in that interpreter. |
| PyTorch CPU | PyTorch imports but no usable distributed backend was reported. |
| Gloo available | The local PyTorch build reports Gloo; it does not prove HomeCluster's two-node runner works |
| CUDA / ROCm detected | The local framework reports an accelerator; the device must still pass the real tensor smoke test |
| DirectML detected | A local DirectML adapter is exposed; this is not a HomeCluster distributed backend |
| Local benchmark passed | The fixed synthetic benchmark ran on the reported local backend; it says nothing about multi-node scaling |

## Security boundary

PyTorch distributed primitives do not provide peer authentication or message encryption by default. HomeCluster does not expose Gloo, NCCL, TCPStore or RPC ports. Any future distributed runner must carry bounded, versioned tasks and tensor payloads through authenticated, encrypted HomeCluster transport; raw collective ports must not be opened on the LAN or internet.

References:
- [PyTorch distributed documentation](https://docs.pytorch.org/docs/stable/distributed.html)
- [PyTorch security guidance for distributed features](https://github.com/pytorch/pytorch/blob/main/SECURITY.md#using-distributed-features)
- [AMD Radeon/ROCm compatibility matrix for Windows](https://rocm.docs.amd.com/projects/radeon-ryzen/en/latest/docs/compatibility/compatibilityrad/windows/windows_compatibility.html)
- [Microsoft PyTorch DirectML setup](https://learn.microsoft.com/en-us/windows/ai/directml/pytorch-windows)
- [DirectML project status](https://github.com/microsoft/DirectML)

## Qualification still required

- Run the probe and benchmark on each real Pop!_OS and Windows device and retain the redacted report.
- Compare the reported device/VRAM against OS/vendor tools; never infer a missing value.
- Test sustained memory pressure and confirm the selected device remains stable.
- Verify that a reported backend supports the exact workload before enabling any scheduler route.
- Keep Windows Gloo and DirectML experimental until the exact target machine and worker path pass an integration suite.
- Do not assume that the reported Radeon RX 5500 XT supports the Windows ROCm runtime merely because its model is detected.
- Complete the physical two-computer acceptance checklist before treating the cluster as production-ready.

See [TRANSFORMER-GPU-QUALIFICATION.md](TRANSFORMER-GPU-QUALIFICATION.md), [the physical acceptance report](PHYSICAL-ACCEPTANCE-REPORT.md) and [the training engine design](DISTRIBUTED-TRAINING-ENGINE-DESIGN.md).
