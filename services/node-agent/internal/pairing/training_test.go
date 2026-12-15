package pairing

import (
	"crypto/sha256"
	"encoding/hex"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

func TestRestoreTinyByteLMTrainingRunFromVerifiedCheckpoint(t *testing.T) {
	configRoot := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", configRoot)
	case "darwin":
		t.Setenv("HOME", configRoot)
	default:
		t.Setenv("XDG_CONFIG_HOME", configRoot)
	}
	tokens := []byte("restore the exact dataset from a committed checkpoint")
	model := trainingcore.NewModel(91)
	modelSHA, err := trainingcore.ModelDigest(model)
	if err != nil {
		t.Fatal(err)
	}
	datasetDigest := sha256.Sum256(tokens)
	tokenizerDigest := sha256.Sum256([]byte(tinyByteTokenizerFingerprint))
	checkpoint := trainingcore.Checkpoint{
		FormatVersion: trainingcore.CheckpointFormatVersion,
		RunID: "recoverable-run",
		CommittedStep: 3,
		TargetSteps: 5,
		Model: model,
		ModelSHA256: modelSHA,
		DatasetSHA256: hex.EncodeToString(datasetDigest[:]),
		TokenizerSHA256: hex.EncodeToString(tokenizerDigest[:]),
		RunnerVersion: trainingcore.TinyByteLMRunnerVersion,
		WorldSize: 1,
		RandomSeed: 91,
		DataCursor: 3 * uint64(len(tokens)-1),
		Optimizer: trainingcore.OptimizerState{
			Kind: "sgd",
			LearningRate: defaultTrainingLearningRate,
			MaxGradientNorm: defaultTrainingGradientNorm,
		},
	}
	store, err := artifactstore.NewForCurrentUser()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := trainingcore.SaveCheckpointArtifact(store, "local", "restore-test.hcc", artifactstore.VisibilityCluster, checkpoint)
	if err != nil {
		t.Fatal(err)
	}

	authority, err := NewAuthority("checkpoint-restore-test")
	if err != nil {
		t.Fatal(err)
	}
	privateKeyPath := filepath.Join(t.TempDir(), "authority.key")
	if err := os.WriteFile(privateKeyPath, authority.private, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := authority.SetStatePath(privateKeyPath + ".state.json"); err != nil {
		t.Fatal(err)
	}
	restored, err := authority.RestoreTinyByteLMTrainingRunFromCheckpoint("recoverable-run", manifest.SHA256, tokens)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Status != trainingRunPaused || restored.CompletedSteps != 3 || restored.NextStep != 3 ||
		restored.TargetSteps != 5 || !restored.Paused || restored.AutoRun {
		t.Fatalf("restored automatic run must remain paused at its committed progress: %+v", restored)
	}
	if restored.ModelSHA256 != modelSHA || restored.CheckpointSHA256 != manifest.SHA256 || restored.RandomSeed != 91 {
		t.Fatalf("restored model/checkpoint digests do not match: %+v", restored)
	}

	if _, err := authority.RestoreTinyByteLMTrainingRunFromCheckpoint("recoverable-run", manifest.SHA256, []byte("different training data")); err == nil {
		t.Fatal("restore accepted a dataset that does not match the checkpoint digest")
	}
	if _, err := authority.RestoreTinyByteLMTrainingRunFromCheckpoint("recoverable-run", manifest.SHA256, tokens); err == nil {
		t.Fatal("restore overwrote an existing training run")
	}

	reloaded, err := LoadAuthority("checkpoint-restore-test", privateKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	persisted := reloaded.ListTrainingRuns()
	if len(persisted) != 1 || persisted[0].RunID != "recoverable-run" ||
		persisted[0].CompletedSteps != 3 || persisted[0].RandomSeed != 91 ||
		persisted[0].TargetSteps != 5 || !persisted[0].Paused {
		t.Fatalf("restored run did not survive controller restart with its target safely paused: %+v", persisted)
	}
	resumed, err := reloaded.ResumeTinyByteLMTrainingRun("recoverable-run")
	if err != nil || !resumed.AutoRun || resumed.Paused || resumed.Status != trainingRunReady {
		t.Fatalf("restored automatic run could not be resumed explicitly: %+v err=%v", resumed, err)
	}
}

func TestAutomaticTinyByteLMTrainingPausesResumesAndStopsAtTarget(t *testing.T) {
	authority, err := NewAuthority("automatic-training-test")
	if err != nil {
		t.Fatal(err)
	}
	authority.controllerWorkerAvailable = true
	policy := workload.Policy{Enabled: true, CPUWorkers: 1, MemoryLimitBytes: 64 << 20}
	if err := authority.SetControllerComputePolicy(policy); err != nil {
		t.Fatal(err)
	}
	privateKeyPath := filepath.Join(t.TempDir(), "authority.key")
	if err := os.WriteFile(privateKeyPath, authority.private, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := authority.SetStatePath(privateKeyPath + ".state.json"); err != nil {
		t.Fatal(err)
	}
	authority.checkpointSaver = func(run TrainingRun) (string, error) {
		return strings.Repeat("c", 64), nil
	}

	tokens := []byte("automatic training must pause resume and stop at its configured step target")
	started, tasks, err := authority.StartTinyByteLMTrainingRun("auto-run", 23, tokens, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if started.Status != trainingRunRunning || !started.AutoRun || started.TargetSteps != 3 ||
		started.RunnerVersion != trainingcore.TinyByteLMRunnerVersion || len(tasks) != 1 {
		t.Fatalf("automatic training did not start with its target persisted: %+v tasks=%d", started, len(tasks))
	}

	paused, err := authority.PauseTinyByteLMTrainingRun("auto-run")
	if err != nil {
		t.Fatal(err)
	}
	if paused.Status != trainingRunRunning || paused.AutoRun || !paused.Paused {
		t.Fatalf("pause should let the in-flight global step finish: %+v", paused)
	}
	completeControllerTrainingStep(t, authority, policy)
	paused = authority.ListTrainingRuns()[0]
	if paused.Status != trainingRunPaused || paused.CompletedSteps != 1 || !paused.Paused {
		t.Fatalf("automatic run did not pause at the next committed boundary: %+v", paused)
	}

	reloaded, err := LoadAuthority("automatic-training-test", privateKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetControllerWorkerAvailability(true)
	reloaded.checkpointSaver = authority.checkpointSaver
	persisted := reloaded.ListTrainingRuns()[0]
	if persisted.Status != trainingRunPaused || persisted.CompletedSteps != 1 ||
		persisted.TargetSteps != 3 || !persisted.Paused || persisted.AutoRun {
		t.Fatalf("paused automatic run was not durable across controller restart: %+v", persisted)
	}

	resumed, err := reloaded.ResumeTinyByteLMTrainingRun("auto-run")
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status != trainingRunReady || !resumed.AutoRun || resumed.Paused {
		t.Fatalf("resume did not re-enable automatic scheduling: %+v", resumed)
	}

	for step := uint64(2); step <= 3; step++ {
		if err := reloaded.AdvanceAutoTrainingRuns(); err != nil {
			t.Fatal(err)
		}
		running := reloaded.ListTrainingRuns()[0]
		if running.Status != trainingRunRunning || running.NextStep != step-1 {
			t.Fatalf("scheduler did not queue global step %d: %+v", step, running)
		}
		if step == 3 {
			pausing, err := reloaded.PauseTinyByteLMTrainingRun("auto-run")
			if err != nil || !pausing.Paused || pausing.Status != trainingRunRunning {
				t.Fatalf("pause on the final in-flight step was not recorded: %+v err=%v", pausing, err)
			}
		}
		completeControllerTrainingStep(t, reloaded, policy)
	}
	finished := reloaded.ListTrainingRuns()[0]
	if finished.RunnerVersion != trainingcore.TinyByteLMRunnerVersion ||
		finished.Status != trainingRunCompleted || finished.CompletedSteps != 3 ||
		finished.NextStep != 3 || finished.AutoRun || finished.Paused {
		t.Fatalf("automatic training did not stop at its configured target: %+v", finished)
	}
	if err := reloaded.AdvanceAutoTrainingRuns(); err != nil {
		t.Fatal(err)
	}
	if got := len(reloaded.ListWorkloadTasks()); got != 3 {
		t.Fatalf("scheduler queued extra work after reaching the target: got %d tasks, want 3", got)
	}
}

func TestFailedAutomaticTrainingStepCanBeExplicitlyRetried(t *testing.T) {
	authority, err := NewAuthority("automatic-training-retry-test")
	if err != nil {
		t.Fatal(err)
	}
	authority.controllerWorkerAvailable = true
	policy := workload.Policy{Enabled: true, CPUWorkers: 1, MemoryLimitBytes: 64 << 20}
	if err := authority.SetControllerComputePolicy(policy); err != nil {
		t.Fatal(err)
	}
	authority.checkpointSaver = func(run TrainingRun) (string, error) {
		return strings.Repeat("d", 64), nil
	}
	tokens := []byte("retry the same uncommitted global step after a failed worker")
	initial, tasks, err := authority.StartTinyByteLMTrainingRun("retry-auto-run", 41, tokens, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || initial.CompletedSteps != 0 ||
		initial.RunnerVersion != trainingcore.TinyByteLMRunnerVersion {
		t.Fatalf("automatic run was not initialized: %+v tasks=%d", initial, len(tasks))
	}
	failedTask, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{
		CPUWorkers: policy.CPUWorkers, MemoryLimitBytes: policy.MemoryLimitBytes,
	})
	if err != nil || failedTask == nil {
		t.Fatalf("controller could not claim initial step: task=%v err=%v", failedTask, err)
	}
	if err := authority.CompleteControllerWorkloadTask(failedTask.ID, workload.Completion{Error: "simulated worker crash"}); err != nil {
		t.Fatal(err)
	}
	failed := authority.ListTrainingRuns()[0]
	if failed.Status != trainingRunFailed || failed.CompletedSteps != 0 ||
		failed.ModelSHA256 != initial.ModelSHA256 || failed.AutoRun || failed.Paused {
		t.Fatalf("failed automatic step changed committed model or kept scheduling: %+v", failed)
	}

	retried, err := authority.ResumeTinyByteLMTrainingRun("retry-auto-run")
	if err != nil {
		t.Fatal(err)
	}
	if retried.Status != trainingRunReady || !retried.AutoRun || retried.CompletedSteps != 0 || retried.LastError != "" {
		t.Fatalf("failed run did not return to a safe retry boundary: %+v", retried)
	}
	if err := authority.AdvanceAutoTrainingRuns(); err != nil {
		t.Fatal(err)
	}
	queued := authority.ListTrainingRuns()[0]
	if queued.Status != trainingRunRunning || queued.NextStep != 0 {
		t.Fatalf("retry scheduler advanced past the uncommitted step: %+v", queued)
	}
	completeControllerTrainingStep(t, authority, policy)
	firstCommitted := authority.ListTrainingRuns()[0]
	if firstCommitted.Status != trainingRunReady || firstCommitted.CompletedSteps != 1 {
		t.Fatalf("retried step did not commit exactly once: %+v", firstCommitted)
	}
	if err := authority.AdvanceAutoTrainingRuns(); err != nil {
		t.Fatal(err)
	}
	completeControllerTrainingStep(t, authority, policy)
	finished := authority.ListTrainingRuns()[0]
	if finished.Status != trainingRunCompleted || finished.CompletedSteps != 2 {
		t.Fatalf("retried automatic run did not finish at its target: %+v", finished)
	}
}

func completeControllerTrainingStep(t *testing.T, authority *Authority, policy workload.Policy) {
	t.Helper()
	task, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{
		CPUWorkers: policy.CPUWorkers,
		MemoryLimitBytes: policy.MemoryLimitBytes,
	})
	if err != nil || task == nil {
		t.Fatalf("controller could not claim the next training step: task=%v err=%v", task, err)
	}
	result, err := workload.Execute(context.Background(), *task, policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := authority.CompleteControllerWorkloadTask(task.ID, workload.Completion{Result: result}); err != nil {
		t.Fatal(err)
	}
}

func TestTinyByteLMRunPersistsAndCommitsOneGlobalStep(t *testing.T) {
	authority, err := NewAuthority("training-coordinator-test")
	authority.controllerWorkerAvailable = true
	if err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled:true, CPUWorkers:1, MemoryLimitBytes:64<<20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }

	initial, tasks, err := authority.QueueTinyByteLMTrainingStep("test-run", 37, []byte("homecluster trains a tiny model across several opted-in workers"), 1)
	if err != nil { t.Fatal(err) }
	if initial.Status != trainingRunRunning || len(tasks) != 1 { t.Fatalf("unexpected initial run: %+v, tasks=%d", initial,len(tasks)) }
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

	_, nextTasks, err := authority.QueueTinyByteLMTrainingStep("test-run",37,[]byte("homecluster trains a tiny model across several opted-in workers"),1)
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
	authority.controllerWorkerAvailable = true
	if err != nil { t.Fatal(err) }
	dir := t.TempDir()
	privateKeyPath := filepath.Join(dir,"authority.key")
	if err := os.WriteFile(privateKeyPath,authority.private,0o600); err != nil { t.Fatal(err) }
	statePath := privateKeyPath+".state.json"
	if err := authority.SetStatePath(statePath); err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }
	if _,_,err := authority.QueueTinyByteLMTrainingStep("persisted-run",7,[]byte("persistent training data"),1); err != nil { t.Fatal(err) }

	reloaded, err := LoadAuthority("training-restart-test",privateKeyPath)
	if err != nil { t.Fatal(err) }
	runs:=reloaded.ListTrainingRuns()
	if len(runs)!=1 || runs[0].RunID!="persisted-run" || runs[0].Status!=trainingRunRunning {
		t.Fatalf("training run was not restored: %+v",runs)
	}
	if len(reloaded.ListWorkloadTasks())!=1 { t.Fatal("pending gradient task was not restored") }
}

func TestFailedTrainingBatchCanBeRetriedWithoutAdvancingModel(t *testing.T) {
	authority, err := NewAuthority("training-retry-test")
	authority.controllerWorkerAvailable = true
	if err != nil { t.Fatal(err) }
	if err := authority.SetControllerComputePolicy(workload.Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20}); err != nil { t.Fatal(err) }
	initial,_,err:=authority.QueueTinyByteLMTrainingStep("retry-run",9,[]byte("retry this tiny batch safely"),1)
	if err!=nil { t.Fatal(err) }
	task,err:=authority.ClaimControllerWorkloadTask(workload.ClaimRequest{CPUWorkers:1,MemoryLimitBytes:64<<20})
	if err!=nil || task==nil { t.Fatalf("claim failed: task=%v err=%v",task,err) }
	if err:=authority.CompleteControllerWorkloadTask(task.ID,workload.Completion{Error:"simulated worker failure"}); err!=nil { t.Fatal(err) }
	failed:=authority.ListTrainingRuns()[0]
	if failed.Status!=trainingRunFailed || failed.NextStep!=0 || failed.ModelSHA256!=initial.ModelSHA256 {
		t.Fatalf("failed run advanced model state: %+v",failed)
	}
	ready,tasks,err:=authority.QueueTinyByteLMTrainingStep("retry-run",9,[]byte("retry this tiny batch safely"),1)
	if err!=nil { t.Fatal(err) }
	if ready.Status!=trainingRunRunning || len(tasks)!=1 { t.Fatalf("failed step could not be retried: %+v",ready) }
}

func jsonUnmarshal(data []byte, target any) error { return json.Unmarshal(data,target) }
func trainingModelDigest(model trainingcore.Model) (string,error) { return trainingcore.ModelDigest(model) }


func TestEachTrainingRankIsClaimedByADistinctOnlineDevice(t *testing.T) {
	authority, err := NewAuthority("rank-per-device-test")
	authority.controllerWorkerAvailable = true
	if err != nil { t.Fatal(err) }
	policy := workload.Policy{Enabled:true,CPUWorkers:2,MemoryLimitBytes:64<<20}
	if err := authority.SetControllerComputePolicy(policy); err != nil { t.Fatal(err) }

	invitation, err := authority.CreateInvitation()
	if err != nil { t.Fatal(err) }
	publicKey, privateKey, err := GenerateDeviceIdentity()
	if err != nil { t.Fatal(err) }
	proof, err := BuildProof(invitation,"member-worker",privateKey)
	if err != nil { t.Fatal(err) }
	pending, err := authority.RequestPairing(PairingRequest{
		InvitationID:invitation.ID, ClusterID:invitation.ClusterID, Token:invitation.Token,
		DeviceID:"member-worker", DeviceName:"Second training worker",
		DevicePublicKey:publicKey, ProofSignature:proof,
	})
	if err != nil { t.Fatal(err) }
	if _, err := authority.ApprovePending(pending.RequestID); err != nil { t.Fatal(err) }
	if err := authority.SetMemberComputePolicy("member-worker",policy); err != nil { t.Fatal(err) }
	if !authority.MarkSeen("member-worker") { t.Fatal("approved member could not be marked online") }

	authority.checkpointSaver = func(TrainingRun) (string,error) { return strings.Repeat("b",64),nil }
	if got:=authority.TrainingWorkerCount(); got!=2 { t.Fatalf("online opted-in worker count = %d, want 2",got) }
	_, tasks, err := authority.QueueTinyByteLMTrainingStep("two-computers",11,[]byte("two computers train the model together"),2)
	if err!=nil { t.Fatal(err) }
	if len(tasks)!=2 { t.Fatalf("queued %d ranks, want 2",len(tasks)) }

	controllerTask, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{CPUWorkers:2,MemoryLimitBytes:64<<20})
	if err!=nil || controllerTask==nil { t.Fatalf("controller could not claim first rank: task=%v err=%v",controllerTask,err) }
	// A still-running rank also reserves this computer for its own batch.
	concurrentRepeat, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{CPUWorkers:2,MemoryLimitBytes:64<<20})
	if err!=nil { t.Fatal(err) }
	if concurrentRepeat!=nil { t.Fatalf("controller claimed a second concurrent rank: %+v",concurrentRepeat) }
	controllerResult, err := workload.Execute(context.Background(),*controllerTask,policy)
	if err!=nil { t.Fatal(err) }
	if err:=authority.CompleteControllerWorkloadTask(controllerTask.ID,workload.Completion{Result:controllerResult});err!=nil { t.Fatal(err) }

	// One computer may not take another rank from the same global step.
	repeat, err := authority.ClaimControllerWorkloadTask(workload.ClaimRequest{CPUWorkers:2,MemoryLimitBytes:64<<20})
	if err!=nil { t.Fatal(err) }
	if repeat!=nil { t.Fatalf("controller claimed multiple ranks in one step: %+v",repeat) }

	memberTask, err := authority.ClaimWorkloadTask("member-worker",workload.ClaimRequest{CPUWorkers:2,MemoryLimitBytes:64<<20})
	if err!=nil || memberTask==nil { t.Fatalf("second computer could not claim remaining rank: task=%v err=%v",memberTask,err) }
	memberResult, err := workload.Execute(context.Background(),*memberTask,policy)
	if err!=nil { t.Fatal(err) }
	if err:=authority.CompleteWorkloadTask("member-worker",memberTask.ID,workload.Completion{Result:memberResult});err!=nil { t.Fatal(err) }

	run:=authority.ListTrainingRuns()[0]
	if run.Status!=trainingRunReady || run.CompletedSteps!=1 { t.Fatalf("two-device training step did not commit: %+v",run) }
}


