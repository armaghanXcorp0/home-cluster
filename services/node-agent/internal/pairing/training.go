package pairing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/artifactstore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

const (
	trainingRunReady = "ready"
	trainingRunRunning = "running"
	trainingRunFailed = "failed"
	trainingRunPaused = "paused"
	trainingRunCompleted = "completed"
	maxAutoTrainingSteps = trainingcore.MaxAutomaticTrainingSteps
	maxPersistedTrainingRuns = 16
	defaultTrainingLearningRate = 0.12
	defaultTrainingGradientNorm = 1.5
)

const tinyByteTokenizerFingerprint = "homecluster-utf8-byte-tokenizer-v1"

type TrainingRun struct {
	RunID string `json:"run_id"`
	Model trainingcore.Model `json:"model"`
	Tokens []byte `json:"tokens"`
	WorldSize int `json:"world_size"`
	TargetSteps uint64 `json:"target_steps,omitempty"`
	AutoRun bool `json:"auto_run,omitempty"`
	Paused bool `json:"paused,omitempty"`
	RandomSeed int64 `json:"random_seed"`
	DatasetSHA256 string `json:"dataset_sha256"`
	TokenizerSHA256 string `json:"tokenizer_sha256"`
	NextStep uint64 `json:"next_step"`
	CompletedSteps uint64 `json:"completed_steps"`
	Status string `json:"status"`
	CurrentBatchID string `json:"current_batch_id,omitempty"`
	ModelSHA256 string `json:"model_sha256"`
	CheckpointSHA256 string `json:"checkpoint_sha256,omitempty"`
	RunnerVersion string `json:"runner_version,omitempty"`
	LastLoss float64 `json:"last_loss,omitempty"`
	LastGradientNorm float64 `json:"last_gradient_norm,omitempty"`
	LastError string `json:"last_error,omitempty"`
	CreatedAtUTC time.Time `json:"created_at_utc"`
	UpdatedAtUTC time.Time `json:"updated_at_utc"`
}

type TrainingRunSummary struct {
	RunID string `json:"run_id"`
	Status string `json:"status"`
	WorldSize int `json:"world_size"`
	TargetSteps uint64 `json:"target_steps,omitempty"`
	AutoRun bool `json:"auto_run,omitempty"`
	Paused bool `json:"paused,omitempty"`
	RandomSeed int64 `json:"random_seed"`
	NextStep uint64 `json:"next_step"`
	CompletedSteps uint64 `json:"completed_steps"`
	ModelSHA256 string `json:"model_sha256"`
	CheckpointSHA256 string `json:"checkpoint_sha256,omitempty"`
	RunnerVersion string `json:"runner_version,omitempty"`
	DatasetSHA256 string `json:"dataset_sha256"`
	LastLoss float64 `json:"last_loss,omitempty"`
	LastGradientNorm float64 `json:"last_gradient_norm,omitempty"`
	CurrentBatchID string `json:"current_batch_id,omitempty"`
	LastError string `json:"last_error,omitempty"`
	CreatedAtUTC time.Time `json:"created_at_utc"`
	UpdatedAtUTC time.Time `json:"updated_at_utc"`
}

