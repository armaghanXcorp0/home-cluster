package pairing

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

func TestDistributedTinyByteLMRunAggregatesAndCommitsOneGlobalStep(t *testing.T) {
	authority, err := NewAuthority("training-coordinator-test")
	if err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled:true, CPUWorkers:1, MemoryLimitBytes:64<<20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }

	initial, tasks, err := authority.QueueTinyByteLMTrainingStep("test-run", 37, []byte("homecluster trains a tiny model across several opted-in workers"), 3)
	if err != nil { t.Fatal(err) }
	if initial.Status != trainingRunRunning || len(tasks) != 3 { t.Fatalf("unexpected initial run: %+v, tasks=%d", initial,len(tasks)) }
	initialDigest := initial.ModelSHA256
	checkpointCalls := 0
	authority.checkpointSaver = func(run TrainingRun) (string,error) { checkpointCalls++; return strings.Repeat("a",64),nil }

	for completed:=0; completed<len(tasks); completed++ {
		claimed, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{CPUWorkers:1,MemoryLimitBytes:64<<20})
		if err != nil { t.Fatal(err) }
		if claimed == nil { t.Fatalf("expected controller to claim task %d", completed) }
		result, err := workload.Execute(context.Background(),*claimed,policy)
		if err != nil { t.Fatal(err) }
		if err := authority.CompleteControllerWorkloadTask(claimed.ID,workload.Completion{Result:result}); err != nil { t.Fatal(err) }
	}

	runs := authority.ListTrainingRuns()
	if len(runs)!=1 { t.Fatalf("got %d saved runs",len(runs)) }
	run := runs[0]
	if run.Status != trainingRunReady || run.CompletedSteps != 1 || run.NextStep != 1 {
		t.Fatalf("global optimizer step was not committed: %+v",run)
	}
	if run.ModelSHA256 == initialDigest { t.Fatal("model digest did not change after global SGD update") }
	if run.LastLoss <= 0 { t.Fatalf("training loss was not recorded: %f",run.LastLoss) }
	if checkpointCalls != 1 || run.CheckpointSHA256 != strings.Repeat("a",64) { t.Fatalf("committed step checkpoint was not persisted: calls=%d sha=%q",checkpointCalls,run.CheckpointSHA256) }

	_, nextTasks, err := authority.QueueTinyByteLMTrainingStep("test-run",37,[]byte("homecluster trains a tiny model across several opted-in workers"),3)
	if err != nil { t.Fatal(err) }
	for _, task := range nextTasks {
		var payload workload.TinyByteLMGradientPayload
		if err := jsonUnmarshal(task.Payload,&payload); err != nil { t.Fatal(err) }
		if payload.Step != 1 { t.Fatalf("next batch uses step %d, want 1",payload.Step) }
		if digest,err := trainingModelDigest(payload.Model); err != nil || digest != run.ModelSHA256 {
			t.Fatalf("next batch does not use the committed model: digest=%q err=%v",digest,err)
		}
	}
}

func TestTrainingRunStateSurvivesControllerRestart(t *testing.T) {
	authority, err := NewAuthority("training-restart-test")
	if err != nil { t.Fatal(err) }
	dir := t.TempDir()
	privateKeyPath := filepath.Join(dir,"authority.key")
	if err := os.WriteFile(privateKeyPath,authority.private,0o600); err != nil { t.Fatal(err) }
	statePath := privateKeyPath+".state.json"
	if err := authority.SetStatePath(statePath); err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }
	if _,_,err := authority.QueueTinyByteLMTrainingStep("persisted-run",7,[]byte("persistent training data"),2); err != nil { t.Fatal(err) }

	reloaded, err := LoadAuthority("training-restart-test",privateKeyPath)
	if err != nil { t.Fatal(err) }
	runs:=reloaded.ListTrainingRuns()
	if len(runs)!=1 || runs[0].RunID!="persisted-run" || runs[0].Status!=trainingRunRunning {
		t.Fatalf("training run was not restored: %+v",runs)
	}
	if len(reloaded.ListWorkloadTasks())!=2 { t.Fatal("pending gradient tasks were not restored") }
}

func TestFailedTrainingBatchCanBeRetriedWithoutAdvancingModel(t *testing.T) {
	authority, err := NewAuthority("training-retry-test")
	if err != nil { t.Fatal(err) }
	if err := authority.SetControllerComputePolicy(workload.Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20}); err != nil { t.Fatal(err) }
	initial,_,err:=authority.QueueTinyByteLMTrainingStep("retry-run",9,[]byte("retry this tiny batch safely"),2)
	if err!=nil { t.Fatal(err) }
	task,err:=authority.ClaimControllerWorkloadTask(workload.ClaimRequest{CPUWorkers:1,MemoryLimitBytes:64<<20})
	if err!=nil || task==nil { t.Fatalf("claim failed: task=%v err=%v",task,err) }
	if err:=authority.CompleteControllerWorkloadTask(task.ID,workload.Completion{Error:"simulated worker failure"}); err!=nil { t.Fatal(err) }
	failed:=authority.ListTrainingRuns()[0]
	if failed.Status!=trainingRunFailed || failed.NextStep!=0 || failed.ModelSHA256!=initial.ModelSHA256 {
		t.Fatalf("failed run advanced model state: %+v",failed)
	}
	ready,tasks,err:=authority.QueueTinyByteLMTrainingStep("retry-run",9,[]byte("retry this tiny batch safely"),2)
	if err!=nil { t.Fatal(err) }
	if ready.Status!=trainingRunRunning || len(tasks)!=2 { t.Fatalf("failed step could not be retried: %+v",ready) }
}

func jsonUnmarshal(data []byte, target any) error { return json.Unmarshal(data,target) }
func trainingModelDigest(model trainingcore.Model) (string,error) { return trainingcore.ModelDigest(model) }
