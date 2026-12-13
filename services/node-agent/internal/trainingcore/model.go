// Package trainingcore contains the deterministic CPU reference implementation
// used to qualify HomeCluster's first distributed-training protocol.
package trainingcore

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/rand"
)

const (
	FormatVersion       = 1
	VocabularySize      = 256 // UTF-8 bytes, not Unicode characters or words.
	DefaultEmbeddingDim = 16
	MaxDatasetBytes     = 1 << 20
	MaxWorldSize        = 64
)

// Model is a deliberately small byte-level neural bigram model. It predicts
// the next byte from the immediately preceding byte using an embedding and a
// linear softmax head. It is a training/protocol proof, not a Transformer or a
// production-scale LLM.
type Model struct {
	FormatVersion int
	Vocabulary    int
	EmbeddingDim  int
	Embedding     []float64
	OutputWeight  []float64
	OutputBias    []float64
}

// NewModel creates reproducible parameters for a fixed model architecture.
// It uses a local PRNG and does not modify process-global random state.
func NewModel(seed int64) Model {
	rng := rand.New(rand.NewSource(seed))
	model := Model{
		FormatVersion: FormatVersion,
		Vocabulary:    VocabularySize,
		EmbeddingDim:  DefaultEmbeddingDim,
		Embedding:     make([]float64, VocabularySize*DefaultEmbeddingDim),
		OutputWeight:  make([]float64, DefaultEmbeddingDim*VocabularySize),
		OutputBias:    make([]float64, VocabularySize),
	}
	for i := range model.Embedding {
		model.Embedding[i] = (rng.Float64() - 0.5) * 0.08
	}
	for i := range model.OutputWeight {
		model.OutputWeight[i] = (rng.Float64() - 0.5) * 0.08
	}
	return model
}

func (m Model) Validate() error {
	if m.FormatVersion != FormatVersion {
		return fmt.Errorf("unsupported model format version %d", m.FormatVersion)
	}
	if m.Vocabulary != VocabularySize || m.EmbeddingDim != DefaultEmbeddingDim {
		return errors.New("model architecture does not match the built-in byte-level model")
	}
	if len(m.Embedding) != VocabularySize*DefaultEmbeddingDim ||
		len(m.OutputWeight) != DefaultEmbeddingDim*VocabularySize ||
		len(m.OutputBias) != VocabularySize {
		return errors.New("model parameter shapes are invalid")
	}
	for _, values := range [][]float64{m.Embedding, m.OutputWeight, m.OutputBias} {
		for _, value := range values {
			if !finite(value) {
				return errors.New("model contains a non-finite parameter")
			}
		}
	}
	return nil
}