func saveTrainingRunCheckpoint(run TrainingRun) (string, error) {
	if run.NextStep == 0 || run.CompletedSteps == 0 {
		return "", errors.New("cannot checkpoint an uncommitted training run")
	}
	runnerVersion := run.RunnerVersion
	if runnerVersion == "" {
		runnerVersion = trainingcore.LegacyTinyByteLMRunnerVersion
	}
	sampleCount := len(run.Tokens) - 1
	if runnerVersion == trainingcore.TinyByteLMRunnerVersion {
		sampleCount = trainingcore.CountBytePairSamples(run.Tokens)
	}
	samplesPerEpoch := uint64(sampleCount)
	if samplesPerEpoch == 0 || run.CompletedSteps > trainingcore.MaxDataCursor/samplesPerEpoch {
		return "", errors.New("training data cursor exceeds the supported checkpoint range")
	}
	runHash := sha256.Sum256([]byte(run.RunID))
	name := fmt.Sprintf("tiny-byte-lm-%s-step-%d.hcc", hex.EncodeToString(runHash[:8]), run.CompletedSteps)
	checkpoint := trainingcore.Checkpoint{
		FormatVersion: trainingcore.CheckpointFormatVersion,
		RunID: run.RunID,
		CommittedStep: run.CompletedSteps,
		TargetSteps: run.TargetSteps,
		Model: run.Model,
		ModelSHA256: run.ModelSHA256,
		DatasetSHA256: run.DatasetSHA256,
		TokenizerSHA256: run.TokenizerSHA256,
		RunnerVersion: runnerVersion,
		WorldSize: run.WorldSize,
		RandomSeed: run.RandomSeed,
		DataCursor: run.CompletedSteps * samplesPerEpoch,
		Optimizer: trainingcore.OptimizerState{Kind:"sgd", LearningRate:defaultTrainingLearningRate, MaxGradientNorm:defaultTrainingGradientNorm},
	}
	store, err := artifactstore.NewForCurrentUser()
	if err != nil { return "", fmt.Errorf("open local checkpoint artifact store: %w",err) }
	manifest, err := trainingcore.SaveCheckpointArtifact(store,"local",name,artifactstore.VisibilityCluster,checkpoint)
	if err != nil { return "", fmt.Errorf("save committed model checkpoint: %w",err) }
	return manifest.SHA256,nil
}

func snapshotTrainingBatchTasks(tasks map[string]workload.Task, batchID string) map[string]workload.Task {
	if batchID == "" { return nil }
	snapshot := make(map[string]workload.Task)
	for id, task := range tasks {
		if task.BatchID != batchID { continue }
		task.Payload = append(json.RawMessage(nil), task.Payload...)
		task.Result = append(json.RawMessage(nil), task.Result...)
		snapshot[id] = task
	}
	return snapshot
}

func restoreTrainingBatchTasks(tasks map[string]workload.Task, batchID string, snapshot map[string]workload.Task) {
	if batchID == "" || snapshot == nil { return }
	for id, task := range tasks {
		if task.BatchID == batchID {
			if _, exists := snapshot[id]; !exists { delete(tasks,id) }
		}
	}
	for id, task := range snapshot {
		task.Payload = append(json.RawMessage(nil), task.Payload...)
		task.Result = append(json.RawMessage(nil), task.Result...)
		tasks[id] = task
	}
}

// deleteTrainingRunCheckpoint removes an obsolete or uncommitted checkpoint
// only after the authority state has been durably saved or safely rolled back.
func deleteTrainingRunCheckpoint(sha string) {
	if sha == "" { return }
	store, err := artifactstore.NewForCurrentUser()
	if err != nil { return }
	_ = store.Delete("local",sha)
}

