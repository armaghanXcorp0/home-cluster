package workload

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"
)

func TestTinyByteLMGradientTasksAreDeterministicallyVerified(t *testing.T) {
	tokens:=[]byte("homecluster distributed training reference")
	model:=trainingcore.NewModel(41)
	tasks,err:=NewTinyByteLMGradientBatch("run-test",3,model,tokens,4,time.Now())
	if err!=nil { t.Fatal(err) }
	if len(tasks)!=4 { t.Fatalf("got %d tasks",len(tasks)) }
	for _,task:=range tasks {
		if task.Kind!=KindTinyByteLMGradient { t.Fatalf("unexpected kind %q",task.Kind) }
		policy:=Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20}
		raw,err:=Execute(context.Background(),task,policy)
		if err!=nil { t.Fatal(err) }
		if err:=VerifyResult(task,raw); err!=nil { t.Fatal(err) }
		var result TinyByteLMGradientResult
		if err:=json.Unmarshal(raw,&result); err!=nil { t.Fatal(err) }
		if result.Gradient.Rank<0 || result.Gradient.Rank>=4 { t.Fatalf("invalid rank %d",result.Gradient.Rank) }
	}
}

func TestTinyByteLMGradientRejectsTamperedAndOversizedPayloads(t *testing.T) {
	model:=trainingcore.NewModel(1)
	tasks,err:=NewTinyByteLMGradientBatch("run-test",0,model,[]byte("abcdefghi"),2,time.Now())
	if err!=nil { t.Fatal(err) }
	raw,err:=Execute(context.Background(),tasks[0],Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20})
	if err!=nil { t.Fatal(err) }
	var result TinyByteLMGradientResult
	if err:=json.Unmarshal(raw,&result); err!=nil { t.Fatal(err) }
	result.Gradient.Loss+=1
	tampered,_:=json.Marshal(TinyByteLMGradientResult{Gradient:result.Gradient})
	if err:=VerifyResult(tasks[0],tampered); err==nil { t.Fatal("tampered gradient was accepted") }
	payload:=make([]byte,MaxPayloadBytes+1)
	if err:=ValidatePayload(KindTinyByteLMGradient,payload); err==nil { t.Fatal("oversized gradient task accepted") }
}

func TestTinyByteLMGradientBatchRejectsInvalidWorldSize(t *testing.T) {
	_,err:=NewTinyByteLMGradientBatch("run",0,trainingcore.NewModel(2),[]byte("short"),99,time.Now())
	if err==nil { t.Fatal("invalid world size accepted") }
}

func TestTinyByteLMGradientUsesConfiguredLocalCPUWorkers(t *testing.T) {
	tokens:=[]byte("parallel CPU workers compute one global rank gradient exactly enough for controller verification")
	tasks,err:=NewTinyByteLMGradientBatch("parallel-run",2,trainingcore.NewModel(77),tokens,1,time.Now())
	if err!=nil { t.Fatal(err) }
	policy:=Policy{Enabled:true,CPUWorkers:4,MemoryLimitBytes:64<<20}
	oneCPU,err:=Execute(context.Background(),tasks[0],Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20})
	if err!=nil { t.Fatal(err) }
	fourCPU,err:=Execute(context.Background(),tasks[0],policy)
	if err!=nil { t.Fatal(err) }
	if err:=VerifyResult(tasks[0],fourCPU); err!=nil { t.Fatalf("parallel result did not pass controller verification: %v",err) }
	var serial,parallel TinyByteLMGradientResult
	if err:=json.Unmarshal(oneCPU,&serial); err!=nil { t.Fatal(err) }
	if err:=json.Unmarshal(fourCPU,&parallel); err!=nil { t.Fatal(err) }
	if !gradientsEquivalent(parallel.Gradient,serial.Gradient) { t.Fatal("four-worker local gradient differs from the serial reference") }
	oneMemory,err:=EstimatedMemoryBytesForWorkers(tasks[0],1); if err!=nil { t.Fatal(err) }
	fourMemory,err:=EstimatedMemoryBytesForWorkers(tasks[0],4); if err!=nil { t.Fatal(err) }
	if fourMemory<=oneMemory { t.Fatalf("parallel memory estimate did not scale with worker count: %d <= %d",fourMemory,oneMemory) }
}


func TestTinyByteLMPackedPairBatchRunsAndVerifies(t *testing.T) {
	tokens := []byte("the packed-pair worker path must preserve samples while shuffling each epoch")
	pairs, err := trainingcore.BuildShuffledBytePairs(tokens, 29, 7)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := NewTinyByteLMGradientBatchFromPairs("packed-pair-run", 7, trainingcore.NewModel(31), pairs, 3, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 3 {
		t.Fatalf("got %d rank tasks, want 3", len(tasks))
	}
	for _, task := range tasks {
		var payload TinyByteLMGradientPayload
		if err := json.Unmarshal(task.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Pairs) == 0 || len(payload.Tokens) != 0 || len(payload.Pairs)%2 != 0 {
			t.Fatalf("rank %d did not receive a packed-pair shard: %+v", payload.Rank, payload)
		}
		result, err := Execute(context.Background(), task, Policy{Enabled: true, CPUWorkers: 4, MemoryLimitBytes: 64 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyResult(task, result); err != nil {
			t.Fatalf("rank %d failed controller verification: %v", payload.Rank, err)
		}
	}
}

func TestTinyByteLMPackedPairPayloadRejectsMalformedShards(t *testing.T) {
	tasks, err := NewTinyByteLMGradientBatchFromPairs(
		"packed-pair-invalid", 0, trainingcore.NewModel(9),
		[]byte{1, 2, 3, 4, 5, 6}, 2, time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}
	var payload TinyByteLMGradientPayload
	if err := json.Unmarshal(tasks[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload.Pairs = append(payload.Pairs, 7)
	malformed, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidatePayload(KindTinyByteLMGradient, malformed); err == nil {
		t.Fatal("odd-length packed-pair shard was accepted")
	}
}


func TestTinyByteLMPackedPairBatchSupportsOneSamplePerRank(t *testing.T) {
	pairs, err := trainingcore.BuildShuffledBytePairs([]byte("abcde"), 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := NewTinyByteLMGradientBatchFromPairs("one-pair-per-rank", 0, trainingcore.NewModel(8), pairs, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		var payload TinyByteLMGradientPayload
		if err := json.Unmarshal(task.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Pairs) != 2 {
			t.Fatalf("rank %d received %d bytes, want one two-byte sample", payload.Rank, len(payload.Pairs))
		}
		result, err := Execute(context.Background(), task, Policy{Enabled: true, CPUWorkers: 2, MemoryLimitBytes: 64 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyResult(task, result); err != nil {
			t.Fatalf("one-sample rank %d failed verification: %v", payload.Rank, err)
		}
	}
}
