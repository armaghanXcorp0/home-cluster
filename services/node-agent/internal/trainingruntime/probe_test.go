package trainingruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestProbeCandidatesSkipsPythonTwoAndUsesPythonThree(t *testing.T) {
	type candidate struct {
		name string
		args []string
	}
	candidates := []candidate{
		{name: "python", args: []string{"-I", "-c", pythonProbe}},
		{name: "py", args: []string{"-3", "-I", "-c", pythonProbe}},
	}
	lookup := func(name string) (string, error) { return name, nil }
	run := func(_ context.Context, executable string, _ ...string) ([]byte, error) {
		report := pythonReport{PythonMajor: 3, PythonVersion: "3.12.1"}
		if executable == "python" {
			report.PythonMajor = 2
			report.PythonVersion = "2.7.18"
		}
		return json.Marshal(report)
	}
	anonymous := []struct {
		name string
		args []string
	}{
		{name: candidates[0].name, args: candidates[0].args},
		{name: candidates[1].name, args: candidates[1].args},
	}
	report, executable, err := probeCandidates(context.Background(), anonymous, lookup, run)
	if err != nil {
		t.Fatal(err)
	}
	if executable != "py" || report.PythonMajor != 3 || report.PythonVersion != "3.12.1" {
		t.Fatalf("selected interpreter = %q, report = %+v", executable, report)
	}
}

func TestProbeCandidatesParsesPyTorchAndGloo(t *testing.T) {
	want := pythonReport{
		PythonMajor: 3, PythonVersion: "3.12.2",
		PyTorchAvailable: true, PyTorchVersion: "2.15.0",
		DistributedAvailable: true, GlooAvailable: true,
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	report, executable, err := probeCandidates(
		context.Background(),
		[]struct {
			name string
			args []string
		}{{name: "python3", args: []string{"-I", "-c", pythonProbe}}},
		func(string) (string, error) { return "/opt/homecluster/python", nil },
		func(context.Context, string, ...string) ([]byte, error) { return raw, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	if executable != "/opt/homecluster/python" || !report.PyTorchAvailable ||
		!report.DistributedAvailable || !report.GlooAvailable {
		t.Fatalf("unexpected runtime report: executable=%q report=%+v", executable, report)
	}
}

func TestProbeCandidatesRejectsInvalidOrOversizedOutput(t *testing.T) {
	tests := []struct {
		name string
		out []byte
	}{
		{name: "invalid JSON", out: []byte("not json")},
		{name: "empty output", out: nil},
		{name: "oversized output", out: []byte(strings.Repeat("x", maxProbeOutput+1))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := probeCandidates(
				context.Background(),
				[]struct {
					name string
					args []string
				}{{name: "python3", args: nil}},
				func(string) (string, error) { return "python3", nil },
				func(context.Context, string, ...string) ([]byte, error) { return test.out, nil },
			)
			if err == nil {
				t.Fatal("invalid probe output was accepted")
			}
		})
	}
}

func TestProbeCandidatesReportsMissingInterpreter(t *testing.T) {
	_, _, err := probeCandidates(
		context.Background(),
		[]struct {
			name string
			args []string
		}{{name: "python3", args: nil}},
		func(string) (string, error) { return "", errors.New("missing") },
		func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
	)
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing Python interpreter error = %v", err)
	}
}


func TestApplyGPUReadinessRequiresSuccessfulForwardBackward(t *testing.T) {
	tests := []struct {
		name string
		report pythonReport
		wantState string
		wantBackend string
		wantTested bool
	}{
		{
			name: "CUDA smoke test passed",
			report: pythonReport{CUDAAvailable: true, CUDAVersion: "12.4", CUDAExecutionTested: true},
			wantState: "local-only", wantBackend: "cuda", wantTested: true,
		},
		{
			name: "ROCm smoke test passed",
			report: pythonReport{CUDAAvailable: true, ROCmVersion: "7.2", CUDAExecutionTested: true},
			wantState: "local-only", wantBackend: "rocm", wantTested: true,
		},
		{
			name: "DirectML passes after CUDA fails",
			report: pythonReport{CUDAAvailable: true, CUDAVersion: "12.4", CUDAExecutionError: "unsupported op", DirectMLAvailable: true, DirectMLExecutionTested: true},
			wantState: "local-only", wantBackend: "directml", wantTested: true,
		},
		{
			name: "runtime detected but operation failed",
			report: pythonReport{CUDAAvailable: true, CUDAVersion: "12.4", CUDAExecutionError: "kernel launch failed"},
			wantState: "detected-unverified", wantBackend: "", wantTested: false,
		},
		{
			name: "no GPU runtime",
			report: pythonReport{},
			wantState: "unavailable", wantBackend: "", wantTested: false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := Result{GPUTraining: "unavailable", Notes: []string{}}
			applyGPUReadiness(&got, test.report)
			if got.GPUTraining != test.wantState ||
				got.GPUExecutionBackend != test.wantBackend ||
				got.GPUExecutionTested != test.wantTested {
				t.Fatalf("unexpected readiness result: %+v", got)
			}
		})
	}
}

func TestPythonProbeIncludesRealDeviceOperation(t *testing.T) {
	for _, required := range []string{
		"sample = torch.randn((8, 32), device=device, requires_grad=True)",
		"loss.backward()",
		"torch.cuda.synchronize(device)",
		"directml_execution_tested",
		"execution_tested",
	} {
		if !strings.Contains(pythonProbe, required) {
			t.Fatalf("runtime probe is missing %q", required)
		}
	}
}