// RestoreTinyByteLMTrainingRunFromCheckpoint reconstructs a missing run record
// from a verified checkpoint and the exact original UTF-8 training bytes. It
// intentionally rejects a different dataset, tokenizer, runner or optimizer.
func (a *Authority) RestoreTinyByteLMTrainingRunFromCheckpoint(runID, checkpointSHA string, tokens []byte) (TrainingRunSummary, error) {
	if runID == "" || len(runID) > 128 {
		return TrainingRunSummary{}, errors.New("training run ID must contain between 1 and 128 bytes")
	}
	if len(tokens) < 2 || len(tokens) > trainingcore.MaxDatasetBytes {
		return TrainingRunSummary{}, fmt.Errorf("training text must contain between 2 and %d UTF-8 bytes", trainingcore.MaxDatasetBytes)
	}
	if len(checkpointSHA) != 64 {
		return TrainingRunSummary{}, errors.New("checkpoint SHA-256 must contain 64 lowercase hexadecimal characters")
	}
	if decoded, err := hex.DecodeString(checkpointSHA); err != nil || hex.EncodeToString(decoded) != checkpointSHA {
		return TrainingRunSummary{}, errors.New("checkpoint SHA-256 must contain 64 lowercase hexadecimal characters")
	}

	store, err := artifactstore.NewForCurrentUser()
	if err != nil {
		return TrainingRunSummary{}, fmt.Errorf("open local checkpoint store: %w", err)
	}
	checkpoint, err := trainingcore.LoadCheckpointArtifact(store, "local", checkpointSHA)
	if err != nil {
		return TrainingRunSummary{}, fmt.Errorf("verify training checkpoint: %w", err)
	}
	if checkpoint.RunID != runID {
		return TrainingRunSummary{}, errors.New("checkpoint belongs to a different training run")
	}

	originalTokens := append([]byte(nil), tokens...)
	datasetDigest := sha256.Sum256(originalTokens)
	if hex.EncodeToString(datasetDigest[:]) != checkpoint.DatasetSHA256 {
		canonicalCorpus, corpusErr := trainingcore.BuildDocumentCorpus(originalTokens)
		if corpusErr != nil {
			return TrainingRunSummary{}, errors.New("training text does not match the checkpoint dataset digest")
		}
		canonicalDigest := sha256.Sum256(canonicalCorpus)
		if hex.EncodeToString(canonicalDigest[:]) != checkpoint.DatasetSHA256 {
			return TrainingRunSummary{}, errors.New("training text does not match the checkpoint dataset digest")
		}
		tokens = canonicalCorpus
	}
	tokenizerDigest := sha256.Sum256([]byte(tinyByteTokenizerFingerprint))
	tokenizerSHA := hex.EncodeToString(tokenizerDigest[:])
	if checkpoint.TokenizerSHA256 != tokenizerSHA {
		return TrainingRunSummary{}, errors.New("checkpoint tokenizer does not match this training runtime")
	}
	if checkpoint.CommittedStep == 0 {
		return TrainingRunSummary{}, errors.New("checkpoint does not contain a committed training step")
	}
	sampleCount := len(tokens) - 1
	if checkpoint.RunnerVersion == trainingcore.TinyByteLMRunnerVersion {
		sampleCount = trainingcore.CountBytePairSamples(tokens)
	}
	samplesPerStep := uint64(sampleCount)
	if samplesPerStep == 0 || checkpoint.CommittedStep > trainingcore.MaxDataCursor/samplesPerStep ||
		checkpoint.DataCursor != checkpoint.CommittedStep*samplesPerStep {
		return TrainingRunSummary{}, errors.New("checkpoint data cursor does not match the supplied training text")
	}
	if checkpoint.WorldSize > sampleCount {
		return TrainingRunSummary{}, errors.New("checkpoint worker count exceeds the available training samples")
	}
	if checkpoint.Optimizer.Kind != "sgd" ||
		checkpoint.Optimizer.LearningRate != defaultTrainingLearningRate ||
		checkpoint.Optimizer.MaxGradientNorm != defaultTrainingGradientNorm {
		return TrainingRunSummary{}, errors.New("checkpoint optimizer settings are not supported by this training runtime")
	}

	now := a.now().UTC()
	restoredStatus := trainingRunReady
	restoredPaused := false
	if checkpoint.TargetSteps > 0 {
		if checkpoint.CommittedStep >= checkpoint.TargetSteps {
			restoredStatus = trainingRunCompleted
		} else {
			restoredStatus = trainingRunPaused
			restoredPaused = true
		}
	}
	run := TrainingRun{
		RunID: runID,
		Model: checkpoint.Model,
		RunnerVersion: checkpoint.RunnerVersion,
		Tokens: append([]byte(nil), tokens...),
		WorldSize: checkpoint.WorldSize,
		TargetSteps: checkpoint.TargetSteps,
		Paused: restoredPaused,
		RandomSeed: checkpoint.RandomSeed,
		DatasetSHA256: checkpoint.DatasetSHA256,
		TokenizerSHA256: checkpoint.TokenizerSHA256,
		NextStep: checkpoint.CommittedStep,
		CompletedSteps: checkpoint.CommittedStep,
		Status: restoredStatus,
		ModelSHA256: checkpoint.ModelSHA256,
		CheckpointSHA256: checkpointSHA,
		CreatedAtUTC: now,
		UpdatedAtUTC: now,
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.trainingRuns == nil {
		a.trainingRuns = make(map[string]TrainingRun)
	}
	if _, exists := a.trainingRuns[runID]; exists {
		return TrainingRunSummary{}, errors.New("a training run with this ID already exists; restore is only for a missing run record")
	}

	pruned := make(map[string]TrainingRun)
	if len(a.trainingRuns) >= maxPersistedTrainingRuns {
		oldest := make([]TrainingRun, 0, len(a.trainingRuns))
		for _, existing := range a.trainingRuns {
			if existing.Status != trainingRunRunning {
				oldest = append(oldest, existing)
			}
		}
		sort.Slice(oldest, func(i, j int) bool {
			return oldest[i].UpdatedAtUTC.Before(oldest[j].UpdatedAtUTC)
		})
		if len(oldest) == 0 {
			return TrainingRunSummary{}, errors.New("all persisted training-run slots are active; cannot restore another run")
		}
		pruned[oldest[0].RunID] = oldest[0]
		delete(a.trainingRuns, oldest[0].RunID)
	}

	a.trainingRuns[runID] = run
	if err := a.saveLocked(); err != nil {
		delete(a.trainingRuns, runID)
		for id, previous := range pruned {
			a.trainingRuns[id] = previous
		}
		return TrainingRunSummary{}, fmt.Errorf("persist restored training run: %w", err)
	}
	return summarizeTrainingRun(run), nil
}

func summarizeTrainingRun(run TrainingRun) TrainingRunSummary {
	return TrainingRunSummary{
		RunID: run.RunID, Status: run.Status, WorldSize: run.WorldSize,
		TargetSteps: run.TargetSteps, AutoRun: run.AutoRun, Paused: run.Paused, RandomSeed: run.RandomSeed,
		NextStep: run.NextStep, CompletedSteps: run.CompletedSteps,
		ModelSHA256: run.ModelSHA256, CheckpointSHA256: run.CheckpointSHA256, RunnerVersion: run.RunnerVersion, DatasetSHA256: run.DatasetSHA256,
		LastLoss: run.LastLoss, LastGradientNorm: run.LastGradientNorm,
		CurrentBatchID: run.CurrentBatchID, LastError: run.LastError,
		CreatedAtUTC: run.CreatedAtUTC, UpdatedAtUTC: run.UpdatedAtUTC,
	}
}

// QueueTinyByteLMTrainingStep creates (or resumes) a persistent run and queues
// the next immutable gradient batch. Repeating a request while that step is
// already running returns the existing tasks, making desktop retries safe.
func (a *Authority) QueueTinyByteLMTrainingStep(runID string, seed int64, tokens []byte, worldSize int) (TrainingRunSummary, []workload.Task, error) {
	return a.queueTinyByteLMTrainingStep(runID, seed, tokens, worldSize, 0, false)
}

// StartTinyByteLMTrainingRun queues the first global step and persists an
// automatic step target. Further steps are queued only after the previous
// global batch has been verified and committed.
func (a *Authority) StartTinyByteLMTrainingRun(runID string, seed int64, tokens []byte, worldSize int, targetSteps uint64) (TrainingRunSummary, []workload.Task, error) {
	if targetSteps < 1 || targetSteps > maxAutoTrainingSteps {
		return TrainingRunSummary{}, nil, fmt.Errorf("automatic training must target between 1 and %d global steps", maxAutoTrainingSteps)
	}
	return a.queueTinyByteLMTrainingStep(runID, seed, tokens, worldSize, targetSteps, true)
}

func (a *Authority) queueTinyByteLMTrainingStep(runID string, seed int64, tokens []byte, worldSize int, targetSteps uint64, autoRun bool) (TrainingRunSummary, []workload.Task, error) {
	if runID == "" || len(runID) > 128 {
		return TrainingRunSummary{}, nil, errors.New("training run ID must contain between 1 and 128 bytes")
	}
	if len(tokens) < 2 || len(tokens) > trainingcore.MaxDatasetBytes {
		return TrainingRunSummary{}, nil, fmt.Errorf("training text must contain between 2 and %d UTF-8 bytes", trainingcore.MaxDatasetBytes)
	}
	if worldSize < 1 || worldSize > trainingcore.MaxWorldSize {
		return TrainingRunSummary{}, nil, errors.New("worker count must be between 1 and 64")
	}
	datasetDigest := sha256.Sum256(tokens)
	datasetSHA := hex.EncodeToString(datasetDigest[:])
	tokenizerDigest := sha256.Sum256([]byte(tinyByteTokenizerFingerprint))
	tokenizerSHA := hex.EncodeToString(tokenizerDigest[:])

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.trainingRuns == nil {
		a.trainingRuns = make(map[string]TrainingRun)
	}

	run, exists := a.trainingRuns[runID]
	if exists {
		if run.RandomSeed != seed || run.WorldSize != worldSize || run.DatasetSHA256 != datasetSHA {
			return TrainingRunSummary{}, nil, errors.New("an existing run cannot change its seed, worker count or training text")
		}
		if run.AutoRun != autoRun || run.TargetSteps != targetSteps {
			return TrainingRunSummary{}, nil, errors.New("an existing run cannot change between manual and automatic training or change its target steps")
		}
		if run.Status == trainingRunPaused || run.Status == trainingRunCompleted {
			return TrainingRunSummary{}, nil, fmt.Errorf("training run is %s; use the matching resume control or create a new run", run.Status)
		}
		if run.Status == trainingRunRunning {
			existing := make([]workload.Task, 0, worldSize)
			for _, task := range a.workloadTasks {
				if task.BatchID == run.CurrentBatchID {
					task.Payload = append(json.RawMessage(nil), task.Payload...)
					task.Result = append(json.RawMessage(nil), task.Result...)
					existing = append(existing, task)
				}
			}
			if len(existing) != worldSize {
				return TrainingRunSummary{}, nil, errors.New("training run is marked active but its gradient batch is incomplete in the saved queue")
			}
			sort.Slice(existing, func(i, j int) bool { return existing[i].ID < existing[j].ID })
			return summarizeTrainingRun(run), existing, nil
		}
	} else {
		model := trainingcore.NewModel(seed)
		modelSHA, err := trainingcore.ModelDigest(model)
		if err != nil {
			return TrainingRunSummary{}, nil, err
		}
		now := a.now().UTC()
		run = TrainingRun{
			RunID: runID, Model: model, Tokens: append([]byte(nil), tokens...),
			RunnerVersion: trainingcore.TinyByteLMRunnerVersion,
			WorldSize: worldSize, TargetSteps: targetSteps, AutoRun: autoRun, RandomSeed: seed,
			DatasetSHA256: datasetSHA, TokenizerSHA256: tokenizerSHA,
			Status: trainingRunReady, ModelSHA256: modelSHA,
			CreatedAtUTC: now, UpdatedAtUTC: now,
		}
	}

	sampleCount := len(run.Tokens) - 1
	if run.RunnerVersion == trainingcore.TinyByteLMRunnerVersion {
		sampleCount = trainingcore.CountBytePairSamples(run.Tokens)
	}
	if sampleCount < 1 || worldSize > sampleCount {
		return TrainingRunSummary{}, nil, errors.New("worker shards must not exceed the number of valid adjacent-byte samples")
	}
	if worldSize > a.trainingWorkerCountLocked(a.now().UTC()) {
		return TrainingRunSummary{}, nil, fmt.Errorf("training step requests %d ranks but only %d distinct online opted-in computers are available", worldSize, a.trainingWorkerCountLocked(a.now().UTC()))
	}
	var tasks []workload.Task
	var err error
	switch run.RunnerVersion {
	case trainingcore.LegacyTinyByteLMRunnerVersion:
		// Preserve the original sequential sample order for existing persisted runs.
		tasks, err = workload.NewTinyByteLMGradientBatch(runID, run.NextStep, run.Model, run.Tokens, run.WorldSize, a.now())
	case trainingcore.TinyByteLMRunnerVersion:
		var shuffledPairs []byte
		shuffledPairs, err = trainingcore.BuildShuffledBytePairs(run.Tokens, run.RandomSeed, run.NextStep)
		if err == nil {
			tasks, err = workload.NewTinyByteLMGradientBatchFromPairs(runID, run.NextStep, run.Model, shuffledPairs, run.WorldSize, a.now())
		}
	default:
		return TrainingRunSummary{}, nil, errors.New("training run runner version is not supported")
	}
	if err != nil {
		return TrainingRunSummary{}, nil, err
	}
	active := 0
	for _, item := range a.workloadTasks {
		if item.Status == workload.StatusQueued || item.Status == workload.StatusRunning || item.Status == workload.StatusCancelRequested {
			active++
		}
	}
	if active+len(tasks) > 256 {
		return TrainingRunSummary{}, nil, errors.New("the cluster workload queue does not have enough free slots for this training step")
	}

	needed := len(a.workloadTasks) + len(tasks) - workload.MaxTaskHistory
	prunedTasks := make(map[string]workload.Task)
	if needed > 0 {
		terminal := make([]workload.Task, 0, len(a.workloadTasks))
		for _, item := range a.workloadTasks {
			if item.Status == workload.StatusCompleted || item.Status == workload.StatusFailed || item.Status == workload.StatusCancelled {
				terminal = append(terminal, item)
			}
		}
		sort.Slice(terminal, func(i, j int) bool { return terminal[i].CreatedAtUTC.Before(terminal[j].CreatedAtUTC) })
		if len(terminal) < needed {
			return TrainingRunSummary{}, nil, errors.New("workload history is full; completed training tasks cannot be pruned safely")
		}
		for _, item := range terminal[:needed] {
			prunedTasks[item.ID] = item
			delete(a.workloadTasks, item.ID)
		}
	}

	previousRun, hadPreviousRun := a.trainingRuns[runID]
	run.Status = trainingRunRunning
	run.CurrentBatchID = tasks[0].BatchID
	run.LastError = ""
	run.UpdatedAtUTC = a.now().UTC()
	a.trainingRuns[runID] = run
	for _, task := range tasks {
		a.workloadTasks[task.ID] = task
	}

	// Keep the persisted state bounded. Only non-running runs are eligible for
	// pruning, and their task records have already reached terminal states.
	prunedRuns := make(map[string]TrainingRun)
	if len(a.trainingRuns) > maxPersistedTrainingRuns {
		oldest := make([]TrainingRun, 0, len(a.trainingRuns))
		for id, old := range a.trainingRuns {
			if id != runID && old.Status != trainingRunRunning {
				oldest = append(oldest, old)
			}
		}
		sort.Slice(oldest, func(i, j int) bool { return oldest[i].UpdatedAtUTC.Before(oldest[j].UpdatedAtUTC) })
		for _, old := range oldest {
			if len(a.trainingRuns) <= maxPersistedTrainingRuns { break }
			prunedRuns[old.RunID] = old
			delete(a.trainingRuns, old.RunID)
		}
	}
	if err := a.saveLocked(); err != nil {
		for _, task := range tasks { delete(a.workloadTasks, task.ID) }
		for id, old := range prunedTasks { a.workloadTasks[id] = old }
		if hadPreviousRun { a.trainingRuns[runID] = previousRun } else { delete(a.trainingRuns, runID) }
		for id, old := range prunedRuns { a.trainingRuns[id] = old }
		return TrainingRunSummary{}, nil, fmt.Errorf("persist training run and gradient batch: %w", err)
	}
	return summarizeTrainingRun(run), tasks, nil
}

// SetControllerWorkerAvailability refreshes the controller's local OS
// enforcement capability from its worker loop. This value is runtime-only and
// is deliberately not persisted across restarts.
func (a *Authority) SetControllerWorkerAvailability(available bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.controllerWorkerAvailable = available
}

// TrainingWorkerCount reports how many distinct computers are currently
// opted in and recently seen by the controller. It is an online-membership
// estimate, not a guarantee that each host's OS worker backend is healthy.
func (a *Authority) trainingWorkerCountLocked(now time.Time) int {
	count := 0
	if a.controllerComputePolicySet && a.controllerComputePolicy.Enabled && a.controllerWorkerAvailable {
		count++
	}
	for deviceID, policy := range a.computePolicies {
		if !policy.Enabled || a.revoked[deviceID] { continue }
		if _, exists := a.members[deviceID]; !exists { continue }
		lastSeen, seen := a.lastSeen[deviceID]
		if seen && !lastSeen.After(now.Add(30*time.Second)) && now.Sub(lastSeen) <= 90*time.Second {
			count++
		}
	}
	return count
}

func (a *Authority) TrainingWorkerCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.trainingWorkerCountLocked(a.now().UTC())
}

