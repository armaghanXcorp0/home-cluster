package workload

import (
	"bytes"
	"context"
	"time"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/trainingcore"
)

// TinyByteLMGradientPayload carries one bounded data shard and the exact model
// version to which its gradient belongs. The controller never trusts a worker's
// claimed digest or tensor values; it recomputes the shard result.
type TinyByteLMGradientPayload struct {
	RunID string `json:"run_id"`
	Step uint64 `json:"step"`
	Rank int `json:"rank"`
	WorldSize int `json:"world_size"`
	Model trainingcore.Model `json:"model"`
	Tokens []byte `json:"tokens,omitempty"`
	Pairs []byte `json:"pairs,omitempty"`
}

type TinyByteLMGradientResult struct {
	Gradient trainingcore.Gradient `json:"gradient"`
}

func validateTinyByteLMGradientPayload(raw []byte) error {
	var p TinyByteLMGradientPayload
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil { return errors.New("tiny byte LM gradient payload is invalid") }
	if err := d.Decode(&struct{}{}); err != io.EOF { return errors.New("tiny byte LM gradient payload must contain one JSON object") }
	if p.RunID == "" || len(p.RunID) > 128 || p.WorldSize < 1 || p.WorldSize > trainingcore.MaxWorldSize || p.Rank < 0 || p.Rank >= p.WorldSize {
		return errors.New("tiny byte LM run or worker rank is invalid")
	}
	if err := p.Model.Validate(); err != nil { return fmt.Errorf("tiny byte LM model: %w", err) }
	hasTokens := len(p.Tokens) > 0
	hasPairs := len(p.Pairs) > 0
	if hasTokens == hasPairs {
		return errors.New("tiny byte LM payload must contain exactly one token stream or packed-pair shard")
	}
	sampleCount := 0
	if hasTokens {
		if len(p.Tokens) < 2 || len(p.Tokens) > trainingcore.MaxDatasetBytes {
			return errors.New("tiny byte LM data shard is outside the supported size")
		}
		sampleCount = len(p.Tokens) - 1
	} else {
		if len(p.Pairs) < 2 || len(p.Pairs)%2 != 0 || len(p.Pairs) > trainingcore.MaxPackedBytePairBytes {
			return errors.New("tiny byte LM packed-pair shard is malformed or outside the supported size")
		}
		sampleCount = len(p.Pairs) / 2
	}
	if sampleCount < p.WorldSize {
		return errors.New("tiny byte LM shard contains fewer samples than distributed ranks")
	}
	return nil
}

func estimateTinyByteLMGradientMemory(raw []byte, workers int) (uint64, error) {
	if err := validateTinyByteLMGradientPayload(raw); err != nil { return 0, err }
	if workers < 1 || workers > trainingcore.MaxWorldSize { return 0, errors.New("local CPU worker count is invalid") }
	// Fixed model/runtime overhead plus three gradient tensors per local thread.
	return (8 << 20) + uint64(workers)*(256 << 10), nil
}

func executeTinyByteLMGradient(ctx context.Context, raw []byte, workers int) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	var p TinyByteLMGradientPayload
	if err := json.Unmarshal(raw, &p); err != nil { return nil, errors.New("tiny byte LM gradient payload is invalid") }
	var gradient trainingcore.Gradient
	var err error
	if len(p.Pairs) > 0 {
		gradient, err = trainingcore.ComputeGradientFromPackedBytePairsWithWorkers(p.RunID, p.Step, p.Rank, p.Model, p.Pairs, workers)
	} else {
		gradient, err = trainingcore.ComputeGradientWithWorkers(p.RunID, p.Step, p.Rank, p.Model, p.Tokens, workers)
	}
	if err != nil { return nil, err }
	if err := ctx.Err(); err != nil { return nil, err }
	return json.Marshal(TinyByteLMGradientResult{Gradient: gradient})
}

func verifyTinyByteLMGradient(payload, result []byte) error {
	if err := validateTinyByteLMGradientPayload(payload); err != nil { return err }
	var p TinyByteLMGradientPayload
	if err := json.Unmarshal(payload, &p); err != nil { return err }
	var got TinyByteLMGradientResult
	d := json.NewDecoder(bytes.NewReader(result)); d.DisallowUnknownFields()
	if err := d.Decode(&got); err != nil { return errors.New("tiny byte LM gradient result is invalid") }
	if err := d.Decode(&struct{}{}); err != io.EOF { return errors.New("tiny byte LM gradient result must contain one JSON object") }
	var want trainingcore.Gradient
	var err error
	if len(p.Pairs) > 0 {
		want, err = trainingcore.ComputeGradientFromPackedBytePairs(p.RunID, p.Step, p.Rank, p.Model, p.Pairs)
	} else {
		want, err = trainingcore.ComputeGradient(p.RunID, p.Step, p.Rank, p.Model, p.Tokens)
	}
	if err != nil { return err }
	if !gradientsEquivalent(got.Gradient,want) { return errors.New("worker gradient failed deterministic controller verification") }
	return nil
}

