package trainingcore

import (
	"errors"
	"math"
	"sync"
)

// ComputeGradientWithWorkers divides one node's immutable data shard into
// contiguous sub-shards and computes them concurrently. The reduction is
// sample-weighted and deterministic in worker-index order. It does not change
// the distributed rank: CPU workers are local threads within one rank.
func ComputeGradientWithWorkers(runID string, step uint64, rank int, model Model, tokens []byte, workers int) (Gradient, error) {
	if workers < 1 || workers > MaxWorldSize {
		return Gradient{}, errors.New("local CPU worker count is outside the supported range")
	}
	if workers == 1 {
		return ComputeGradient(runID, step, rank, model, tokens)
	}
	if len(tokens) < 2 || len(tokens) > MaxDatasetBytes {
		return Gradient{}, errors.New("training shard must contain between 2 and the maximum supported bytes")
	}
	transitions := len(tokens)-1
	if workers > transitions { workers = transitions }
	gradients := make([]Gradient, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for worker:=0; worker<workers; worker++ {
		start := transitions*worker/workers
		end := transitions*(worker+1)/workers
		shard := append([]byte(nil),tokens[start:end+1]...)
		wg.Add(1)
		go func(index int, sampleShard []byte) {
			defer wg.Done()
			gradients[index], errs[index] = ComputeGradient(runID,step,rank,model,sampleShard)
		}(worker,shard)
	}
	wg.Wait()
	for _, err := range errs { if err != nil { return Gradient{}, err } }

	totalSamples := uint64(0)
	for _, gradient := range gradients {
		if totalSamples > math.MaxUint64-gradient.SampleCount { return Gradient{}, errors.New("local gradient sample count overflowed") }
		totalSamples += gradient.SampleCount
	}
	if totalSamples == 0 { return Gradient{}, errors.New("local gradient contains no samples") }
	result := Gradient{
		RunID:runID, Step:step, ModelSHA256:gradients[0].ModelSHA256,
		Rank:rank, SampleCount:totalSamples,
		Embedding:make([]float64,len(model.Embedding)),
		OutputWeight:make([]float64,len(model.OutputWeight)),
		OutputBias:make([]float64,len(model.OutputBias)),
	}
	for _, gradient := range gradients {
		weight := float64(gradient.SampleCount)/float64(totalSamples)
		result.Loss += gradient.Loss*weight
		addWeighted(result.Embedding,gradient.Embedding,weight)
		addWeighted(result.OutputWeight,gradient.OutputWeight,weight)
		addWeighted(result.OutputBias,gradient.OutputBias,weight)
	}
	if !finite(result.Loss) { return Gradient{}, errors.New("parallel gradient loss is not finite") }
	if err := validateGradientValues(result.Embedding,result.OutputWeight,result.OutputBias); err != nil { return Gradient{}, err }
	return result,nil
}