func TestTrainingQueueRejectsRanksWithoutReadyControllerWorker(t *testing.T) {
	authority, err := NewAuthority("training-controller-unavailable-test")
	if err != nil { t.Fatal(err) }
	authority.controllerWorkerAvailable = false
	if err := authority.SetControllerComputePolicy(workload.Policy{Enabled:true,CPUWorkers:1,MemoryLimitBytes:64<<20}); err != nil {
		t.Fatal(err)
	}
	if got:=authority.TrainingWorkerCount(); got!=0 {
		t.Fatalf("unavailable controller was counted as a worker: %d",got)
	}
	if _,_,err:=authority.QueueTinyByteLMTrainingStep("unavailable-run",1,[]byte("a training sample"),1);err==nil {
		t.Fatal("training batch was queued without an available opted-in worker")
	}
}


func TestMissingPersistedRunnerVersionLoadsAsLegacy(t *testing.T) {
	clusterID := "legacy-runner-version-test"
	authority, err := NewAuthority(clusterID)
	if err != nil {
		t.Fatal(err)
	}
	tokens := []byte("legacy run should keep the original sequential sampler")
	model := trainingcore.NewModel(44)
	modelSHA, err := trainingcore.ModelDigest(model)
	if err != nil {
		t.Fatal(err)
	}
	datasetDigest := sha256.Sum256(tokens)
	tokenizerDigest := sha256.Sum256([]byte(tinyByteTokenizerFingerprint))
	now := time.Now().UTC()
	authority.trainingRuns["legacy-run"] = TrainingRun{
		RunID: "legacy-run",
		Model: model,
		Tokens: tokens,
		WorldSize: 1,
		RandomSeed: 44,
		DatasetSHA256: hex.EncodeToString(datasetDigest[:]),
		TokenizerSHA256: hex.EncodeToString(tokenizerDigest[:]),
		Status: trainingRunReady,
		ModelSHA256: modelSHA,
		CreatedAtUTC: now,
		UpdatedAtUTC: now,
	}
	privateKeyPath := filepath.Join(t.TempDir(), "authority.key")
	if err := os.WriteFile(privateKeyPath, authority.private, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := authority.SetStatePath(privateKeyPath + ".state.json"); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadAuthority(clusterID, privateKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	runs := reloaded.ListTrainingRuns()
	if len(runs) != 1 || runs[0].RunnerVersion != trainingcore.LegacyTinyByteLMRunnerVersion {
		t.Fatalf("pre-versioned run was not pinned to the legacy sampler: %+v", runs)
	}
}
