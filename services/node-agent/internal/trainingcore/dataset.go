package trainingcore

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sync"
)

const MaxPackedBytePairBytes = 2 * (MaxDatasetBytes - 1)

// BuildShuffledBytePairs creates one deterministic epoch containing every
// adjacent-byte prediction sample exactly once. The run seed and global step
// select a different order for each epoch without changing the dataset digest.
func BuildShuffledBytePairs(tokens []byte, seed int64, step uint64) ([]byte, error) {
	if len(tokens) < 2 || len(tokens) > MaxDatasetBytes {
		return nil, fmt.Errorf("training dataset must contain between 2 and %d UTF-8 bytes", MaxDatasetBytes)
	}
	sampleCount := len(tokens) - 1
	indices := rand.New(rand.NewSource(shuffleSeed(seed, step))).Perm(sampleCount)
	pairs := make([]byte, sampleCount*2)
	for position, sample := range indices {
		pairs[position*2] = tokens[sample]
		pairs[position*2+1] = tokens[sample+1]
	}
	return pairs, nil
}

func shuffleSeed(seed int64, step uint64) int64 {
	value := uint64(seed) ^ (step + 1) * 0x9e3779b97f4a7c15
	value ^= value >> 30
	value *= 0xbf58476d1ce4e5b9
	value ^= value >> 27
	value *= 0x94d049bb133111eb
	value ^= value >> 31
	return int64(value)
}

// ShardPackedBytePairs splits a packed [context,target] byte-pair stream into
// disjoint, balanced rank shards. The returned shards preserve pair boundaries.
func ShardPackedBytePairs(pairs []byte, worldSize, rank int) ([]byte, error) {
	if len(pairs) < 2 || len(pairs)%2 != 0 || len(pairs) > MaxPackedBytePairBytes {
		return nil, errors.New("packed byte-pair dataset is malformed or outside the supported range")
	}
	sampleCount := len(pairs) / 2
	if worldSize < 1 || worldSize > MaxWorldSize || rank < 0 || rank >= worldSize || worldSize > sampleCount {
		return nil, errors.New("world size or worker rank is invalid for the byte-pair dataset")
	}
	start := sampleCount * rank / worldSize
	end := sampleCount * (rank + 1) / worldSize
	if end <= start {
		return nil, errors.New("byte-pair partition produced an empty worker shard")
	}
	return append([]byte(nil), pairs[start*2:end*2]...), nil
}

// ComputeGradientFromPackedBytePairs computes a mean gradient for independent
// context/target samples. It is used after deterministic epoch shuffling, where
// the samples are no longer representable as one contiguous token sequence.
func ComputeGradientFromPackedBytePairs(runID string, step uint64, rank int, model Model, pairs []byte) (Gradient, error) {
	if err := validateRunID(runID); err != nil {
		return Gradient{}, err
	}
	if rank < 0 || rank >= MaxWorldSize {
		return Gradient{}, errors.New("worker rank is outside the supported range")
	}
	if err := model.Validate(); err != nil {
		return Gradient{}, err
	}
	if len(pairs) < 2 || len(pairs)%2 != 0 || len(pairs) > MaxPackedBytePairBytes {
		return Gradient{}, errors.New("packed byte-pair shard is malformed or outside the supported range")
	}
	modelSHA, err := ModelDigest(model)
	if err != nil {
		return Gradient{}, err
	}
	sampleCount := len(pairs) / 2
	gradient := Gradient{
		RunID: runID, Step: step, ModelSHA256: modelSHA, Rank: rank,
		SampleCount: uint64(sampleCount),
		Embedding: make([]float64, len(model.Embedding)),
		OutputWeight: make([]float64, len(model.OutputWeight)),
		OutputBias: make([]float64, len(model.OutputBias)),
	}
	logits := make([]float64, VocabularySize)
	probabilities := make([]float64, VocabularySize)
	for sample := 0; sample < sampleCount; sample++ {
		input := int(pairs[sample*2])
		target := int(pairs[sample*2+1])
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
				weightOffset := dimension*VocabularySize + vocabularyIndex
				gradient.OutputWeight[weightOffset] += model.Embedding[embeddingOffset+dimension] * delta
				gradient.Embedding[embeddingOffset+dimension] += model.OutputWeight[weightOffset] * delta
			}
		}
	}
	divisor := float64(gradient.SampleCount)
	gradient.Loss /= divisor
	for _, values := range [][]float64{gradient.Embedding, gradient.OutputWeight, gradient.OutputBias} {
		for index := range values {
			values[index] /= divisor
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

// ComputeGradientFromPackedBytePairsWithWorkers parallelizes one rank's local
// epoch shard. Local worker threads are reduced deterministically and do not
// become additional distributed ranks.
func ComputeGradientFromPackedBytePairsWithWorkers(runID string, step uint64, rank int, model Model, pairs []byte, workers int) (Gradient, error) {
	if workers < 1 || workers > MaxWorldSize {
		return Gradient{}, errors.New("local CPU worker count is outside the supported range")
	}
	if len(pairs) < 2 || len(pairs)%2 != 0 || len(pairs) > MaxPackedBytePairBytes {
		return Gradient{}, errors.New("packed byte-pair shard is malformed or outside the supported range")
	}
	if workers == 1 {
		return ComputeGradientFromPackedBytePairs(runID, step, rank, model, pairs)
	}
	sampleCount := len(pairs) / 2
	if workers > sampleCount {
		workers = sampleCount
	}
	gradients := make([]Gradient, workers)
	errs := make([]error, workers)
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		start := sampleCount * worker / workers
		end := sampleCount * (worker + 1) / workers
		shard := append([]byte(nil), pairs[start*2:end*2]...)
		wait.Add(1)
		go func(index int, localPairs []byte) {
			defer wait.Done()
			gradients[index], errs[index] = ComputeGradientFromPackedBytePairs(runID, step, rank, model, localPairs)
		}(worker, shard)
	}
	wait.Wait()
	for _, err := range errs {
		if err != nil {
			return Gradient{}, err
		}
	}
	var totalSamples uint64
	for _, gradient := range gradients {
		totalSamples += gradient.SampleCount
	}
	if totalSamples == 0 {
		return Gradient{}, errors.New("parallel gradient contains no samples")
	}
	result := Gradient{
		RunID: runID, Step: step, ModelSHA256: gradients[0].ModelSHA256,
		Rank: rank, SampleCount: totalSamples,
		Embedding: make([]float64, len(model.Embedding)),
		OutputWeight: make([]float64, len(model.OutputWeight)),
		OutputBias: make([]float64, len(model.OutputBias)),
	}
	for _, gradient := range gradients {
		weight := float64(gradient.SampleCount) / float64(totalSamples)
		result.Loss += gradient.Loss * weight
		addWeighted(result.Embedding, gradient.Embedding, weight)
		addWeighted(result.OutputWeight, gradient.OutputWeight, weight)
		addWeighted(result.OutputBias, gradient.OutputBias, weight)
	}
	if !finite(result.Loss) {
		return Gradient{}, errors.New("parallel gradient loss is not finite")
	}
	if err := validateGradientValues(result.Embedding, result.OutputWeight, result.OutputBias); err != nil {
		return Gradient{}, err
	}
	return result, nil
}
