# Training runtime capability probe

The Workloads screen includes a **Training runtime readiness** panel. It asks the local Go agent to inspect the machine's existing Python 3/PyTorch installation.

## What is checked

- Python 3 executable and version.
- Whether PyTorch can be imported and its version.
- Whether `torch.distributed` is present.
- Whether Gloo (CPU collective backend) and NCCL are present in that PyTorch build.
- Whether PyTorch reports a usable CUDA/ROCm device and the compiled CUDA/ROCm runtime version.
- Whether `torch-directml` can be imported for local DirectML availability.
- Available GPU device names and reported VRAM, where the framework exposes those values.

The probe has a 20-second execution limit, a 16 KiB output limit, and a bounded device list. It runs a fixed built-in inspection snippet; it does not execute uploaded scripts, install Python packages, download a model or start a training workload.

## How to interpret the results

| Result | Meaning |
|---|---|
| Python not found | No Python 3 executable was found on PATH. |
| Python only | Python 3 exists, but PyTorch is not importable in that interpreter. |
| PyTorch CPU | PyTorch imports, but its Gloo distributed backend was not detected. |
| Gloo available | CPU distributed backend is present. Linux is shown as a candidate; Windows is explicitly shown as experimental. |
| CUDA / ROCm | PyTorch reports a local GPU runtime/device. This does not prove distributed GPU training works across the cluster. |
| DirectML local | A DirectML adapter is detectable for local use only; the current cluster trainer does not treat it as a distributed backend. |

This is a capability probe, not a training-runtime installer. It only checks the interpreter found on PATH. A future managed environment should install a pinned, verified Python/PyTorch runtime per OS and accelerator family, then run the same probe against that environment.

## Security boundary

PyTorch distributed primitives do not provide peer authentication or message encryption by default. The probe does not open Gloo, NCCL, TCPStore or RPC ports. HomeCluster's training design requires authenticated encrypted node communication; never expose PyTorch collective ports to a LAN or internet.

References:
- [PyTorch distributed documentation](https://docs.pytorch.org/docs/stable/distributed.html)
- [PyTorch security guidance for distributed features](https://github.com/pytorch/pytorch/blob/main/SECURITY.md#using-distributed-features)
- [AMD Radeon/ROCm compatibility matrix for Windows](https://rocm.docs.amd.com/projects/radeon-ryzen/en/latest/docs/compatibility/compatibilityrad/windows/windows_compatibility.html)

## Remaining qualification

- Framework/device readiness must be checked on the actual Pop!_OS and Windows computers.
- A detected NVIDIA/AMD/DirectML device must pass a real tensor operation and memory pressure test before being enabled for training.
- Gloo support on Windows remains experimental until the HomeCluster two-node acceptance suite passes.
- An installed PyTorch package may not support the particular detected GPU. Model/vendor detection alone is not a compatibility decision.
