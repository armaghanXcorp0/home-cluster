package trainingruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	maxTransformerBenchmarkSteps = 20
	transformerBenchmarkTimeout = 45 * time.Second
)

// BenchmarkResult describes one bounded, synthetic-data Transformer training
// smoke test on this computer. It is deliberately not a model-training run:
// no user corpus is read and no model/checkpoint is created.
type BenchmarkResult struct {
	Status             string  `json:"status"`
	RequestedBackend   string  `json:"requested_backend"`
	Backend            string  `json:"backend,omitempty"`
	DeviceName         string  `json:"device_name,omitempty"`
	PyTorchVersion     string  `json:"pytorch_version,omitempty"`
	Steps              int     `json:"steps"`
	BatchSize          int     `json:"batch_size"`
	SequenceLength     int     `json:"sequence_length"`
	ParameterCount     int64   `json:"parameter_count,omitempty"`
	ElapsedMillis      int64   `json:"elapsed_millis,omitempty"`
	MillisecondsPerStep float64 `json:"milliseconds_per_step,omitempty"`
	StepsPerSecond     float64 `json:"steps_per_second,omitempty"`
	TokensPerSecond    float64 `json:"tokens_per_second,omitempty"`
	FinalLoss          float64 `json:"final_loss,omitempty"`
	PeakMemoryBytes    uint64  `json:"peak_memory_bytes,omitempty"`
	Note               string  `json:"note,omitempty"`
}

type benchmarkReport struct {
	Status              string  `json:"status"`
	Backend             string  `json:"backend,omitempty"`
	DeviceName          string  `json:"device_name,omitempty"`
	PyTorchVersion      string  `json:"pytorch_version,omitempty"`
	Steps               int     `json:"steps"`
	BatchSize           int     `json:"batch_size"`
	SequenceLength      int     `json:"sequence_length"`
	ParameterCount      int64   `json:"parameter_count,omitempty"`
	ElapsedMillis       int64   `json:"elapsed_millis,omitempty"`
	MillisecondsPerStep float64 `json:"milliseconds_per_step,omitempty"`
	StepsPerSecond      float64 `json:"steps_per_second,omitempty"`
	TokensPerSecond     float64 `json:"tokens_per_second,omitempty"`
	FinalLoss           float64 `json:"final_loss,omitempty"`
	PeakMemoryBytes     uint64  `json:"peak_memory_bytes,omitempty"`
	Note                string  `json:"note,omitempty"`
}