func (a *Authority) ListTrainingRuns() []TrainingRunSummary {
	a.mu.Lock()
	defer a.mu.Unlock()
	result := make([]TrainingRunSummary, 0, len(a.trainingRuns))
	for _, run := range a.trainingRuns { result = append(result, summarizeTrainingRun(run)) }
	sort.Slice(result, func(i, j int) bool { return result[i].UpdatedAtUTC.After(result[j].UpdatedAtUTC) })
	return result
}

// failTrainingBatchLocked closes a failed global step and prevents other
// ranks from consuming compute after the model version has become invalid.
func (a *Authority) failTrainingBatchLocked(runID, batchID, reason string) {
	run, exists := a.trainingRuns[runID]
	if !exists { return }
	run.Status = trainingRunFailed
	run.AutoRun = false
	run.Paused = false
	run.LastError = reason
	if run.LastError == "" { run.LastError = "a training rank failed or was cancelled" }
	run.CurrentBatchID = ""
	run.UpdatedAtUTC = a.now().UTC()
	a.trainingRuns[runID] = run
	for id, task := range a.workloadTasks {
		if task.BatchID != batchID { continue }
		switch task.Status {
		case workload.StatusQueued:
			task.Status = workload.StatusCancelled
		case workload.StatusRunning:
			task.Status = workload.StatusCancelRequested
		default:
			continue
		}
		task.Error = "cancelled because another rank in this training step failed"
		task.UpdatedAtUTC = a.now().UTC()
		a.workloadTasks[id] = task
	}
}

