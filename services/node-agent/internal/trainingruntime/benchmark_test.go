package trainingruntime

import (
	"context"
	"math"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestValidateBenchmarkRequest(t *testing.T) {
	tests := []struct {
		name    string
		backend string
		steps   int
		wantErr bool
	}{
		{name: "auto default", backend: "auto", steps: 3},
		{name: "cpu", backend: "cpu", steps: 1},
		{name: "gpu", backend: "gpu", steps: 20},
		{name: "case and whitespace", backend: " GPU ", steps: 2},
		{name: "unknown backend", backend: "cuda", steps: 2, wantErr: true},
		{name: "empty backend", backend: "", steps: 2, wantErr: true},
		{name: "zero steps", backend: "auto", steps: 0, wantErr: true},
		{name: "too many steps", backend: "auto", steps: 21, wantErr: true},
		{name: "negative steps", backend: "cpu", steps: -1, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateBenchmarkRequest(test.backend, test.steps)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateBenchmarkRequest(%q, %d) error = %v, wantErr %v",
					test.backend, test.steps, err, test.wantErr)
			}
		})
	}
}

func TestBenchmarkPythonProgramIsFixedAndBounded(t *testing.T) {
	for _, required := range []string{
		"class TinyTransformer",
		"class DecoderBlock",
		"MultiheadAttention",
		"loss.backward()",
		"optimizer.step()",
		"steps > 20",
		"requested == \"gpu\"",
	} {
		if !strings.Contains(transformerBenchmark, required) {
			t.Fatalf("fixed benchmark is missing %q", required)
		}
	}
	for _, forbidden := range []string{
		"exec(",
		"eval(",
		"pickle.load",
		"torch.load",
		"requests.get",
		"urllib.request",
	} {
		if strings.Contains(transformerBenchmark, forbidden) {
			t.Fatalf("fixed benchmark unexpectedly contains %q", forbidden)
		}
	}
}

func TestFiniteRejectsNaNAndInfinity(t *testing.T) {
	if !finite(0) || !finite(1.25) {
		t.Fatal("finite values were rejected")
	}
	if finite(math.NaN()) || finite(math.Inf(1)) || finite(math.Inf(-1)) {
		t.Fatal("non-finite values were accepted")
	}
}


func TestEmbeddedPythonProgramsHaveValidSyntax(t *testing.T) {
	interpreter := ""
	for _, candidate := range []string{"python3", "python"} {
		if path, err := exec.LookPath(candidate); err == nil {
			interpreter = path
			break
		}
	}
	if interpreter == "" {
		t.Skip("Python is not installed on this test runner; syntax check skipped")
	}

	for name, program := range map[string]string{
		"GPU runtime probe": pythonProbe,
		"Transformer benchmark": transformerBenchmark,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, interpreter, "-I", "-c", "import ast,sys; ast.parse(sys.stdin.read())")
			command.Stdin = strings.NewReader(program)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("embedded Python program does not parse: %v: %s", err, strings.TrimSpace(string(output)))
			}
		})
	}
}


func TestFixedTransformerCPUTrainingBenchmark(t *testing.T) {
	interpreter := ""
	for _, candidate := range []string{"python3", "python"} {
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		check := exec.Command(path, "-I", "-c", "import torch")
		if check.Run() == nil {
			interpreter = path
			break
		}
	}
	if interpreter == "" {
		t.Skip("PyTorch is not installed on this test runner")
	}

	ctx, cancel := context.WithTimeout(context.Background(), transformerBenchmarkTimeout+5*time.Second)
	defer cancel()
	result, err := Benchmark(ctx, "cpu", 1)
	if err != nil {
		t.Fatalf("fixed CPU Transformer benchmark failed: %v", err)
	}
	if result.Status != "passed" || result.Backend != "cpu" ||
		result.Steps != 1 || result.ParameterCount <= 0 ||
		result.StepsPerSecond <= 0 || result.TokensPerSecond <= 0 ||
		!finite(result.FinalLoss) {
		t.Fatalf("fixed CPU Transformer benchmark returned incomplete result: %+v", result)
	}
}


func TestDecodeBenchmarkReportRequiresExactlyOneJSONObject(t *testing.T) {
	valid := `{"status":"unavailable","steps":3,"note":"PyTorch is not installed"}`
	if _, err := decodeBenchmarkReport([]byte(valid)); err != nil {
		t.Fatalf("valid benchmark response rejected: %v", err)
	}
	for _, raw := range []string{
		`{"status":"passed","steps":3} {}`,
		`{"status":"unavailable","steps":3} trailing`,
		`{"status":"unavailable","steps":3,"unexpected":true}`,
		`not-json`,
	} {
		if _, err := decodeBenchmarkReport([]byte(raw)); err == nil {
			t.Fatalf("invalid or trailing benchmark response accepted: %s", raw)
		}
	}
}