func gradientsEquivalent(got, want trainingcore.Gradient) bool {
	if got.RunID != want.RunID || got.Step != want.Step || got.ModelSHA256 != want.ModelSHA256 ||
		got.Rank != want.Rank || got.SampleCount != want.SampleCount {
		return false
	}
	closeFloat := func(a,b float64) bool {
		return !math.IsNaN(a) && !math.IsInf(a,0) && math.Abs(a-b) <= 1e-10*math.Max(1,math.Max(math.Abs(a),math.Abs(b)))
	}
	if !closeFloat(got.Loss,want.Loss) { return false }
	tensorsGot := [][]float64{got.Embedding,got.OutputWeight,got.OutputBias}
	tensorsWant := [][]float64{want.Embedding,want.OutputWeight,want.OutputBias}
	for i := range tensorsGot {
		if len(tensorsGot[i]) != len(tensorsWant[i]) { return false }
		for j := range tensorsGot[i] {
			if !closeFloat(tensorsGot[i][j],tensorsWant[i][j]) { return false }
		}
	}
	return true
}

func NewTinyByteLMGradientBatch(runID string, step uint64, model trainingcore.Model, tokens []byte, worldSize int, now time.Time) ([]Task, error) {
	if runID == "" || len(runID) > 128 { return nil, errors.New("training run ID is invalid") }
	if err := model.Validate(); err != nil { return nil, err }
	if worldSize < 1 || worldSize > trainingcore.MaxWorldSize || worldSize > len(tokens)-1 {
		return nil, errors.New("training world size must not exceed available sample count")
	}
	if len(tokens) < 2 || len(tokens) > trainingcore.MaxDatasetBytes { return nil, errors.New("training dataset shard is outside the supported size") }
	batchID, err := newRandomID(); if err != nil { return nil, err }
	tasks := make([]Task, 0, worldSize)
	for rank:=0; rank<worldSize; rank++ {
		shard, err := trainingcore.ShardTokens(tokens, worldSize, rank); if err != nil { return nil, err }
		payload, err := json.Marshal(TinyByteLMGradientPayload{RunID:runID, Step:step, Rank:rank, WorldSize:worldSize, Model:model, Tokens:shard})
		if err != nil { return nil, err }
		task, err := NewTask(KindTinyByteLMGradient, payload, now); if err != nil { return nil, err }
		task.BatchID = batchID
		tasks = append(tasks, task)
	}
	return tasks,nil
}


// NewTinyByteLMGradientBatchFromPairs creates one immutable distributed batch
// from a deterministic shuffled epoch. Each rank receives disjoint context/
// target pairs; no pair can be split across ranks or silently omitted.
func NewTinyByteLMGradientBatchFromPairs(runID string, step uint64, model trainingcore.Model, pairs []byte, worldSize int, now time.Time) ([]Task, error) {
	if runID == "" || len(runID) > 128 {
		return nil, errors.New("training run ID is invalid")
	}
	if err := model.Validate(); err != nil {
		return nil, err
	}
	if len(pairs) < 2 || len(pairs)%2 != 0 || len(pairs) > trainingcore.MaxPackedBytePairBytes {
		return nil, errors.New("training pair dataset is malformed or outside the supported size")
	}
	if worldSize < 1 || worldSize > trainingcore.MaxWorldSize || worldSize > len(pairs)/2 {
		return nil, errors.New("training world size must not exceed available pair samples")
	}
	batchID, err := newRandomID()
	if err != nil {
		return nil, err
	}
	tasks := make([]Task, 0, worldSize)
	for rank := 0; rank < worldSize; rank++ {
		shard, err := trainingcore.ShardPackedBytePairs(pairs, worldSize, rank)
		if err != nil {
			return nil, err
		}
		payload, err := json.Marshal(TinyByteLMGradientPayload{
			RunID: runID, Step: step, Rank: rank, WorldSize: worldSize,
			Model: model, Pairs: shard,
		})
		if err != nil {
			return nil, err
		}
		task, err := NewTask(KindTinyByteLMGradient, payload, now)
		if err != nil {
			return nil, err
		}
		task.BatchID = batchID
		tasks = append(tasks, task)
	}
	return tasks, nil
}