// commitTrainingBatchLocked is called while Authority.mu is held. It commits
// only after exactly one controller-verified gradient from each rank exists.
func (a *Authority) commitTrainingBatchLocked(batchID string) error {
	var runID string
	for id, run := range a.trainingRuns {
		if run.CurrentBatchID == batchID { runID = id; break }
	}
	if runID == "" { return nil }
	run := a.trainingRuns[runID]
	batch := make([]workload.Task, 0, run.WorldSize)
	for _, task := range a.workloadTasks {
		if task.BatchID == batchID { batch = append(batch, task) }
	}
	if len(batch) != run.WorldSize {
		a.failTrainingBatchLocked(runID, batchID, "training batch does not contain the expected number of worker tasks")
		return nil
	}
	for _, task := range batch {
		switch task.Status {
		case workload.StatusFailed, workload.StatusCancelled:
			a.failTrainingBatchLocked(runID,batchID,task.Error)
			return nil
		case workload.StatusQueued, workload.StatusRunning, workload.StatusCancelRequested:
			return nil
		case workload.StatusCompleted:
		default:
			return errors.New("training batch contains an unknown task state")
		}
	}

	gradients := make([]trainingcore.Gradient, 0, run.WorldSize)
	for _, task := range batch {
		var payload workload.TinyByteLMGradientPayload
		if err := json.Unmarshal(task.Payload, &payload); err != nil {
			return fmt.Errorf("decode completed training task payload: %w", err)
		}
		if payload.RunID != run.RunID || payload.Step != run.NextStep || payload.WorldSize != run.WorldSize {
			return errors.New("completed gradient task does not belong to the current training step")
		}
		var result workload.TinyByteLMGradientResult
		if err := json.Unmarshal(task.Result, &result); err != nil {
			return fmt.Errorf("decode completed training gradient: %w", err)
		}
		gradients = append(gradients, result.Gradient)
	}
	aggregated, err := trainingcore.AggregateGradients(run.Model, run.RunID, run.NextStep, run.WorldSize, gradients)
	if err != nil { return fmt.Errorf("aggregate distributed gradients: %w", err) }
	gradientNorm, err := trainingcore.ApplySGD(&run.Model, aggregated, defaultTrainingLearningRate, defaultTrainingGradientNorm)
	if err != nil { return fmt.Errorf("apply global training update: %w", err) }
	modelSHA, err := trainingcore.ModelDigest(run.Model)
	if err != nil { return err }

	run.NextStep++
	run.CompletedSteps++
	run.ModelSHA256 = modelSHA
	run.LastLoss = aggregated.Loss
	run.LastGradientNorm = gradientNorm
	if a.checkpointSaver == nil { return errors.New("training checkpoint persistence is not configured") }
	checkpointSHA, err := a.checkpointSaver(run)
	if err != nil { return err }
	run.CheckpointSHA256 = checkpointSHA
	switch {
	case run.TargetSteps > 0 && run.CompletedSteps >= run.TargetSteps:
		run.Status = trainingRunCompleted
		run.AutoRun = false
		run.Paused = false
	case run.Paused:
		run.Status = trainingRunPaused
	default:
		run.Status = trainingRunReady
	}
	run.CurrentBatchID = ""
	run.LastError = ""
	run.UpdatedAtUTC = a.now().UTC()
	a.trainingRuns[runID] = run
	return nil
}

