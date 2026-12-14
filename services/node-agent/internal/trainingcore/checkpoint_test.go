package trainingcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func testCheckpoint(t *testing.T) Checkpoint {
	t.Helper()
	model := NewModel(29)
	modelSHA, err := ModelDigest(model)
	if err != nil {
		t.Fatal(err)
	}
	datasetDigest := sha256.Sum256([]byte("fixed test dataset"))
	tokenizerDigest := sha256.Sum256([]byte("homecluster utf8 byte tokenizer v1"))
	return Checkpoint{
		FormatVersion:   CheckpointFormatVersion,
		RunID:           "checkpoint-test-run",
		CommittedStep:   17,
		Model:           model,
		ModelSHA256:     modelSHA,
		DatasetSHA256:   hex.EncodeToString(datasetDigest[:]),
		TokenizerSHA256: hex.EncodeToString(tokenizerDigest[:]),
		RunnerVersion:   TinyByteLMRunnerVersion,
		WorldSize:       2,
		RandomSeed:      29,
		DataCursor:      1024,
		Optimizer: OptimizerState{
			Kind:            "sgd",
			LearningRate:    0.12,
			MaxGradientNorm: 1.5,
		},
	}
}

func TestCheckpointRoundTripPreservesModelAndRunState(t *testing.T) {
	checkpoint := testCheckpoint(t)
	encoded, err := EncodeCheckpoint(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeCheckpoint(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.RunID != checkpoint.RunID ||
		decoded.CommittedStep != checkpoint.CommittedStep ||
		decoded.DatasetSHA256 != checkpoint.DatasetSHA256 ||
		decoded.TokenizerSHA256 != checkpoint.TokenizerSHA256 ||
		decoded.RunnerVersion != checkpoint.RunnerVersion ||
		decoded.WorldSize != checkpoint.WorldSize ||
		decoded.DataCursor != checkpoint.DataCursor ||
		decoded.Optimizer != checkpoint.Optimizer {
		t.Fatal("checkpoint run metadata changed during round trip")
	}
	before, err := ModelDigest(checkpoint.Model)
	if err != nil {
		t.Fatal(err)
	}
	after, err := ModelDigest(decoded.Model)
	if err != nil {
		t.Fatal(err)
	}
	if before != after || decoded.ModelSHA256 != before {
		t.Fatal("checkpoint round trip changed model weights or digest")
	}
}

func TestCheckpointRejectsPayloadTampering(t *testing.T) {
	encoded, err := EncodeCheckpoint(testCheckpoint(t))
	if err != nil {
		t.Fatal(err)
	}
	var envelope checkpointEnvelope
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope.Payload[len(envelope.Payload)/2] ^= 0x01
	tampered, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeCheckpoint(tampered); err == nil {
		t.Fatal("tampered checkpoint payload was accepted")
	}
}

func TestCheckpointRejectsModelDigestMismatch(t *testing.T) {
	checkpoint := testCheckpoint(t)
	checkpoint.ModelSHA256 = string(bytes.Repeat([]byte("0"), 64))
	if _, err := EncodeCheckpoint(checkpoint); err == nil {
		t.Fatal("checkpoint with a mismatched model digest was encoded")
	}
}

func TestCheckpointRejectsUnknownPayloadFields(t *testing.T) {
	checkpoint := testCheckpoint(t)
	payload, err := json.Marshal(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	payload = bytes.TrimSuffix(payload, []byte("}"))
	payload = append(payload, []byte(",\"UnexpectedField\":\"must-not-be-ignored\"}")...)
	digest := sha256.Sum256(payload)
	envelope, err := json.Marshal(checkpointEnvelope{
		FormatVersion: CheckpointFormatVersion,
		Payload:       payload,
		SHA256:        hex.EncodeToString(digest[:]),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeCheckpoint(envelope); err == nil {
		t.Fatal("checkpoint with an unknown field was accepted")
	}
}

func TestCheckpointRejectsUnsupportedRunnerAndOversize(t *testing.T) {
	checkpoint := testCheckpoint(t)
	checkpoint.RunnerVersion = "untrusted-runner"
	if _, err := EncodeCheckpoint(checkpoint); err == nil {
		t.Fatal("checkpoint from an unsupported runner was accepted")
	}
	if _, err := DecodeCheckpoint(make([]byte, MaxCheckpointBytes+1)); err == nil {
		t.Fatal("oversized checkpoint was accepted")
	}
}


func TestLegacyRunnerCheckpointRemainsReadable(t *testing.T) {
	checkpoint := testCheckpoint(t)
	checkpoint.RunnerVersion = LegacyTinyByteLMRunnerVersion
	encoded, err := EncodeCheckpoint(checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeCheckpoint(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.RunnerVersion != LegacyTinyByteLMRunnerVersion {
		t.Fatalf("legacy checkpoint runner version changed: %q", decoded.RunnerVersion)
	}
}
