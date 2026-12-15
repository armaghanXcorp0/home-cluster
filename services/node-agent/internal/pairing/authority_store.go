package pairing

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/securefile"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/resources"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"
)

func NewAuthorityFromPrivateKey(clusterID string, privateKey ed25519.PrivateKey) (*Authority, error) {
	if clusterID == "" || len(clusterID) > 128 {
		return nil, errors.New("cluster ID must contain between 1 and 128 characters")
	}
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("cluster authority private key has an invalid length")
	}
	return newAuthority(clusterID, privateKey), nil
}

func LoadAuthority(clusterID, privateKeyPath string) (*Authority, error) {
	info, err := os.Lstat(privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("inspect persisted cluster authority: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("cluster authority key path is not a regular file")
	}
	if err := securefile.CheckPrivateFile(privateKeyPath, info); err != nil { return nil, err }
	privateKey, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("read persisted cluster authority: %w", err)
	}
	authority, err := NewAuthorityFromPrivateKey(clusterID, ed25519.PrivateKey(privateKey))
	if err != nil {
		return nil, err
	}
	authority.statePath = privateKeyPath + ".state.json"
	if err := authority.loadState(); err != nil {
		return nil, err
	}
	return authority, nil
}

func (a *Authority) loadState() error {
	info, err := os.Lstat(a.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil { return fmt.Errorf("inspect pairing state: %w", err) }
	if !info.Mode().IsRegular() { return errors.New("pairing state path is not a regular file") }
	if err := securefile.CheckPrivateFile(a.statePath, info); err != nil { return err }
	raw, err := os.ReadFile(a.statePath)
	if err != nil { return fmt.Errorf("read pairing state: %w", err) }
	var state persistedState
	if err := json.Unmarshal(raw, &state); err != nil { return fmt.Errorf("decode pairing state: %w", err) }
	for id, item := range state.PendingInvitations {
		hash, err := hex.DecodeString(item.TokenHash)
		if err != nil || len(hash) != 32 { return fmt.Errorf("pairing invitation %q has invalid token hash", id) }
		var tokenHash [32]byte
		copy(tokenHash[:], hash)
		if time.Now().Before(item.Expires) { a.pending[id] = pendingInvitation{tokenHash: tokenHash, expires: item.Expires} }
	}
	for id, item := range state.PendingRequests {
		hash, err := hex.DecodeString(item.TokenHash)
		if err != nil || len(hash) != 32 { return fmt.Errorf("pairing request %q has invalid token hash", id) }
		if len(item.DevicePublicKey) != ed25519.PublicKeySize { return fmt.Errorf("pairing request %q has invalid device key", id) }
		var tokenHash [32]byte
		copy(tokenHash[:], hash)
		if time.Now().Before(item.Expires) {
			a.pendingRequest[id] = pendingDeviceRequest{
				deviceID: item.DeviceID, deviceName: item.DeviceName,
				devicePublicKey: append(ed25519.PublicKey(nil), item.DevicePublicKey...),
				tokenHash: tokenHash, requestedAt: item.RequestedAt, expires: item.Expires,
			}
		}
	}
	for id, done := range state.Completed {
		hash, err := hex.DecodeString(done.TokenHash)
		if err != nil || len(hash) != 32 { return fmt.Errorf("completed pairing request %q has invalid token hash", id) }
		if time.Now().Before(done.Expires) {
			var tokenHash [32]byte
			copy(tokenHash[:], hash)
			a.completed[id] = completedRequest{tokenHash: tokenHash, status: done.Status, certificate: done.Certificate, expires: done.Expires}
		}
	}
	for id, member := range state.Members {
		if member.ClusterID != a.clusterID || member.DeviceID != id { return fmt.Errorf("membership record %q does not match this cluster", id) }
		a.members[id] = member
	}
	for id, name := range state.MemberNames {
		if _, exists := a.members[id]; !exists { continue }
		if len(name) == 0 || len(name) > MaxDeviceNameBytes { return fmt.Errorf("member %q has an invalid display name", id) }
		a.memberNames[id] = name
	}
	for id, revoked := range state.Revoked { if revoked { a.revoked[id] = true } }
	for id, snapshot := range state.ResourceSnapshots {
		if _, exists := a.members[id]; !exists || a.revoked[id] { continue }
		if err := resources.ValidateSnapshotValues(snapshot); err != nil {
			return fmt.Errorf("member %q has invalid stored resource data: %w", id, err)
		}
		a.resourceSnapshots[id] = snapshot
	}
	for id, policy := range state.ComputePolicies {
		if _, exists := a.members[id]; !exists || a.revoked[id] { continue }
		if policy.CPUWorkers < 1 || policy.CPUWorkers > 64 || policy.MemoryLimitBytes < workload.MinimumMemory {
			return fmt.Errorf("member %q has an invalid persisted compute policy", id)
		}
		a.computePolicies[id] = policy
	}
	if state.ControllerComputePolicy != nil {
		policy := *state.ControllerComputePolicy
		if policy.CPUWorkers < 1 || policy.CPUWorkers > 64 || policy.MemoryLimitBytes < workload.MinimumMemory {
			return errors.New("controller has an invalid persisted compute policy")
		}
		a.controllerComputePolicy = policy
		a.controllerComputePolicySet = true
	}
	for id, run := range state.TrainingRuns {
		if run.RunnerVersion == "" {
			// State written before runner versioning used the original sequential sampler.
			run.RunnerVersion = trainingcore.LegacyTinyByteLMRunnerVersion
		}
		if run.RunnerVersion != trainingcore.TinyByteLMRunnerVersion &&
			run.RunnerVersion != trainingcore.LegacyTinyByteLMRunnerVersion {
			return fmt.Errorf("training run %q has an unsupported runner version", id)
		}
		if id == "" || run.RunID != id || len(run.Tokens) < 2 || len(run.Tokens) > trainingcore.MaxDatasetBytes {
			return fmt.Errorf("training run %q has invalid identity or data", id)
		}
		sampleCount := len(run.Tokens) - 1
		if run.RunnerVersion == trainingcore.TinyByteLMRunnerVersion {
			sampleCount = trainingcore.CountBytePairSamples(run.Tokens)
		}
		if run.WorldSize < 1 || run.WorldSize > trainingcore.MaxWorldSize || run.WorldSize > sampleCount {
			return fmt.Errorf("training run %q has an invalid worker count", id)
		}
		if run.Status != trainingRunReady && run.Status != trainingRunRunning &&
			run.Status != trainingRunFailed && run.Status != trainingRunPaused &&
			run.Status != trainingRunCompleted {
			return fmt.Errorf("training run %q has an invalid status", id)
		}
		if run.TargetSteps > maxAutoTrainingSteps ||
			(run.TargetSteps == 0 && (run.AutoRun || run.Paused)) ||
			(run.AutoRun && run.Paused) {
			return fmt.Errorf("training run %q has invalid automatic-training settings", id)
		}
		if run.Paused && run.Status != trainingRunPaused && run.Status != trainingRunRunning {
			return fmt.Errorf("training run %q has an inconsistent paused state", id)
		}
		if run.Status == trainingRunPaused && (!run.Paused || run.AutoRun) {
			return fmt.Errorf("training run %q has an inconsistent paused status", id)
		}
		if run.Status == trainingRunCompleted &&
			(run.TargetSteps == 0 || run.CompletedSteps < run.TargetSteps || run.AutoRun || run.Paused) {
			return fmt.Errorf("training run %q has an inconsistent completed status", id)
		}
		if run.TargetSteps > 0 && run.CompletedSteps > run.TargetSteps {
			return fmt.Errorf("training run %q exceeded its configured step target", id)
		}
		if err := run.Model.Validate(); err != nil {
			return fmt.Errorf("training run %q has an invalid model: %w", id, err)
		}
		if run.NextStep != run.CompletedSteps {
			return fmt.Errorf("training run %q has inconsistent committed-step counters", id)
		}
		if run.CheckpointSHA256 != "" {
			checkpointDigest, err := hex.DecodeString(run.CheckpointSHA256)
			if err != nil || len(checkpointDigest) != 32 || hex.EncodeToString(checkpointDigest) != run.CheckpointSHA256 {
				return fmt.Errorf("training run %q has an invalid checkpoint digest", id)
			}
		}
		modelSHA, err := trainingcore.ModelDigest(run.Model)
		if err != nil || modelSHA != run.ModelSHA256 {
			return fmt.Errorf("training run %q has a mismatched model digest", id)
		}
		datasetSHA := sha256.Sum256(run.Tokens)
		if hex.EncodeToString(datasetSHA[:]) != run.DatasetSHA256 {
			return fmt.Errorf("training run %q has a mismatched dataset digest", id)
		}
		if len(run.TokenizerSHA256) != 64 {
			return fmt.Errorf("training run %q has an invalid tokenizer digest", id)
		}
		tokenizerDigest, decodeErr := hex.DecodeString(run.TokenizerSHA256)
		if decodeErr != nil || len(tokenizerDigest) != 32 {
			return fmt.Errorf("training run %q has an invalid tokenizer digest", id)
		}
		if run.Status == trainingRunRunning {
			found := 0
			for _, task := range state.WorkloadTasks {
				if task.BatchID == run.CurrentBatchID && task.Kind == workload.KindTinyByteLMGradient {
					found++
				}
			}
			if run.CurrentBatchID == "" || found != run.WorldSize {
				return fmt.Errorf("training run %q has an incomplete persisted gradient batch", id)
			}
		}
		a.trainingRuns[id] = run
	}
	for id, task := range state.WorkloadTasks {
		if id == "" || task.ID != id {
			return fmt.Errorf("workload record %q has a mismatched ID", id)
		}
		if task.Status != workload.StatusQueued && task.Status != workload.StatusRunning &&
			task.Status != workload.StatusCompleted && task.Status != workload.StatusFailed &&
			task.Status != workload.StatusCancelled && task.Status != workload.StatusCancelRequested {
			return fmt.Errorf("workload %q has an invalid status", id)
		}
		if err := workload.ValidatePayload(task.Kind, task.Payload); err != nil {
			return fmt.Errorf("workload %q has an invalid payload: %w", id, err)
		}
		if task.Status == workload.StatusRunning || task.Status == workload.StatusCancelRequested {
			workerMissing := task.AssignedController
			if !task.AssignedController {
				_, memberExists := a.members[task.AssignedDeviceID]
				workerMissing = !memberExists || a.revoked[task.AssignedDeviceID]
			}
			if workerMissing {
				if task.Status == workload.StatusCancelRequested {
					task.Status = workload.StatusCancelled
				} else {
					task.Status = workload.StatusQueued
				}
				task.AssignedDeviceID = ""
				task.AssignedController = false
				task.LeaseExpiresAt = time.Time{}
				task.UpdatedAtUTC = time.Now().UTC()
			}
		}
		a.workloadTasks[id] = task
	}
	trainingStateChanged := false
	for _, run := range a.trainingRuns {
		if run.Status != trainingRunRunning { continue }
		previousStatus, previousBatch, previousError := run.Status, run.CurrentBatchID, run.LastError
		if err := a.commitTrainingBatchLocked(run.CurrentBatchID); err != nil {
			return fmt.Errorf("recover training run %q: %w", run.RunID, err)
		}
		current := a.trainingRuns[run.RunID]
		if current.Status != previousStatus || current.CurrentBatchID != previousBatch || current.LastError != previousError {
			trainingStateChanged = true
		}
	}
	if trainingStateChanged {
		if err := a.saveLocked(); err != nil { return fmt.Errorf("persist recovered training state: %w",err) }
	}
	return nil
}

func (a *Authority) SetStatePath(path string) error {
	if path == "" { return errors.New("pairing state path is required") }
	a.mu.Lock()
	defer a.mu.Unlock()
	a.statePath = filepath.Clean(path)
	return a.saveLocked()
}
