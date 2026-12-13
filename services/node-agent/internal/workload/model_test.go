package workload

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestNewTaskRejectsUnknownKinds(t *testing.T) {
	if _, err := NewTask("shell", json.RawMessage(`{"command":"whoami"}`), time.Now()); err == nil {
		t.Fatal("expected arbitrary task kind to be rejected")
	}
}

func TestValidatePayloadBoundsMatrixSizeAndSeed(t *testing.T) {
	cases := []struct {
		name string
		data string
		ok   bool
	}{
		{"small", `{"size":8,"seed":1}`, true},
		{"large", `{"size":129,"seed":1}`, false},
		{"bad-seed", `{"size":8,"seed":1000000001}`, false},
		{"missing", `{"size":8}`, true},
		{"unknown-field", `{"size":8,"seed":1,"command":"echo bad"}`, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := ValidatePayload(KindMatrixMultiply, json.RawMessage(test.data))
			if (err == nil) != test.ok {
				t.Fatalf("ValidatePayload() error = %v, expected success %v", err, test.ok)
			}
		})
	}
}

func TestExecuteIsDeterministicAndBudgeted(t *testing.T) {
	payload := json.RawMessage(`{"size":16,"seed":42}`)
	task, err := NewTask(KindMatrixMultiply, payload, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	memory, err := EstimatedMemoryBytes(task)
	if err != nil {
		t.Fatal(err)
	}
	policy := Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: memory}
	first, err := Execute(context.Background(), task, policy)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Execute(context.Background(), task, policy)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("expected deterministic output, got %s and %s", first, second)
	}
	if _, err := Execute(context.Background(), task, Policy{Enabled: true, CPUWorkers: 1, MemoryLimitBytes: 1 << 20}); err == nil {
		t.Fatal("expected task exceeding memory budget to be rejected")
	}
}

func TestVerifyResultChecksWorkerDigest(t *testing.T) {
	task, err := NewTask(KindMatrixMultiply, json.RawMessage(`{"size":8,"seed":7}`), time.Now())
	if err != nil { t.Fatal(err) }
	policy := Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 16 << 20}
	result, err := Execute(context.Background(), task, policy)
	if err != nil { t.Fatal(err) }
	if err := VerifyResult(task, result); err != nil {
		t.Fatalf("VerifyResult() rejected a valid result: %v", err)
	}
	var tampered MatrixMultiplyResult
	if err := json.Unmarshal(result, &tampered); err != nil { t.Fatal(err) }
	tampered.SHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	raw, _ := json.Marshal(tampered)
	if err := VerifyResult(task, raw); err == nil {
		t.Fatal("controller verifier accepted a tampered result digest")
	}
}

func TestExecuteRequiresOptIn(t *testing.T) {
	task, err := NewTask(KindMatrixMultiply, json.RawMessage(`{"size":8,"seed":5}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Execute(context.Background(), task, DefaultPolicy()); err == nil {
		t.Fatal("expected disabled policy to reject execution")
	}
}

func TestExecuteHonorsCancellation(t *testing.T) {
	task, err := NewTask(KindMatrixMultiply, json.RawMessage(`{"size":128,"seed":123}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	policy := Policy{Enabled: true, CPUWorkers: 4, MemoryLimitBytes: 32 << 20}
	if _, err := Execute(ctx, task, policy); err == nil {
		t.Fatal("expected cancelled context to stop task")
	}
}

func TestMatrixBatchExecutesAndCombinesAcrossRowShards(t *testing.T) {
	tasks, err := NewMatrixBatch(24, 123, time.Now())
	if err != nil { t.Fatal(err) }
	if len(tasks) != 3 { t.Fatalf("expected three shards, got %d", len(tasks)) }
	workerPolicy := Policy{Enabled: true, CPUWorkers: 4, MemoryLimitBytes: 64 << 20}
	for i := range tasks {
		result, err := Execute(context.Background(), tasks[i], workerPolicy)
		if err != nil { t.Fatalf("execute shard %d: %v", i, err) }
		if err := VerifyResult(tasks[i], result); err != nil { t.Fatalf("verify shard %d: %v", i, err) }
		tasks[i].Status = StatusCompleted
		tasks[i].Result = result
	}
	summary := SummarizeMatrixBatches(tasks)
	if len(summary) != 1 || summary[0].Status != StatusCompleted {
		t.Fatalf("unexpected matrix batch summary: %+v", summary)
	}
	fullPayload, _ := json.Marshal(MatrixMultiplyPayload{Size: 24, Seed: 123})
	fullTask, err := NewTask(KindMatrixMultiply, fullPayload, time.Now())
	if err != nil { t.Fatal(err) }
	fullOutput, err := Execute(context.Background(), fullTask, workerPolicy)
	if err != nil { t.Fatal(err) }
	var fullResult MatrixMultiplyResult
	if err := json.Unmarshal(fullOutput, &fullResult); err != nil { t.Fatal(err) }
	if summary[0].AggregateSHA256 != fullResult.SHA256 {
		t.Fatalf("combined digest %s does not equal full matrix digest %s", summary[0].AggregateSHA256, fullResult.SHA256)
	}
	if summary[0].Operations != fullResult.Operations {
		t.Fatalf("combined operations %d does not equal full matrix operations %d", summary[0].Operations, fullResult.Operations)
	}
}

func TestMatrixBatchSummaryRejectsMissingRowCoverage(t *testing.T) {
	tasks, err := NewMatrixBatch(24, 5, time.Now())
	if err != nil { t.Fatal(err) }
	for i := range tasks {
		if i == 1 { tasks[i].Status = StatusCancelled; continue }
		result, err := Execute(context.Background(), tasks[i], Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 64 << 20})
		if err != nil { t.Fatal(err) }
		tasks[i].Status = StatusCompleted
		tasks[i].Result = result
	}
	summary := SummarizeMatrixBatches(tasks)
	if len(summary) != 1 || summary[0].Status != StatusCancelled || summary[0].AggregateSHA256 != "" {
		t.Fatalf("incomplete batch must not produce an aggregate digest: %+v", summary)
	}
}

