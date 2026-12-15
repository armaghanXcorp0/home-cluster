package trainingruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	probeTimeout = 20 * time.Second
	maxProbeOutput = 16 << 10
	maxDevices = 16
)

type Device struct {
	Name string `json:"name"`
	Backend string `json:"backend"`
	MemoryBytes uint64 `json:"memory_bytes,omitempty"`
	ExecutionTested bool `json:"execution_tested"`
	ExecutionError string `json:"execution_error,omitempty"`
}

type Result struct {
	Status string `json:"status"`
	Platform string `json:"platform"`
	PythonExecutable string `json:"python_executable,omitempty"`
	PythonVersion string `json:"python_version,omitempty"`
	PyTorchVersion string `json:"pytorch_version,omitempty"`
	DistributedAvailable bool `json:"distributed_available"`
	GlooAvailable bool `json:"gloo_available"`
	NCCLAvailable bool `json:"nccl_available"`
	CUDAVersion string `json:"cuda_version,omitempty"`
	ROCmVersion string `json:"rocm_version,omitempty"`
	CUDAAvailable bool `json:"cuda_available"`
	DirectMLAvailable bool `json:"directml_available"`
	GPUExecutionTested bool `json:"gpu_execution_tested"`
	GPUExecutionBackend string `json:"gpu_execution_backend,omitempty"`
	Devices []Device `json:"devices,omitempty"`
	CPUTraining string `json:"cpu_training"`
	GPUTraining string `json:"gpu_training"`
	Notes []string `json:"notes,omitempty"`
	ProbedAtUTC time.Time `json:"probed_at_utc"`
}

type pythonReport struct {
	PythonMajor int `json:"python_major"`
	PythonVersion string `json:"python_version"`
	PyTorchAvailable bool `json:"pytorch_available"`
	PyTorchVersion string `json:"pytorch_version,omitempty"`
	PyTorchError string `json:"pytorch_error,omitempty"`
	DistributedAvailable bool `json:"distributed_available"`
	GlooAvailable bool `json:"gloo_available"`
	NCCLAvailable bool `json:"nccl_available"`
	CUDAVersion string `json:"cuda_version,omitempty"`
	ROCmVersion string `json:"rocm_version,omitempty"`
	CUDAAvailable bool `json:"cuda_available"`
	Devices []Device `json:"devices,omitempty"`
	DirectMLAvailable bool `json:"directml_available"`
	CUDAExecutionTested bool `json:"cuda_execution_tested"`
	CUDAExecutionError string `json:"cuda_execution_error,omitempty"`
	DirectMLExecutionTested bool `json:"directml_execution_tested"`
	DirectMLExecutionError string `json:"directml_execution_error,omitempty"`
}

type lookupFunc func(string) (string, error)
type commandFunc func(context.Context, string, ...string) ([]byte, error)

