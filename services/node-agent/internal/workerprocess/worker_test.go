package workerprocess

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

func TestRunChildExecutesOnlyTheAllowListedWorkload(t *testing.T) {
	payload, err := json.Marshal(workload.MatrixMultiplyPayload{Size: 8, Seed: 42})
	if err != nil { t.Fatal(err) }
	task, err := workload.NewTask(workload.KindMatrixMultiply, payload, time.Now())
	if err != nil { t.Fatal(err) }
	input, err := json.Marshal(request{
		Task: task,
		Policy: workload.Policy{Enabled: true, CPUWorkers: 1, MemoryLimitBytes: 64 << 20},
	})
	if err != nil { t.Fatal(err) }
	var output bytes.Buffer
	if err := RunChild(bytes.NewReader(input), &output); err != nil { t.Fatal(err) }
	var decoded response
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil { t.Fatal(err) }
	if decoded.Error != "" || len(decoded.Result) == 0 {
		t.Fatalf("worker child did not return a result: %+v", decoded)
	}
	if err := workload.VerifyResult(task, decoded.Result); err != nil {
		t.Fatalf("worker child result failed deterministic verification: %v", err)
	}
}

func TestRunChildRejectsUnknownRequestFields(t *testing.T) {
	var output bytes.Buffer
	err := RunChild(strings.NewReader(`{"task":{},"policy":{},"shell":"true"}`), &output)
	if err == nil { t.Fatal("unknown fields must be rejected") }
}

func TestRunChildRejectsOversizedRequest(t *testing.T) {
	var output bytes.Buffer
	err := RunChild(strings.NewReader(strings.Repeat("x", maxWorkerRequestBytes+1)), &output)
	if err == nil { t.Fatal("oversized input must be rejected") }
}

func TestExecuteRejectsDisabledPolicyBeforeStartingAProcess(t *testing.T) {
	payload, err := json.Marshal(workload.MatrixMultiplyPayload{Size: 8, Seed: 1})
	if err != nil { t.Fatal(err) }
	task, err := workload.NewTask(workload.KindMatrixMultiply, payload, time.Now())
	if err != nil { t.Fatal(err) }
	_, err = Execute(t.Context(), task, workload.DefaultPolicy())
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled policy should be rejected before process launch, got %v", err)
	}
}