// transformerBenchmark is a fixed, bounded program. It never loads arbitrary
// Python files, user code, serialized Python objects, or data from the network.
const transformerBenchmark = `import json, math, os, platform, sys, time

requested = sys.argv[1] if len(sys.argv) > 1 else "auto"
try:
    steps = int(sys.argv[2]) if len(sys.argv) > 2 else 3
except Exception:
    steps = 0

def emit(value):
    sys.stdout.write(json.dumps(value, separators=(",", ":")))

if requested not in ("auto", "cpu", "gpu") or steps < 1 or steps > 20:
    emit({"status": "failed", "note": "Invalid benchmark request."})
    raise SystemExit(0)

try:
    import torch
    from torch import nn
    import torch.nn.functional as F
except Exception as exc:
    emit({"status": "unavailable", "note": "PyTorch is not importable: " + (type(exc).__name__ + ": " + str(exc))[:350]})
    raise SystemExit(0)

BATCH = 4
SEQ = 24
WIDTH = 32
LAYERS = 2
HEADS = 4
VOCAB = 256

def choose_device():
    if requested == "cpu":
        return torch.device("cpu"), "cpu", platform.processor() or platform.machine(), ""
    if torch.cuda.is_available():
        backend = "rocm" if getattr(torch.version, "hip", None) else "cuda"
        name = str(torch.cuda.get_device_name(0))[:160]
        return torch.device("cuda:0"), backend, name, ""
    try:
        import torch_directml
        if int(torch_directml.device_count()) > 0:
            return torch_directml.device(0), "directml", "DirectML adapter 0", ""
    except Exception:
        pass
    if requested == "gpu":
        return None, "", "", "No executable CUDA/ROCm or DirectML device is available in this Python environment."
    return torch.device("cpu"), "cpu", platform.processor() or platform.machine(), "No supported local GPU backend was ready; benchmark fell back to CPU."

class DecoderBlock(nn.Module):
    def __init__(self):
        super().__init__()
        self.norm1 = nn.LayerNorm(WIDTH)
        self.attention = nn.MultiheadAttention(WIDTH, HEADS, dropout=0.0, batch_first=True)
        self.norm2 = nn.LayerNorm(WIDTH)
        self.feed_forward = nn.Sequential(
            nn.Linear(WIDTH, WIDTH * 2),
            nn.GELU(),
            nn.Linear(WIDTH * 2, WIDTH),
        )

    def forward(self, x, causal_mask):
        normalized = self.norm1(x)
        attended, _ = self.attention(normalized, normalized, normalized, attn_mask=causal_mask, need_weights=False)
        x = x + attended
        return x + self.feed_forward(self.norm2(x))

class TinyTransformer(nn.Module):
    def __init__(self):
        super().__init__()
        self.token_embedding = nn.Embedding(VOCAB, WIDTH)
        self.position_embedding = nn.Embedding(SEQ, WIDTH)
        self.blocks = nn.ModuleList([DecoderBlock() for _ in range(LAYERS)])
        self.final_norm = nn.LayerNorm(WIDTH)
        self.language_head = nn.Linear(WIDTH, VOCAB, bias=False)

    def forward(self, tokens, causal_mask):
        positions = torch.arange(tokens.shape[1], device=tokens.device)
        x = self.token_embedding(tokens) + self.position_embedding(positions).unsqueeze(0)
        for block in self.blocks:
            x = block(x, causal_mask)
        return self.language_head(self.final_norm(x))

def synchronize(device, backend):
    if backend in ("cuda", "rocm"):
        torch.cuda.synchronize(device)

def train_benchmark(device, backend, device_name, note):
    if backend == "cpu":
        torch.set_num_threads(max(1, min(2, int(os.cpu_count() or 1))))
    torch.manual_seed(271828)
    model = TinyTransformer().to(device)
    optimizer = torch.optim.SGD(model.parameters(), lr=0.025)
    generator = torch.Generator(device="cpu").manual_seed(314159)
    inputs = torch.randint(0, VOCAB, (BATCH, SEQ), generator=generator).to(device)
    targets = torch.randint(0, VOCAB, (BATCH, SEQ), generator=generator).to(device)
    causal_mask = torch.triu(
        torch.ones((SEQ, SEQ), dtype=torch.bool, device=device), diagonal=1
    )
    parameter_count = sum(parameter.numel() for parameter in model.parameters())

    def step():
        optimizer.zero_grad(set_to_none=True)
        logits = model(inputs, causal_mask)
        loss = F.cross_entropy(logits.reshape(-1, VOCAB), targets.reshape(-1))
        loss.backward()
        optimizer.step()
        return loss

    # One warm-up pass validates forward, backward and optimizer operations
    # before recording timings.
    loss = step()
    synchronize(device, backend)
    started = time.perf_counter()
    for _ in range(steps):
        loss = step()
    # Move the loss to CPU before stopping the timer so asynchronous
    # DirectML device work is included in the measurement.
    final_loss = float(loss.detach().cpu().item())
    synchronize(device, backend)
    elapsed = max(time.perf_counter() - started, 1e-9)
    elapsed_ms = max(1, int(elapsed * 1000))
    steps_per_second = float(steps) / elapsed
    result = {
        "status": "passed",
        "backend": backend,
        "device_name": device_name,
        "pytorch_version": str(torch.__version__)[:80],
        "steps": steps,
        "batch_size": BATCH,
        "sequence_length": SEQ,
        "parameter_count": int(parameter_count),
        "elapsed_millis": elapsed_ms,
        "milliseconds_per_step": (elapsed * 1000.0) / steps,
        "steps_per_second": steps_per_second,
        "tokens_per_second": steps_per_second * BATCH * SEQ,
        "final_loss": final_loss,
        "note": note,
    }
    if backend in ("cuda", "rocm"):
        try:
            result["peak_memory_bytes"] = int(torch.cuda.max_memory_allocated(device))
        except Exception:
            pass
    return result

device, backend, device_name, note = choose_device()
if device is None:
    emit({
        "status": "unavailable",
        "steps": steps,
        "note": note,
    })
    raise SystemExit(0)

try:
    emit(train_benchmark(device, backend, device_name, note))
except Exception as exc:
    message = (type(exc).__name__ + ": " + str(exc))[:450]
    if requested == "auto" and backend != "cpu":
        try:
            torch.set_num_threads(max(1, min(2, int(os.cpu_count() or 1))))
            emit(train_benchmark(torch.device("cpu"), "cpu", platform.processor() or platform.machine(),
                                 "GPU training smoke test failed (" + message + "); automatically fell back to CPU."))
        except Exception as cpu_exc:
            emit({"status": "failed", "backend": "cpu", "steps": steps,
                  "note": ("GPU failed: " + message + "; CPU fallback failed: " +
                           (type(cpu_exc).__name__ + ": " + str(cpu_exc))[:250])[:450]})
    else:
        emit({"status": "failed", "backend": backend, "steps": steps, "note": message})
`