func (a *Authority) PauseTinyByteLMTrainingRun(runID string) (TrainingRunSummary, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	run, exists := a.trainingRuns[runID]
	if !exists {
		return TrainingRunSummary{}, errors.New("training run was not found")
	}
	if run.TargetSteps == 0 || run.Status == trainingRunFailed || run.Status == trainingRunCompleted {
		return TrainingRunSummary{}, errors.New("only an active automatic training run can be paused")
	}
	if run.Paused {
		return summarizeTrainingRun(run), nil
	}
	previous := run
	run.AutoRun = false
	run.Paused = true
	if run.Status == trainingRunReady {
		run.Status = trainingRunPaused
	}
	run.UpdatedAtUTC = a.now().UTC()
	a.trainingRuns[runID] = run
	if err := a.saveLocked(); err != nil {
		a.trainingRuns[runID] = previous
		return TrainingRunSummary{}, fmt.Errorf("persist training pause: %w", err)
	}
	return summarizeTrainingRun(run), nil
}

func (a *Authority) ResumeTinyByteLMTrainingRun(runID string) (TrainingRunSummary, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	run, exists := a.trainingRuns[runID]
	if !exists {
		return TrainingRunSummary{}, errors.New("training run was not found")
	}
	if run.TargetSteps == 0 || run.Status == trainingRunCompleted {
		return TrainingRunSummary{}, errors.New("only an incomplete automatic training run can be resumed")
	}
	if run.CompletedSteps >= run.TargetSteps {
		previous := run
		run.Status = trainingRunCompleted
		run.AutoRun = false
		run.Paused = false
		run.UpdatedAtUTC = a.now().UTC()
		a.trainingRuns[runID] = run
		if err := a.saveLocked(); err != nil {
			a.trainingRuns[runID] = previous
			return TrainingRunSummary{}, fmt.Errorf("persist completed training state: %w", err)
		}
		return summarizeTrainingRun(run), nil
	}
	if !run.Paused && run.AutoRun {
		return summarizeTrainingRun(run), nil
	}
	previous := run
	run.AutoRun = true
	run.Paused = false
	if run.Status == trainingRunPaused || run.Status == trainingRunFailed {
		run.Status = trainingRunReady
		run.CurrentBatchID = ""
		run.LastError = ""
	}
	run.UpdatedAtUTC = a.now().UTC()
	a.trainingRuns[runID] = run
	if err := a.saveLocked(); err != nil {
		a.trainingRuns[runID] = previous
		return TrainingRunSummary{}, fmt.Errorf("persist training resume: %w", err)
	}
	return summarizeTrainingRun(run), nil
}

