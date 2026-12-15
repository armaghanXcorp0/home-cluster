package trainingcore

import (
	"bytes"
	"math"
	"testing"
)

func TestBuildShuffledBytePairsIsDeterministicAndCoversEverySample(t *testing.T) {
	tokens := []byte("the quick brown fox jumps over the lazy dog; every byte pair belongs to this epoch.")
	first, err := BuildShuffledBytePairs(tokens, 73, 0)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := BuildShuffledBytePairs(tokens, 73, 0)
	if err != nil {
		t.Fatal(err)
	}
	nextEpoch, err := BuildShuffledBytePairs(tokens, 73, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, repeated) {
		t.Fatal("the same run seed and epoch did not reproduce the same shuffle")
	}
	if bytes.Equal(first, nextEpoch) {
		t.Fatal("a later epoch reused the exact same sample order")
	}
	if len(first) != 2*(len(tokens)-1) {
		t.Fatalf("packed sample count = %d, want %d", len(first)/2, len(tokens)-1)
	}

	counts := make(map[[2]byte]int)
	for index := 0; index < len(tokens)-1; index++ {
		counts[[2]byte{tokens[index], tokens[index+1]}]++
	}
	for index := 0; index < len(first); index += 2 {
		pair := [2]byte{first[index], first[index+1]}
		counts[pair]--
	}
	for pair, remaining := range counts {
		if remaining != 0 {
			t.Fatalf("sample %v occurred with an incorrect count: remaining=%d", pair, remaining)
		}
	}
}

func TestShardPackedBytePairsIsBalancedAndLossless(t *testing.T) {
	tokens := []byte("shards must keep context target pairs together across all workers")
	pairs, err := BuildShuffledBytePairs(tokens, 19, 4)
	if err != nil {
		t.Fatal(err)
	}
	var joined []byte
	total := 0
	for rank := 0; rank < 4; rank++ {
		shard, err := ShardPackedBytePairs(pairs, 4, rank)
		if err != nil {
			t.Fatal(err)
		}
		if len(shard)%2 != 0 || len(shard) == 0 {
			t.Fatalf("rank %d received a malformed or empty shard", rank)
		}
		joined = append(joined, shard...)
		total += len(shard) / 2
	}
	if !bytes.Equal(joined, pairs) {
		t.Fatal("rank shards did not reconstruct the shuffled epoch in rank order")
	}
	if total != len(tokens)-1 {
		t.Fatalf("shards cover %d samples, want %d", total, len(tokens)-1)
	}
	if _, err := ShardPackedBytePairs(pairs, 4, 4); err == nil {
		t.Fatal("out-of-range rank was accepted")
	}
	if _, err := ShardPackedBytePairs([]byte{1, 2, 3}, 1, 0); err == nil {
		t.Fatal("odd-length pair payload was accepted")
	}
}

func TestPackedPairGradientMatchesSequentialReference(t *testing.T) {
	tokens := []byte("same samples, represented as explicit context and target pairs")
	pairs := make([]byte, 0, 2*(len(tokens)-1))
	for index := 0; index < len(tokens)-1; index++ {
		pairs = append(pairs, tokens[index], tokens[index+1])
	}
	model := NewModel(97)
	legacy, err := ComputeGradient("pair-reference", 6, 0, model, tokens)
	if err != nil {
		t.Fatal(err)
	}
	fromPairs, err := ComputeGradientFromPackedBytePairs("pair-reference", 6, 0, model, pairs)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.SampleCount != fromPairs.SampleCount || legacy.ModelSHA256 != fromPairs.ModelSHA256 || legacy.Loss != fromPairs.Loss {
		t.Fatalf("gradient metadata/loss differs: legacy=%+v pairs=%+v", legacy, fromPairs)
	}
	for _, tensors := range [][2][]float64{{legacy.Embedding, fromPairs.Embedding}, {legacy.OutputWeight, fromPairs.OutputWeight}, {legacy.OutputBias, fromPairs.OutputBias}} {
		for index := range tensors[0] {
			if tensors[0][index] != tensors[1][index] {
				t.Fatalf("parameter gradient %d differs: %g != %g", index, tensors[0][index], tensors[1][index])
			}
		}
	}
}