// ModelDigest hashes the architecture and every parameter in a canonical
// little-endian representation. Workers use this digest to reject gradients
// calculated from stale or different model weights.
func ModelDigest(model Model) (string, error) {
	if err := model.Validate(); err != nil {
		return "", err
	}
	hash := sha256.New()
	var encoded [8]byte
	for _, value := range []int{model.FormatVersion, model.Vocabulary, model.EmbeddingDim} {
		binary.LittleEndian.PutUint64(encoded[:], uint64(value))
		_, _ = hash.Write(encoded[:])
	}
	for _, values := range [][]float64{model.Embedding, model.OutputWeight, model.OutputBias} {
		for _, value := range values {
			binary.LittleEndian.PutUint64(encoded[:], math.Float64bits(value))
			_, _ = hash.Write(encoded[:])
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Gradient is one worker's mean gradient for a single immutable model version.
// Tensor names and shapes are fixed by this built-in model; user-defined
// tensor names and executable training programs are not accepted.
type Gradient struct {
	RunID        string
	Step         uint64
	ModelSHA256  string
	Rank         int
	SampleCount  uint64
	Loss         float64
	Embedding    []float64
	OutputWeight []float64
	OutputBias   []float64
}

// AggregatedGradient is a sample-weighted mean across every rank in a run step.
type AggregatedGradient struct {
	RunID        string
	Step         uint64
	ModelSHA256  string
	WorldSize    int
	SampleCount  uint64
	Loss         float64
	Embedding    []float64
	OutputWeight []float64
	OutputBias   []float64
}

// ComputeGradient computes a mean cross-entropy gradient for each adjacent
// byte pair in tokens. A shard must contain at least one input/target pair.
func ComputeGradient(runID string, step uint64, rank int, model Model, tokens []byte) (Gradient, error) {
	if err := validateRunID(runID); err != nil {
		return Gradient{}, err
	}
	if rank < 0 || rank >= MaxWorldSize {
		return Gradient{}, errors.New("worker rank is outside the supported range")
	}
	if err := model.Validate(); err != nil {
		return Gradient{}, err
	}
	if len(tokens) < 2 || len(tokens) > MaxDatasetBytes {
		return Gradient{}, fmt.Errorf("training shard must contain between 2 and %d bytes", MaxDatasetBytes)
	}
	modelSHA, err := ModelDigest(model)
	if err != nil {
		return Gradient{}, err
	}

	gradient := Gradient{
		RunID:        runID,
		Step:         step,
		ModelSHA256:  modelSHA,
		Rank:         rank,
		SampleCount:  uint64(len(tokens) - 1),
		Embedding:    make([]float64, len(model.Embedding)),
		OutputWeight: make([]float64, len(model.OutputWeight)),
		OutputBias:   make([]float64, len(model.OutputBias)),
	}
	logits := make([]float64, VocabularySize)
	probabilities := make([]float64, VocabularySize)
	for sample := 0; sample < len(tokens)-1; sample++ {
		input := int(tokens[sample])
		target := int(tokens[sample+1])
		embeddingOffset := input * model.EmbeddingDim

		maxLogit := math.Inf(-1)
		for vocabularyIndex := 0; vocabularyIndex < VocabularySize; vocabularyIndex++ {
			value := model.OutputBias[vocabularyIndex]
			for dimension := 0; dimension < model.EmbeddingDim; dimension++ {
				value += model.Embedding[embeddingOffset+dimension] *
					model.OutputWeight[dimension*VocabularySize+vocabularyIndex]
			}
			logits[vocabularyIndex] = value
			if value > maxLogit {
				maxLogit = value
			}
		}

		expTotal := 0.0
		for vocabularyIndex, logit := range logits {
			probability := math.Exp(logit - maxLogit)
			probabilities[vocabularyIndex] = probability
			expTotal += probability
		}
		if !finite(expTotal) || expTotal <= 0 {
			return Gradient{}, errors.New("softmax normalization became invalid")
		}
		logNormalizer := maxLogit + math.Log(expTotal)
		gradient.Loss += logNormalizer - logits[target]

		for vocabularyIndex := 0; vocabularyIndex < VocabularySize; vocabularyIndex++ {
			delta := probabilities[vocabularyIndex] / expTotal
			if vocabularyIndex == target {
				delta--
			}
			gradient.OutputBias[vocabularyIndex] += delta
			for dimension := 0; dimension < model.EmbeddingDim; dimension++ {
				gradient.OutputWeight[dimension*VocabularySize+vocabularyIndex] +=
					model.Embedding[embeddingOffset+dimension] * delta
			}
		}
		for dimension := 0; dimension < model.EmbeddingDim; dimension++ {
			derivative := 0.0
			for vocabularyIndex := 0; vocabularyIndex < VocabularySize; vocabularyIndex++ {
				delta := probabilities[vocabularyIndex] / expTotal
				if vocabularyIndex == target {
					delta--
				}
				derivative += model.OutputWeight[dimension*VocabularySize+vocabularyIndex] * delta
			}
			gradient.Embedding[embeddingOffset+dimension] += derivative
		}
	}

	sampleCount := float64(gradient.SampleCount)
	gradient.Loss /= sampleCount
	for _, values := range [][]float64{gradient.Embedding, gradient.OutputWeight, gradient.OutputBias} {
		for index := range values {
			values[index] /= sampleCount
		}
	}
	if !finite(gradient.Loss) {
		return Gradient{}, errors.New("training loss is not finite")
	}
	if err := validateGradientValues(gradient.Embedding, gradient.OutputWeight, gradient.OutputBias); err != nil {
		return Gradient{}, err
	}
	return gradient, nil
}

// ShardTokens partitions all next-byte prediction pairs across ranks. Each
// shard repeats only its first context byte, so no pair is lost or counted
// twice at a shard boundary.
func ShardTokens(tokens []byte, worldSize, rank int) ([]byte, error) {
	if len(tokens) < 2 || len(tokens) > MaxDatasetBytes {
		return nil, errors.New("dataset size is outside the supported range")
	}
	if worldSize < 1 || worldSize > MaxWorldSize || rank < 0 || rank >= worldSize {
		return nil, errors.New("world size or worker rank is invalid")
	}
	transitions := len(tokens) - 1
	if worldSize > transitions {
		return nil, errors.New("world size cannot exceed the number of training samples")
	}
	start := transitions * rank / worldSize
	end := transitions * (rank + 1) / worldSize
	if end <= start {
		return nil, errors.New("dataset partition produced an empty worker shard")
	}
	shard := make([]byte, end-start+1)
	copy(shard, tokens[start:end+1])
	return shard, nil
}

func validateGradient(runID string, step uint64, modelSHA string, worldSize int, gradient Gradient) error {
	if gradient.RunID != runID || gradient.Step != step || gradient.ModelSHA256 != modelSHA {
		return errors.New("gradient belongs to a different run, step or model version")
	}
	if gradient.Rank < 0 || gradient.Rank >= worldSize {
		return errors.New("gradient rank is outside the current world size")
	}
	if gradient.SampleCount == 0 || gradient.SampleCount > MaxDatasetBytes-1 {
		return errors.New("gradient sample count is outside the supported range")
	}
	if !finite(gradient.Loss) || gradient.Loss < 0 {
		return errors.New("gradient loss is invalid")
	}
	if len(gradient.Embedding) != VocabularySize*DefaultEmbeddingDim ||
		len(gradient.OutputWeight) != DefaultEmbeddingDim*VocabularySize ||
		len(gradient.OutputBias) != VocabularySize {
		return errors.New("gradient tensor names or shapes do not match the built-in model")
	}
	return validateGradientValues(gradient.Embedding, gradient.OutputWeight, gradient.OutputBias)
}

func validateGradientValues(values ...[]float64) error {
	for _, tensor := range values {
		for _, value := range tensor {
			if !finite(value) {
				return errors.New("gradient contains a non-finite value")
			}
		}
	}
	return nil
}

// AggregateGradients requires exactly one gradient from every rank and
// calculates a sample-weighted mean in rank order for deterministic results.
func AggregateGradients(model Model, runID string, step uint64, worldSize int, gradients []Gradient) (AggregatedGradient, error) {
	if err := validateRunID(runID); err != nil {
		return AggregatedGradient{}, err
	}
	if err := model.Validate(); err != nil {
		return AggregatedGradient{}, err
	}
	if worldSize < 1 || worldSize > MaxWorldSize || len(gradients) != worldSize {
		return AggregatedGradient{}, errors.New("gradient set does not contain exactly one result for every worker")
	}
	modelSHA, err := ModelDigest(model)
	if err != nil {
		return AggregatedGradient{}, err
	}

	byRank := make([]*Gradient, worldSize)
	var totalSamples uint64
	for index := range gradients {
		gradient := &gradients[index]
		if err := validateGradient(runID, step, modelSHA, worldSize, *gradient); err != nil {
			return AggregatedGradient{}, fmt.Errorf("worker %d gradient rejected: %w", gradient.Rank, err)
		}
		if byRank[gradient.Rank] != nil {
			return AggregatedGradient{}, errors.New("duplicate worker rank submitted a gradient")
		}
		if totalSamples > math.MaxUint64-gradient.SampleCount {
			return AggregatedGradient{}, errors.New("aggregate sample count overflowed")
		}
		totalSamples += gradient.SampleCount
		byRank[gradient.Rank] = gradient
	}
	for rank, gradient := range byRank {
		if gradient == nil {
			return AggregatedGradient{}, fmt.Errorf("worker rank %d did not submit a gradient", rank)
		}
	}

	aggregated := AggregatedGradient{
		RunID:        runID,
		Step:         step,
		ModelSHA256:  modelSHA,
		WorldSize:    worldSize,
		SampleCount:  totalSamples,
		Embedding:    make([]float64, len(model.Embedding)),
		OutputWeight: make([]float64, len(model.OutputWeight)),
		OutputBias:   make([]float64, len(model.OutputBias)),
	}
	for _, gradient := range byRank {
		weight := float64(gradient.SampleCount) / float64(totalSamples)
		aggregated.Loss += gradient.Loss * weight
		addWeighted(aggregated.Embedding, gradient.Embedding, weight)
		addWeighted(aggregated.OutputWeight, gradient.OutputWeight, weight)
		addWeighted(aggregated.OutputBias, gradient.OutputBias, weight)
	}
	if !finite(aggregated.Loss) {
		return AggregatedGradient{}, errors.New("aggregated loss is invalid")
	}
	if err := validateGradientValues(aggregated.Embedding, aggregated.OutputWeight, aggregated.OutputBias); err != nil {
		return AggregatedGradient{}, err
	}
	return aggregated, nil
}

func addWeighted(destination, source []float64, weight float64) {
	for index, value := range source {
		destination[index] += value * weight
	}
}

// ApplySGD applies one globally aggregated gradient. The model is updated only
// after every new parameter has passed finite-value checks, avoiding partial
// mutation on invalid optimizer input.
func ApplySGD(model *Model, gradient AggregatedGradient, learningRate, maxGradientNorm float64) (float64, error) {
	if model == nil {
		return 0, errors.New("model is required")
	}
	if err := model.Validate(); err != nil {
		return 0, err
	}
	if gradient.RunID == "" || gradient.WorldSize < 1 || gradient.WorldSize > MaxWorldSize ||
		gradient.SampleCount == 0 || gradient.Loss < 0 || !finite(gradient.Loss) {
		return 0, errors.New("aggregated gradient metadata is invalid")
	}
	modelSHA, err := ModelDigest(*model)
	if err != nil {
		return 0, err
	}
	if gradient.ModelSHA256 != modelSHA {
		return 0, errors.New("refusing to apply a gradient calculated from stale model weights")
	}
	if !finite(learningRate) || learningRate <= 0 || learningRate > 1 {
		return 0, errors.New("learning rate must be greater than 0 and no greater than 1")
	}
	if !finite(maxGradientNorm) || maxGradientNorm <= 0 || maxGradientNorm > 1000 {
		return 0, errors.New("gradient clipping norm is outside the supported range")
	}
	if len(gradient.Embedding) != len(model.Embedding) ||
		len(gradient.OutputWeight) != len(model.OutputWeight) ||
		len(gradient.OutputBias) != len(model.OutputBias) {
		return 0, errors.New("aggregated gradient tensor shapes are invalid")
	}
	if err := validateGradientValues(gradient.Embedding, gradient.OutputWeight, gradient.OutputBias); err != nil {
		return 0, err
	}

	normSquared := 0.0
	for _, tensor := range [][]float64{gradient.Embedding, gradient.OutputWeight, gradient.OutputBias} {
		for _, value := range tensor {
			normSquared += value * value
		}
	}
	gradientNorm := math.Sqrt(normSquared)
	if !finite(gradientNorm) {
		return 0, errors.New("gradient norm is not finite")
	}
	scale := 1.0
	if gradientNorm > maxGradientNorm {
		scale = maxGradientNorm / gradientNorm
	}

	next := Model{
		FormatVersion: model.FormatVersion,
		Vocabulary:    model.Vocabulary,
		EmbeddingDim:  model.EmbeddingDim,
		Embedding:     make([]float64, len(model.Embedding)),
		OutputWeight:  make([]float64, len(model.OutputWeight)),
		OutputBias:    make([]float64, len(model.OutputBias)),
	}
	update := func(destination, current, values []float64) error {
		for index, value := range current {
			updated := value - learningRate*values[index]*scale
			if !finite(updated) {
				return errors.New("optimizer update produced a non-finite parameter")
			}
			destination[index] = updated
		}
		return nil
	}
	if err := update(next.Embedding, model.Embedding, gradient.Embedding); err != nil {
		return 0, err
	}
	if err := update(next.OutputWeight, model.OutputWeight, gradient.OutputWeight); err != nil {
		return 0, err
	}
	if err := update(next.OutputBias, model.OutputBias, gradient.OutputBias); err != nil {
		return 0, err
	}
	if err := next.Validate(); err != nil {
		return 0, err
	}
	*model = next
	return gradientNorm, nil
}

// RunDataParallelStep is a deterministic in-process reference harness. It
// executes the same shard/gradient/aggregate/update sequence expected from
// separate nodes, but does not perform network communication.
func RunDataParallelStep(model *Model, runID string, step uint64, tokens []byte, worldSize int, learningRate, maxGradientNorm float64) (StepMetrics, error) {
	if model == nil {
		return StepMetrics{}, errors.New("model is required")
	}
	before, err := ModelDigest(*model)
	if err != nil {
		return StepMetrics{}, err
	}
	if worldSize < 1 || worldSize > MaxWorldSize {
		return StepMetrics{}, errors.New("world size is outside the supported range")
	}
	gradients := make([]Gradient, worldSize)
	for rank := 0; rank < worldSize; rank++ {
		shard, err := ShardTokens(tokens, worldSize, rank)
		if err != nil {
			return StepMetrics{}, err
		}
		gradients[rank], err = ComputeGradient(runID, step, rank, *model, shard)
		if err != nil {
			return StepMetrics{}, fmt.Errorf("compute rank %d gradient: %w", rank, err)
		}
	}
	aggregated, err := AggregateGradients(*model, runID, step, worldSize, gradients)
	if err != nil {
		return StepMetrics{}, err
	}
	gradientNorm, err := ApplySGD(model, aggregated, learningRate, maxGradientNorm)
	if err != nil {
		return StepMetrics{}, err
	}
	after, err := ModelDigest(*model)
	if err != nil {
		return StepMetrics{}, err
	}
	return StepMetrics{
		RunID:        runID,
		Step:         step,
		WorldSize:    worldSize,
		SampleCount:  aggregated.SampleCount,
		Loss:         aggregated.Loss,
		GradientNorm: gradientNorm,
		ModelBefore:  before,
		ModelAfter:   after,
	}, nil
}

type StepMetrics struct {
	RunID        string
	Step         uint64
	WorldSize    int
	SampleCount  uint64
	Loss         float64
	GradientNorm float64
	ModelBefore  string
	ModelAfter   string
}

// EvaluateLoss returns the mean next-byte cross-entropy without changing model
// parameters. It reuses the same bounded worker computation as training.
func EvaluateLoss(model Model, tokens []byte) (float64, error) {
	gradient, err := ComputeGradient("evaluation", 0, 0, model, tokens)
	if err != nil {
		return 0, err
	}
	return gradient.Loss, nil
}

func validateRunID(runID string) error {
	if runID == "" || len(runID) > 128 {
		return errors.New("training run ID must contain between 1 and 128 bytes")
	}
	return nil
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
