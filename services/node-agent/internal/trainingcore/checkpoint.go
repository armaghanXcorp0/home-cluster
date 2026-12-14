package trainingcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
)

const (
	CheckpointFormatVersion = 1
	TinyByteLMRunnerVersion = "homecluster-tiny-byte-lm-go-v2"
	LegacyTinyByteLMRunnerVersion = "homecluster-tiny-byte-lm-go-v1"
	MaxCheckpointBytes      = 4 << 20
	MaxDataCursor           = 1 << 40
	MaxAutomaticTrainingSteps = 10000
)

// OptimizerState records the complete configuration needed by this stateless
// SGD implementation. Future stateful optimizers must version and persist
// their internal momentum/variance tensors before they can be resumed safely.
type OptimizerState struct {
	Kind             string
	LearningRate     float64
	MaxGradientNorm  float64
}

// Checkpoint is a committed global-step boundary. Dataset and tokenizer
// digests pin the exact training inputs; ModelSHA256 binds the serialized
// weights; RunnerVersion prevents a future implementation being substituted
// silently during resume.
type Checkpoint struct {
	FormatVersion int
	RunID         string
	CommittedStep uint64
	TargetSteps   uint64
	Model         Model
	ModelSHA256   string
	DatasetSHA256 string
	TokenizerSHA256 string
	RunnerVersion string
	WorldSize     int
	RandomSeed    int64
	DataCursor    uint64
	Optimizer     OptimizerState
}

type checkpointEnvelope struct {
	FormatVersion int
	Payload       []byte
	SHA256        string
}

// EncodeCheckpoint validates and encodes a bounded, self-checking checkpoint.
// The returned bytes can be uploaded as an ordinary checkpoint artifact.
func EncodeCheckpoint(checkpoint Checkpoint) ([]byte, error) {
	if err := checkpoint.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(checkpoint)
	if err != nil {
		return nil, fmt.Errorf("encode checkpoint payload: %w", err)
	}
	digest := sha256.Sum256(payload)
	envelope, err := json.Marshal(checkpointEnvelope{
		FormatVersion: CheckpointFormatVersion,
		Payload:       payload,
		SHA256:        hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return nil, fmt.Errorf("encode checkpoint envelope: %w", err)
	}
	if len(envelope) > MaxCheckpointBytes {
		return nil, errors.New("encoded checkpoint exceeds the size limit")
	}
	return envelope, nil
}

// DecodeCheckpoint verifies the envelope digest, rejects unknown JSON fields
// and validates all model/run metadata before returning checkpoint contents.
func DecodeCheckpoint(encoded []byte) (Checkpoint, error) {
	if len(encoded) == 0 || len(encoded) > MaxCheckpointBytes {
		return Checkpoint{}, errors.New("checkpoint is empty or exceeds the size limit")
	}
	var envelope checkpointEnvelope
	if err := decodeSingleJSON(encoded, &envelope); err != nil {
		return Checkpoint{}, fmt.Errorf("checkpoint envelope is invalid: %w", err)
	}
	if envelope.FormatVersion != CheckpointFormatVersion {
		return Checkpoint{}, fmt.Errorf("unsupported checkpoint envelope version %d", envelope.FormatVersion)
	}
	if len(envelope.Payload) == 0 || len(envelope.Payload) > MaxCheckpointBytes {
		return Checkpoint{}, errors.New("checkpoint payload is empty or too large")
	}
	digest := sha256.Sum256(envelope.Payload)
	if envelope.SHA256 != hex.EncodeToString(digest[:]) {
		return Checkpoint{}, errors.New("checkpoint payload digest does not match")
	}
	var checkpoint Checkpoint
	if err := decodeSingleJSON(envelope.Payload, &checkpoint); err != nil {
		return Checkpoint{}, fmt.Errorf("checkpoint payload is invalid: %w", err)
	}
	if err := checkpoint.Validate(); err != nil {
		return Checkpoint{}, err
	}
	return checkpoint, nil
}

func (checkpoint Checkpoint) Validate() error {
	if checkpoint.FormatVersion != CheckpointFormatVersion {
		return fmt.Errorf("unsupported checkpoint version %d", checkpoint.FormatVersion)
	}
	if err := validateRunID(checkpoint.RunID); err != nil {
		return err
	}
	if err := checkpoint.Model.Validate(); err != nil {
		return fmt.Errorf("checkpoint model is invalid: %w", err)
	}
	modelSHA, err := ModelDigest(checkpoint.Model)
	if err != nil {
		return err
	}
	if checkpoint.ModelSHA256 != modelSHA {
		return errors.New("checkpoint model digest does not match its parameters")
	}
	if !validSHA256(checkpoint.DatasetSHA256) || !validSHA256(checkpoint.TokenizerSHA256) {
		return errors.New("checkpoint dataset or tokenizer digest is invalid")
	}
	if checkpoint.RunnerVersion != TinyByteLMRunnerVersion &&
		checkpoint.RunnerVersion != LegacyTinyByteLMRunnerVersion {
		return errors.New("checkpoint runner version is not supported by this build")
	}
	if checkpoint.WorldSize < 1 || checkpoint.WorldSize > MaxWorldSize {
		return errors.New("checkpoint world size is outside the supported range")
	}
	if checkpoint.TargetSteps > MaxAutomaticTrainingSteps || (checkpoint.TargetSteps > 0 && checkpoint.CommittedStep > checkpoint.TargetSteps) {
		return errors.New("checkpoint automatic training target is invalid")
	}
	if checkpoint.DataCursor > MaxDataCursor {
		return errors.New("checkpoint data cursor exceeds the supported range")
	}
	if checkpoint.Optimizer.Kind != "sgd" {
		return errors.New("checkpoint optimizer is not supported")
	}
	if !finite(checkpoint.Optimizer.LearningRate) ||
		checkpoint.Optimizer.LearningRate <= 0 || checkpoint.Optimizer.LearningRate > 1 {
		return errors.New("checkpoint learning rate is invalid")
	}
	if !finite(checkpoint.Optimizer.MaxGradientNorm) ||
		checkpoint.Optimizer.MaxGradientNorm <= 0 || checkpoint.Optimizer.MaxGradientNorm > 1000 ||
		math.IsNaN(checkpoint.Optimizer.MaxGradientNorm) {
		return errors.New("checkpoint gradient clipping value is invalid")
	}
	return nil
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}

func decodeSingleJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("JSON must contain exactly one value")
	}
	return nil
}