func TestPackedPairGradientLocalParallelismMatchesSerial(t *testing.T) {
	tokens := bytes.Repeat([]byte("parallel gradients must be sample weighted and deterministic "), 5)
	pairs, err := BuildShuffledBytePairs(tokens, 11, 2)
	if err != nil {
		t.Fatal(err)
	}
	model := NewModel(112)
	serial, err := ComputeGradientFromPackedBytePairs("parallel-pairs", 3, 1, model, pairs)
	if err != nil {
		t.Fatal(err)
	}
	parallel, err := ComputeGradientFromPackedBytePairsWithWorkers("parallel-pairs", 3, 1, model, pairs, 4)
	if err != nil {
		t.Fatal(err)
	}
	if serial.SampleCount != parallel.SampleCount || serial.ModelSHA256 != parallel.ModelSHA256 || math.Abs(serial.Loss-parallel.Loss) > 1e-10 {
		t.Fatalf("parallel metadata/loss differs: serial=%+v parallel=%+v", serial, parallel)
	}
	for _, tensors := range [][2][]float64{{serial.Embedding, parallel.Embedding}, {serial.OutputWeight, parallel.OutputWeight}, {serial.OutputBias, parallel.OutputBias}} {
		for index := range tensors[0] {
			if math.Abs(tensors[0][index]-tensors[1][index]) > 1e-10 {
				t.Fatalf("parallel gradient %d differs: %g != %g", index, tensors[0][index], tensors[1][index])
			}
		}
	}
}


func TestDocumentCorpusSeparatesDocumentsWithoutCrossBoundaryPairs(t *testing.T) {
	input := []byte("alpha βeta\ncontinued paragraph\n\nsecond document\n\nthird sample")
	corpus, err := BuildDocumentCorpus(input)
	if err != nil { t.Fatal(err) }
	parts := bytes.Split(corpus, []byte{DocumentBoundaryByte})
	if len(parts) != 3 { t.Fatalf("got %d documents, want 3", len(parts)) }
	wantSamples := 0
	for _, part := range parts {
		if len(part) == 0 { t.Fatal("empty document was retained") }
		wantSamples += len(part)-1
	}
	if got := CountBytePairSamples(corpus); got != wantSamples {
		t.Fatalf("sample count = %d, want %d", got, wantSamples)
	}
	pairs, err := BuildShuffledBytePairs(corpus, 17, 9)
	if err != nil { t.Fatal(err) }
	if len(pairs) != wantSamples*2 { t.Fatalf("pair bytes = %d, want %d", len(pairs), wantSamples*2) }
	for index:=0; index<len(pairs); index+=2 {
		if pairs[index] == DocumentBoundaryByte || pairs[index+1] == DocumentBoundaryByte {
			t.Fatalf("document marker leaked into sample %d", index/2)
		}
	}
}

func TestDocumentCorpusIsCanonicalAndRejectsInvalidInput(t *testing.T) {
	first, err := BuildDocumentCorpus([]byte("first document\r\n\r\nsecond document"))
	if err != nil { t.Fatal(err) }
	second, err := BuildDocumentCorpus([]byte("first document\n\nsecond document"))
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(first, second) { t.Fatal("CRLF and LF did not produce the same canonical corpus") }
	for _, invalid := range [][]byte{[]byte("\n\n  \r\n"), {0xff,0xfe,0xfd}, []byte("x")} {
		if _, err := BuildDocumentCorpus(invalid); err == nil {
			t.Errorf("invalid document input %q was accepted", invalid)
		}
	}
}

func TestDocumentBoundariesDoNotChangeSingleDocumentSampleCount(t *testing.T) {
	legacy := []byte("legacy single-document stream remains unchanged")
	if got := CountBytePairSamples(legacy); got != len(legacy)-1 {
		t.Fatalf("single-document sample count = %d, want %d", got, len(legacy)-1)
	}
	corpus := append(append([]byte("abc"), DocumentBoundaryByte), []byte("xyz")...)
	if got := CountBytePairSamples(corpus); got != 4 {
		t.Fatalf("document-separated sample count = %d, want 4", got)
	}
}
