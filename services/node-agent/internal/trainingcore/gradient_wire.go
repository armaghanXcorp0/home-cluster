package trainingcore

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

const (
	GradientWireVersion = 1
	GradientWireMagic = "HCG1"
	MaxGradientHeaderBytes = 8 << 10
	MaxGradientWireBytes = 128 << 10
	gradientTensorValueCount = VocabularySize*DefaultEmbeddingDim +
		DefaultEmbeddingDim*VocabularySize + VocabularySize
	gradientTensorBytes = gradientTensorValueCount * 8
)

type gradientWireHeader struct {
	Version int `json:"version"`
	RunID string `json:"run_id"`
	Step uint64 `json:"step"`
	ModelSHA256 string `json:"model_sha256"`
	Rank int `json:"rank"`
	SampleCount uint64 `json:"sample_count"`
	Loss float64 `json:"loss"`
	EmbeddingValues int `json:"embedding_values"`
	OutputWeightValues int `json:"output_weight_values"`
	OutputBiasValues int `json:"output_bias_values"`
}

// EncodeGradientBinary produces a bounded binary transport payload. Metadata
// is a strict versioned JSON header; tensor values follow as little-endian
// float64 arrays in the fixed order embedding, output weight, output bias.
func EncodeGradientBinary(gradient Gradient) ([]byte, error) {
	if err := validateGradientWireMetadata(gradient); err != nil {
		return nil, err
	}
	if len(gradient.Embedding) != VocabularySize*DefaultEmbeddingDim ||
		len(gradient.OutputWeight) != DefaultEmbeddingDim*VocabularySize ||
		len(gradient.OutputBias) != VocabularySize {
		return nil, errors.New("gradient tensor shapes do not match the built-in model")
	}
	if err := validateGradientValues(gradient.Embedding, gradient.OutputWeight, gradient.OutputBias); err != nil {
		return nil, err
	}
	header, err := json.Marshal(gradientWireHeader{
		Version: GradientWireVersion,
		RunID: gradient.RunID,
		Step: gradient.Step,
		ModelSHA256: gradient.ModelSHA256,
		Rank: gradient.Rank,
		SampleCount: gradient.SampleCount,
		Loss: gradient.Loss,
		EmbeddingValues: len(gradient.Embedding),
		OutputWeightValues: len(gradient.OutputWeight),
		OutputBiasValues: len(gradient.OutputBias),
	})
	if err != nil {
		return nil, fmt.Errorf("encode gradient header: %w", err)
	}
	if len(header) == 0 || len(header) > MaxGradientHeaderBytes {
		return nil, errors.New("gradient header exceeds its size limit")
	}
	total := 8 + len(header) + gradientTensorBytes
	if total > MaxGradientWireBytes {
		return nil, errors.New("gradient payload exceeds its size limit")
	}
	encoded := make([]byte, total)
	copy(encoded[:4], GradientWireMagic)
	binary.LittleEndian.PutUint32(encoded[4:8], uint32(len(header)))
	copy(encoded[8:8+len(header)], header)
	offset := 8 + len(header)
	for _, tensor := range [][]float64{gradient.Embedding, gradient.OutputWeight, gradient.OutputBias} {
		for _, value := range tensor {
			binary.LittleEndian.PutUint64(encoded[offset:offset+8], math.Float64bits(value))
			offset += 8
		}
	}
	return encoded, nil
}

// DecodeGradientBinary rejects unknown header fields, unsupported tensor
// shapes, trailing/truncated bytes, stale numeric encodings and non-finite
// values before returning a gradient to the coordinator.
func DecodeGradientBinary(encoded []byte) (Gradient, error) {
	if len(encoded) < 8 || len(encoded) > MaxGradientWireBytes {
		return Gradient{}, errors.New("gradient payload is empty, truncated or oversized")
	}
	if string(encoded[:4]) != GradientWireMagic {
		return Gradient{}, errors.New("gradient payload magic is invalid")
	}
	headerLength := int(binary.LittleEndian.Uint32(encoded[4:8]))
	if headerLength < 1 || headerLength > MaxGradientHeaderBytes || 8+headerLength > len(encoded) {
		return Gradient{}, errors.New("gradient header length is invalid")
	}
	var header gradientWireHeader
	if err := decodeSingleJSON(encoded[8:8+headerLength], &header); err != nil {
		return Gradient{}, fmt.Errorf("gradient header is invalid: %w", err)
	}
	if header.Version != GradientWireVersion {
		return Gradient{}, fmt.Errorf("unsupported gradient wire version %d", header.Version)
	}
	if header.EmbeddingValues != VocabularySize*DefaultEmbeddingDim ||
		header.OutputWeightValues != DefaultEmbeddingDim*VocabularySize ||
		header.OutputBiasValues != VocabularySize {
		return Gradient{}, errors.New("gradient header tensor sizes do not match the built-in model")
	}
	expected := 8 + headerLength + gradientTensorBytes
	if len(encoded) != expected {
		return Gradient{}, errors.New("gradient payload length does not match its tensor shapes")
	}
	gradient := Gradient{
		RunID: header.RunID,
		Step: header.Step,
		ModelSHA256: header.ModelSHA256,
		Rank: header.Rank,
		SampleCount: header.SampleCount,
		Loss: header.Loss,
		Embedding: make([]float64, header.EmbeddingValues),
		OutputWeight: make([]float64, header.OutputWeightValues),
		OutputBias: make([]float64, header.OutputBiasValues),
	}
	if err := validateGradientWireMetadata(gradient); err != nil {
		return Gradient{}, err
	}
	offset := 8 + headerLength
	for _, tensor := range [][]float64{gradient.Embedding, gradient.OutputWeight, gradient.OutputBias} {
		for index := range tensor {
			value := math.Float64frombits(binary.LittleEndian.Uint64(encoded[offset:offset+8]))
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return Gradient{}, errors.New("gradient payload contains a non-finite tensor value")
			}
			tensor[index] = value
			offset += 8
		}
	}
	return gradient, nil
}

func validateGradientWireMetadata(gradient Gradient) error {
	if err := validateRunID(gradient.RunID); err != nil {
		return err
	}
	if gradient.Rank < 0 || gradient.Rank >= MaxWorldSize {
		return errors.New("gradient worker rank is outside the supported range")
	}
	if gradient.SampleCount == 0 || gradient.SampleCount > MaxDatasetBytes-1 {
		return errors.New("gradient sample count is outside the supported range")
	}
	if !validSHA256(gradient.ModelSHA256) {
		return errors.New("gradient model digest is invalid")
	}
	if !finite(gradient.Loss) || gradient.Loss < 0 {
		return errors.New("gradient loss is invalid")
	}
	return nil
}