const pythonProbe = `import json, platform, sys

r = {
    "python_major": int(sys.version_info[0]),
    "python_version": platform.python_version(),
    "pytorch_available": False,
    "distributed_available": False,
    "gloo_available": False,
    "nccl_available": False,
    "cuda_available": False,
    "directml_available": False,
    "devices": [],
    "cuda_execution_tested": False,
    "directml_execution_tested": False,
}
try:
    import torch
    r["pytorch_available"] = True
    r["pytorch_version"] = str(torch.__version__)[:80]
    r["cuda_version"] = str(torch.version.cuda or "")
    r["rocm_version"] = str(torch.version.hip or "")
    try:
        r["cuda_available"] = bool(torch.cuda.is_available())
        if r["cuda_available"]:
            for index in range(min(int(torch.cuda.device_count()), 16)):
                try:
                    props = torch.cuda.get_device_properties(index)
                    device = torch.device("cuda:" + str(index))
                    tested = False
                    error = ""
                    try:
                        sample = torch.randn((8, 32), device=device, requires_grad=True)
                        layer = torch.nn.Linear(32, 16).to(device)
                        loss = layer(sample).square().mean()
                        loss.backward()
                        if sample.grad is None or not bool(torch.isfinite(sample.grad).all().item()):
                            raise RuntimeError("non-finite or missing gradient")
                        torch.cuda.synchronize(device)
                        tested = True
                    except Exception as exc:
                        error = (type(exc).__name__ + ": " + str(exc))[:300]
                    r["devices"].append({
                        "name": str(props.name)[:160],
                        "backend": "rocm" if torch.version.hip else ("cuda" if torch.version.cuda else "unknown"),
                        "memory_bytes": int(getattr(props, "total_memory", 0) or 0),
                        "execution_tested": tested,
                        "execution_error": error,
                    })
                    r["cuda_execution_tested"] = bool(r["cuda_execution_tested"] or tested)
                    if error and not r.get("cuda_execution_error"):
                        r["cuda_execution_error"] = error
                except Exception:
                    continue
    except Exception:
        pass
    try:
        import torch.distributed as dist
        r["distributed_available"] = bool(dist.is_available())
        r["gloo_available"] = bool(r["distributed_available"] and dist.is_gloo_available())
        r["nccl_available"] = bool(r["distributed_available"] and dist.is_nccl_available())
    except Exception:
        pass
except Exception as exc:
    r["pytorch_error"] = (type(exc).__name__ + ": " + str(exc))[:512]

try:
    import torch_directml
    r["directml_available"] = True
    try:
        count = min(int(torch_directml.device_count()), 16)
        for index in range(count):
            tested = False
            error = ""
            try:
                device = torch_directml.device(index)
                sample = torch.randn((8, 32), device=device, requires_grad=True)
                layer = torch.nn.Linear(32, 16).to(device)
                loss = layer(sample).square().mean()
                loss.backward()
                if sample.grad is None or not bool(torch.isfinite(sample.grad).all().item()):
                    raise RuntimeError("non-finite or missing gradient")
                tested = True
            except Exception as exc:
                error = (type(exc).__name__ + ": " + str(exc))[:300]
            r["devices"].append({
                "name": "DirectML adapter " + str(index),
                "backend": "directml",
                "memory_bytes": 0,
                "execution_tested": tested,
                "execution_error": error,
            })
            r["directml_execution_tested"] = bool(r["directml_execution_tested"] or tested)
            if error and not r.get("directml_execution_error"):
                r["directml_execution_error"] = error
    except Exception as exc:
        r["directml_execution_error"] = (type(exc).__name__ + ": " + str(exc))[:300]
except Exception:
    pass

sys.stdout.write(json.dumps(r, separators=(",", ":")))
`

// Probe only inspects already-installed runtimes. It never installs packages,
// runs training code, downloads models, or evaluates user-provided scripts.
func Probe(ctx context.Context) Result {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	result := Result{
		Status: "missing-python",
		Platform: runtime.GOOS,
		CPUTraining: "unavailable",
		GPUTraining: "unavailable",
		Notes: []string{},
		ProbedAtUTC: time.Now().UTC(),
	}

	candidates := []struct {
		name string
		args []string
	}{
		{name: "python3", args: []string{"-I", "-c", pythonProbe}},
		{name: "python", args: []string{"-I", "-c", pythonProbe}},
	}
	if runtime.GOOS == "windows" {
		candidates = []struct {
			name string
			args []string
		}{
			{name: "python.exe", args: []string{"-I", "-c", pythonProbe}},
			{name: "python", args: []string{"-I", "-c", pythonProbe}},
			{name: "py.exe", args: []string{"-3", "-I", "-c", pythonProbe}},
			{name: "py", args: []string{"-3", "-I", "-c", pythonProbe}},
		}
	}

	report, executable, err := probeCandidates(ctx, candidates, exec.LookPath, runCommand)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			result.Notes = append(result.Notes, "Python 3 was not found on PATH. No training runtime was installed.")
			return result
		}
		result.Status = "probe-error"
		result.Notes = append(result.Notes, err.Error())
		return result
	}

	result.PythonExecutable = executable
	result.PythonVersion = report.PythonVersion
	result.PyTorchVersion = report.PyTorchVersion
	result.DistributedAvailable = report.DistributedAvailable
	result.GlooAvailable = report.GlooAvailable
	result.NCCLAvailable = report.NCCLAvailable
	result.CUDAVersion = report.CUDAVersion
	result.ROCmVersion = report.ROCmVersion
	result.CUDAAvailable = report.CUDAAvailable
	result.DirectMLAvailable = report.DirectMLAvailable
	result.Devices = report.Devices

	if !report.PyTorchAvailable {
		result.Status = "python-only"
		if report.PyTorchError != "" {
			result.Notes = append(result.Notes, "PyTorch is not importable: "+report.PyTorchError)
		} else {
			result.Notes = append(result.Notes, "Python is installed, but PyTorch is not available.")
		}
		return result
	}

	result.Status = "pytorch-cpu"
	if report.DistributedAvailable && report.GlooAvailable {
		if runtime.GOOS == "windows" {
			result.CPUTraining = "experimental"
			result.Notes = append(result.Notes, "PyTorch distributed support on Windows is experimental; physical Windows worker qualification is required.")
		} else {
			result.CPUTraining = "available"
		}
		result.Status = "pytorch-distributed"
	}
	applyGPUReadiness(&result, report)
	if !report.DistributedAvailable || !report.GlooAvailable {
		result.Notes = append(result.Notes, "A CPU distributed backend (Gloo) is not available in this PyTorch build.")
	}

	return result
}

