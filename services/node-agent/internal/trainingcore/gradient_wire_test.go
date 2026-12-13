package trainingcore

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

func sampleWireGradient(t *testing.T) Gradient {
	t.Helper()
	model := NewModel(73)
	gradient, err := ComputeGradient("wire-format-test", 9, 2, model, []byte("gradient transport"))
	if err != nil {
		t.Fatal(err)
	}
	return gradient
}

func TestGradientBinaryRoundTripIsLossless(t *testing.T) {
	want := sampleWireGradient(t)
	encoded, err := EncodeGradientBinary(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > MaxGradientWireBytes {
		t.Fatalf("encoded gradient size %d exceeds the limit", len(encoded))
	}
	got, err := DecodeGradientBinary(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("gradient binary round trip changed metadata or tensor values")
	}
}

func TestGradientBinaryRejectsMalformedPayloads(t *testing.T) {
	valid, err := EncodeGradientBinary(sampleWireGradient(t))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		raw  []byte
	}{
		{name: "empty", raw: nil},
		{name: "truncated", raw: valid[:len(valid)-1]},
		{name: "bad magic", raw: append([]byte("BAD!"), valid[4:]...)},
		{name: "oversized", raw: make([]byte, MaxGradientWireBytes+1)},
		{name: "invalid header length", raw: append([]byte(nil), valid[:8]...)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := DecodeGradientBinary(test.raw); err == nil {
				t.Fatal("malformed gradient payload was accepted")
			}
		})
	}
}

func TestGradientBinaryRejectsNonFiniteTensorValues(t *testing.T) {
	encoded, err := EncodeGradientBinary(sampleWireGradient(t))
	if err != nil {
		t.Fatal(err)
	}
	headerLength := int(binary.LittleEndian.Uint32(encoded[4:8]))
	firstTensorValue := 8 + headerLength
	binary.LittleEndian.PutUint64(encoded[firstTensorValue:firstTensorValue+8], math.Float64bits(math.NaN()))
	if _, err := DecodeGradientBinary(encoded); err == nil {
		t.Fatal("gradient with a NaN tensor value was accepted")
	}
}

	header = append(header[:len(header)-1], []byte(",\\\"UnknownHeader\\\":true}")...)
	gradient := sampleWireGradient(t)
	header, err := json.Marshal(gradientWireHeader{
		Version:             GradientWireVersion,
		RunID:               gradient.RunID,
		Step:                gradient.Step,
		ModelSHA256:         gradient.ModelSHA256,
		Rank:                gradient.Rank,
		SampleCount:         gradient.SampleCount,
		Loss:                gradient.Loss,
		EmbeddingValues:     len(gradient.Embedding),
		OutputWeightValues:  len(gradient.OutputWeight),
		OutputBiasValues:    len(gradient.OutputBias),
	})
	if err != nil {
		t.Fatal(err)
	}
	header = append(header[:len(header)-1], []byte(\`,\"UnknownHeader\":true}\`)...)
	encoded := make([]byte, 8+len(header)+gradientTensorBytes)
	copy(encoded[:4], GradientWireMagic)
	binary.LittleEndian.PutUint32(encoded[4:8], uint32(len(header)))
	copy(encoded[8:], header)
	if _, err := DecodeGradientBinary(encoded); err == nil {
		t.Fatal("gradient header with an unknown field was accepted")
	}
}

func TestGradientBinaryRejectsBadMetadata(t *testing.T) {
	gradient := sampleWireGradient(t)
	gradient.ModelSHA256 = "not-a-digest"
	if _, err := EncodeGradientBinary(gradient); err == nil {
		t.Fatal("gradient with malformed model digest was encoded")
	}
	gradient = sampleWireGradient(t)
	gradient.Rank = MaxWorldSize
	if _, err := EncodeGradientBinary(gradient); err == nil {
		t.Fatal("gradient with out-of-range rank was encoded")
	}
}