// AdvanceAutoTrainingRuns is safe to call periodically from the controller
// loop. Each step is queued only when the previous step has committed and
// enough distinct opted-in computers are currently available.
func (a *Authority) AdvanceAutoTrainingRuns() error {
	a.mu.Lock()
	candidates := make([]TrainingRun, 0)
	for _, run := range a.trainingRuns {
		if run.AutoRun && !run.Paused && run.Status == trainingRunReady {
			candidates = append(candidates, run)
		}
	}
	a.mu.Unlock()

	var firstErr error
	for _, run := range candidates {
		if run.CompletedSteps >= run.TargetSteps {
			a.mu.Lock()
			current, exists := a.trainingRuns[run.RunID]
			if exists && current.AutoRun && current.Status == trainingRunReady && current.CompletedSteps >= current.TargetSteps {
				previous := current
				current.Status = trainingRunCompleted
				current.AutoRun = false
				current.UpdatedAtUTC = a.now().UTC()
				a.trainingRuns[run.RunID] = current
				if err := a.saveLocked(); err != nil {
					a.trainingRuns[run.RunID] = previous
					if firstErr == nil {
						firstErr = fmt.Errorf("persist completed automatic run %q: %w", run.RunID, err)
					}
				}
			}
			a.mu.Unlock()
			continue
		}
		if a.TrainingWorkerCount() < run.WorldSize {
			continue
		}
		if _, _, err := a.queueTinyByteLMTrainingStep(run.RunID, run.RandomSeed, run.Tokens, run.WorldSize, run.TargetSteps, true); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("queue next automatic training step for %q: %w", run.RunID, err)
			}
		}
	}
	return firstErr
}