func applyGPUReadiness(result *Result, report pythonReport) {
	result.GPUExecutionTested = report.CUDAExecutionTested || report.DirectMLExecutionTested
	if report.CUDAExecutionTested {
		result.GPUExecutionBackend = "rocm"
		if report.CUDAVersion != "" {
			result.GPUExecutionBackend = "cuda"
		}
		result.Status = "pytorch-gpu"
		result.GPUTraining = "local-only"
		result.Notes = append(result.Notes, "A fixed GPU forward/backward smoke test passed. Distributed GPU execution is not qualified.")
		return
	}
	if report.DirectMLExecutionTested {
		result.GPUExecutionBackend = "directml"
		result.Status = "pytorch-gpu-local-only"
		result.GPUTraining = "local-only"
		result.Notes = append(result.Notes, "A fixed DirectML forward/backward smoke test passed. DirectML is local-only and is not treated as a distributed GPU backend.")
		return
	}
	if report.CUDAAvailable && (report.CUDAVersion != "" || report.ROCmVersion != "") {
		result.Status = "pytorch-gpu"
		result.GPUTraining = "detected-unverified"
		result.Notes = append(result.Notes, "A CUDA/ROCm runtime was detected, but the fixed forward/backward smoke test did not pass: "+report.CUDAExecutionError)
		return
	}
	if report.DirectMLAvailable {
		result.Status = "pytorch-gpu-local-only"
		result.GPUTraining = "detected-unverified"
		result.Notes = append(result.Notes, "DirectML was detected, but the fixed forward/backward smoke test did not pass: "+report.DirectMLExecutionError)
		return
	}
	result.Notes = append(result.Notes, "No usable PyTorch CUDA/ROCm or DirectML device was detected; CPU remains the only candidate.")
}

func probeCandidates(
	ctx context.Context,
	candidates []struct {
		name string
		args []string
	},
	lookup lookupFunc,
	run commandFunc,
) (pythonReport, string, error) {
	var lastErr error
	found := false
	for _, candidate := range candidates {
		executable, err := lookup(candidate.name)
		if err != nil {
			continue
		}
		found = true
		output, runErr := run(ctx, executable, candidate.args...)
		if runErr != nil {
			lastErr = fmt.Errorf("Python runtime probe failed: %w", runErr)
			if ctx.Err() != nil {
				return pythonReport{}, "", ctx.Err()
			}
			continue
		}
		if len(output) == 0 || len(output) > maxProbeOutput {
			lastErr = errors.New("Python runtime probe returned an invalid or oversized response")
			continue
		}
		var report pythonReport
		if err := json.Unmarshal(output, &report); err != nil {
			lastErr = errors.New("Python runtime probe returned invalid JSON")
			continue
		}
		if report.PythonMajor < 3 || strings.TrimSpace(report.PythonVersion) == "" {
			lastErr = errors.New("Python 3 is required for the training runtime")
			continue
		}
		return report, executable, nil
	}
	if !found {
		return pythonReport{}, "", exec.ErrNotFound
	}
	if lastErr == nil {
		lastErr = errors.New("no Python interpreter could be probed")
	}
	return pythonReport{}, "", lastErr
}

func runCommand(ctx context.Context, executable string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, executable, args...)
	var stdout boundedBuffer
	stdout.limit = maxProbeOutput
	var stderr boundedBuffer
	stderr.limit = 4096
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("Python probe command failed: %w", err)
	}
	return stdout.Bytes(), nil
}

type boundedBuffer struct {
	bytes []byte
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.limit > 0 && len(b.bytes)+len(p) > b.limit {
		return 0, errors.New("runtime probe output exceeded its limit")
	}
	b.bytes = append(b.bytes, p...)
	return len(p), nil
}

func (b *boundedBuffer) Bytes() []byte {
	return b.bytes
}
