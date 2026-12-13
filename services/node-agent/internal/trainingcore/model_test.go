package trainingcore

import (
	"bytes"
	"math"
	"testing"
	"strings"
)

func copyModel(source Model) Model {
	clone := source
	clone.Embedding = append([]float64(nil), source.Embedding...)
	clone.OutputWeight = append([]float64(nil), source.OutputWeight...)
	clone.OutputBias = append([]float64(nil), source.OutputBias...)
	return clone
}

func requireClose(t *testing.T, left, right, tolerance float64) {
	t.Helper()
	if math.Abs(left-right) > tolerance {
		t.Fatalf("values differ: %.16g vs %.16g (tolerance %.3g)", left, right, tolerance)
	}
}

func TestNewModelIsDeterministicAndDigestTracksWeights(t *testing.T) {
	first := NewModel(41)
	second := NewModel(41)
	firstDigest, err := ModelDigest(first)
	if err != nil {
		t.Fatal(err)
	}
	secondDigest, err := ModelDigest(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstDigest != secondDigest {
		t.Fatal("the same seed did not produce the same model digest")
	}
	second.OutputBias[0] += 0.01
	changedDigest, err := ModelDigest(second)
	if err != nil {
		t.Fatal(err)
	}
	if changedDigest == firstDigest {
		t.Fatal("model digest did not change after a parameter changed")
	}
}

func TestShardTokensPreservesEveryAdjacentPairExactlyOnce(t *testing.T) {
	tokens := []byte("abcdefghijklm")
	var observed []byte
	sampleCount := 0
	for rank := 0; rank < 4; rank++ {
		shard, err := ShardTokens(tokens, 4, rank)
		if err != nil {
			t.Fatal(err)
		}
		if len(shard) < 2 {
			t.Fatalf("rank %d received an empty shard", rank)
		}
		sampleCount += len(shard) - 1
		if rank == 0 {
			observed = append(observed, shard...)
		} else {
			observed = append(observed, shard[1:]...)
		}
	}
	if sampleCount != len(tokens)-1 {
		t.Fatalf("shards contain %d samples, expected %d", sampleCount, len(tokens)-1)
	}
	if !bytes.Equal(observed, tokens) {
		t.Fatalf("shards changed or skipped dataset bytes: %q != %q", observed, tokens)
	}
}

func TestDistributedGradientUpdateMatchesSingleRankReference(t *testing.T) {
	tokens := bytes.Repeat([]byte("homecluster language model test "), 9)
	single := NewModel(7)
	distributed := copyModel(single)

	singleMetrics, err := RunDataParallelStep(&single, "numerical-equivalence", 0, tokens, 1, 0.12, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	distributedMetrics, err := RunDataParallelStep(&distributed, "numerical-equivalence", 0, tokens, 4, 0.12, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	if singleMetrics.SampleCount != uint64(len(tokens)-1) ||
		distributedMetrics.SampleCount != singleMetrics.SampleCount {
		t.Fatalf("sample counts differ: single=%d distributed=%d", singleMetrics.SampleCount, distributedMetrics.SampleCount)
	}
	requireClose(t, singleMetrics.Loss, distributedMetrics.Loss, 1e-12)
	for index := range single.Embedding {
		requireClose(t, single.Embedding[index], distributed.Embedding[index], 1e-12)
	}
	for index := range single.OutputWeight {
		requireClose(t, single.OutputWeight[index], distributed.OutputWeight[index], 1e-12)
	}
	for index := range single.OutputBias {
		requireClose(t, single.OutputBias[index], distributed.OutputBias[index], 1e-12)
	}
}

func TestTinyLanguageModelTrainingReducesLoss(t *testing.T) {
	tokens := bytes.Repeat([]byte("aaaaaaaaaaaaaaaa"), 8)
	model := NewModel(12)
	initialLoss, err := EvaluateLoss(model, tokens)
	if err != nil {
		t.Fatal(err)
	}
	for step := uint64(0); step < 40; step++ {
		if _, err := RunDataParallelStep(&model, "loss-decreases", step, tokens, 2, 0.2, 2.0); err != nil {
			t.Fatalf("training step %d: %v", step, err)
		}
	}
	finalLoss, err := EvaluateLoss(model, tokens)
	if err != nil {
		t.Fatal(err)
	}
	if !(finalLoss < initialLoss) {
		t.Fatalf("training failed to reduce loss: initial=%.6f final=%.6f", initialLoss, finalLoss)
	}
}

func TestAggregateRejectsDuplicateStaleAndNonFiniteGradients(t *testing.T) {
	model := NewModel(3)
	tokens := []byte("two worker gradient validation")
	shards := make([]Gradient, 2)
	for rank := range shards {
		shard, err := ShardTokens(tokens, 2, rank)
		if err != nil {
			t.Fatal(err)
		}
		shards[rank], err = ComputeGradient("validation", 5, rank, model, shard)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := AggregateGradients(model, "validation", 5, 2, shards); err != nil {
		t.Fatalf("valid gradients were rejected: %v", err)
	}

	duplicate := []Gradient{shards[0], shards[1]}
	duplicate[1].Rank = 0
	if _, err := AggregateGradients(model, "validation", 5, 2, duplicate); err == nil {
		t.Fatal("duplicate worker rank was accepted")
	}

	stale := []Gradient{shards[0], shards[1]}
	stale[1].Step++
	if _, err := AggregateGradients(model, "validation", 5, 2, stale); err == nil {
		t.Fatal("stale step gradient was accepted")
	}

	nonFinite := []Gradient{shards[0], shards[1]}
	nonFinite[0].OutputBias[0] = math.NaN()
	if _, err := AggregateGradients(model, "validation", 5, 2, nonFinite); err == nil {
		t.Fatal("non-finite gradient was accepted")
	}

	if _, err := AggregateGradients(model, "validation", 5, 2, shards[:1]); err == nil {
		t.Fatal("missing worker rank was accepted")
	}
}

func TestApplySGDRejectsStaleModelWithoutPartialMutation(t *testing.T) {
	model := NewModel(18)
	before, err := ModelDigest(model)
	if err != nil {
		t.Fatal(err)
	}
	gradient, err := ComputeGradient("stale-model", 0, 0, model, []byte("training data"))
	if err != nil {
		t.Fatal(err)
	}
	aggregated, err := AggregateGradients(model, "stale-model", 0, 1, []Gradient{gradient})
	if err != nil {
		t.Fatal(err)
	}
	aggregated.ModelSHA256 = strings.Repeat("0", 64)
	if _, err := ApplySGD(&model, aggregated, 0.1, 1.0); err == nil {
		t.Fatal("stale model gradient was accepted")
	}
	after, err := ModelDigest(model)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("model was modified after invalid optimizer input")
	}
}


func TestComputeGradientMatchesFiniteDifference(t *testing.T) {
	model := NewModel(37)
	tokens := []byte{17, 42, 88}
	gradient, err := ComputeGradient("finite-difference", 0, 0, model, tokens)
	if err != nil {
		t.Fatal(err)
	}
	const epsilon = 1e-6
	check := func(name string, target *[]float64, index int, analytical float64) {
		t.Helper()
		plus := copyModel(model)
		minus := copyModel(model)
		switch name {
		case "embedding":
			plus.Embedding[index] += epsilon
			minus.Embedding[index] -= epsilon
		case "output":
			plus.OutputWeight[index] += epsilon
			minus.OutputWeight[index] -= epsilon
		case "bias":
			plus.OutputBias[index] += epsilon
			minus.OutputBias[index] -= epsilon
		default:
			t.Fatalf("unknown parameter tensor %q", name)
		}
		plusLoss, err := EvaluateLoss(plus, tokens)
		if err != nil {
			t.Fatal(err)
		}
		minusLoss, err := EvaluateLoss(minus, tokens)
		if err != nil {
			t.Fatal(err)
		}
		numerical := (plusLoss - minusLoss) / (2 * epsilon)
		requireClose(t, analytical, numerical, 2e-6)
	}

	embeddingIndex := 17*DefaultEmbeddingDim + 4
	check("embedding", &model.Embedding, embeddingIndex, gradient.Embedding[embeddingIndex])
	outputIndex := 4*VocabularySize + 42
	check("output", &model.OutputWeight, outputIndex, gradient.OutputWeight[outputIndex])
	biasIndex := 88
	check("bias", &model.OutputBias, biasIndex, gradient.OutputBias[biasIndex])
}