// Benchmark executes only the embedded fixed Transformer. Backend selection
// and iteration count are validated before launching the isolated interpreter.
func Benchmark(ctx context.Context, backend string, steps int) (BenchmarkResult, error) {
	backend = strings.ToLower(strings.TrimSpace(backend))
	if err := ValidateBenchmarkRequest(backend, steps); err != nil {
		return BenchmarkResult{}, err
	}
	backend = strings.ToLower(strings.TrimSpace(backend))

	ctx, cancel := context.WithTimeout(ctx, transformerBenchmarkTimeout)
	defer cancel()

	candidates := []struct {
		name string
		args []string
	}{
		{name: "python3", args: []string{"-I", "-c", transformerBenchmark, backend, strconv.Itoa(steps)}},
		{name: "python", args: []string{"-I", "-c", transformerBenchmark, backend, strconv.Itoa(steps)}},
	}
	if runtime.GOOS == "windows" {
		candidates = []struct {
			name string
			args []string
		}{
			{name: "python.exe", args: []string{"-I", "-c", transformerBenchmark, backend, strconv.Itoa(steps)}},
			{name: "python", args: []string{"-I", "-c", transformerBenchmark, backend, strconv.Itoa(steps)}},
			{name: "py.exe", args: []string{"-3", "-I", "-c", transformerBenchmark, backend, strconv.Itoa(steps)}},
			{name: "py", args: []string{"-3", "-I", "-c", transformerBenchmark, backend, strconv.Itoa(steps)}},
		}
	}

	var lastErr error
	found := false
	for _, candidate := range candidates {
		executable, err := exec.LookPath(candidate.name)
		if err != nil {
			continue
		}
		found = true
		output, runErr := runCommand(ctx, executable, candidate.args...)
		if runErr != nil {
			lastErr = runErr
			if ctx.Err() != nil {
				return BenchmarkResult{}, ctx.Err()
			}
			continue
		}
		report, decodeErr := decodeBenchmarkReport(output)
		if decodeErr != nil {
			lastErr = decodeErr
			continue
		}
		if report.Status != "passed" && report.Status != "unavailable" && report.Status != "failed" {
			lastErr = errors.New("Transformer benchmark returned an unknown status")
			continue
		}
		if report.Status == "passed" {
			if report.Steps != steps || report.BatchSize != 4 || report.SequenceLength != 24 ||
				report.ParameterCount <= 0 || report.ElapsedMillis <= 0 ||
				!finite(report.MillisecondsPerStep) || !finite(report.StepsPerSecond) ||
				!finite(report.TokensPerSecond) || !finite(report.FinalLoss) ||
				report.MillisecondsPerStep <= 0 || report.StepsPerSecond <= 0 ||
				report.TokensPerSecond <= 0 || report.FinalLoss < 0 ||
				(report.Backend != "cpu" && report.Backend != "cuda" && report.Backend != "rocm" && report.Backend != "directml") {
				lastErr = errors.New("Transformer benchmark returned incomplete or invalid measurements")
				continue
			}
		}
		return BenchmarkResult{
			Status: report.Status,
			RequestedBackend: backend,
			Backend: report.Backend,
			DeviceName: report.DeviceName,
			PyTorchVersion: report.PyTorchVersion,
			Steps: report.Steps,
			BatchSize: report.BatchSize,
			SequenceLength: report.SequenceLength,
			ParameterCount: report.ParameterCount,
			ElapsedMillis: report.ElapsedMillis,
			MillisecondsPerStep: report.MillisecondsPerStep,
			StepsPerSecond: report.StepsPerSecond,
			TokensPerSecond: report.TokensPerSecond,
			FinalLoss: report.FinalLoss,
			PeakMemoryBytes: report.PeakMemoryBytes,
			Note: report.Note,
		}, nil
	}
	if !found {
		return BenchmarkResult{
			Status: "unavailable",
			RequestedBackend: backend,
			Steps: steps,
			Note: "Python 3 was not found on PATH. HomeCluster did not install Python or PyTorch.",
		}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no Python interpreter could run the fixed Transformer benchmark")
	}
	return BenchmarkResult{}, lastErr
}

func decodeBenchmarkReport(raw []byte) (benchmarkReport, error) {
	var report benchmarkReport
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil {
		return benchmarkReport{}, errors.New("Transformer benchmark returned invalid JSON")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return benchmarkReport{}, errors.New("Transformer benchmark must return exactly one JSON object")
	}
	return report, nil
}

func ValidateBenchmarkRequest(backend string, steps int) error {
	backend = strings.ToLower(strings.TrimSpace(backend))
	if backend != "auto" && backend != "cpu" && backend != "gpu" {
		return errors.New("benchmark backend must be auto, cpu or gpu")
	}
	if steps < 1 || steps > maxTransformerBenchmarkSteps {
		return fmt.Errorf("benchmark steps must be between 1 and %d", maxTransformerBenchmarkSteps)
	}
	return nil
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
