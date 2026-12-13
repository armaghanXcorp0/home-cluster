package workload

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"time"
)

const (
	KindMatrixMultiply = "matrix-multiply"

	StatusQueued          = "queued"
	StatusRunning         = "running"
	StatusCompleted       = "completed"
	StatusFailed          = "failed"
	StatusCancelled       = "cancelled"
	StatusCancelRequested = "cancel_requested"

	MaxPayloadBytes = 16 << 10
	MaxResultBytes  = 64 << 10
	MaxMatrixSize   = 128
	MaxTaskHistory  = 512
	MaxAttempts     = 3
	LeaseDuration   = 2 * time.Minute
	MinimumMemory   = 64 << 20
)

type Policy struct {
	Enabled          bool      `json:"enabled"`
	CPUWorkers       int       `json:"cpu_workers"`
	MemoryLimitBytes uint64    `json:"memory_limit_bytes"`
	UpdatedAtUTC     time.Time `json:"updated_at_utc,omitempty"`
}

type MatrixMultiplyPayload struct {
	Size int   `json:"size"`
	Seed int64 `json:"seed"`
}

type MatrixMultiplyResult struct {
	Size       int    `json:"size"`
	SHA256     string `json:"sha256"`
	Operations uint64 `json:"operations"`
	Verified   bool   `json:"verified"`
}

type Task struct {
	ID               string          `json:"id"`
	Kind             string          `json:"kind"`
	Payload          json.RawMessage `json:"payload"`
	Status           string          `json:"status"`
	CreatedAtUTC     time.Time       `json:"created_at_utc"`
	UpdatedAtUTC     time.Time       `json:"updated_at_utc"`
	AssignedDeviceID string          `json:"assigned_device_id,omitempty"`
	LeaseExpiresAt   time.Time       `json:"lease_expires_at_utc,omitempty"`
	Attempts         int             `json:"attempts"`
	Result           json.RawMessage `json:"result,omitempty"`
	Error            string          `json:"error,omitempty"`
}

type Completion struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type ClaimRequest struct {
	CPUWorkers       int    `json:"cpu_workers"`
	MemoryLimitBytes uint64 `json:"memory_limit_bytes"`
}

func DefaultPolicy() Policy {
	return Policy{Enabled: false, CPUWorkers: 1, MemoryLimitBytes: MinimumMemory}
}

func NewTask(kind string, payload json.RawMessage, now time.Time) (Task, error) {
	if err := ValidatePayload(kind, payload); err != nil {
		return Task{}, err
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return Task{}, fmt.Errorf("generate workload ID: %w", err)
	}
	if now.IsZero() {
		now = time.Now()
	}
	return Task{
		ID: hex.EncodeToString(idBytes),
		Kind: kind,
		Payload: append(json.RawMessage(nil), payload...),
		Status: StatusQueued,
		CreatedAtUTC: now.UTC(),
		UpdatedAtUTC: now.UTC(),
	}, nil
}

func ValidatePayload(kind string, payload json.RawMessage) error {
	if len(payload) == 0 || len(payload) > MaxPayloadBytes {
		return errors.New("workload payload is empty or exceeds the size limit")
	}
	switch kind {
	case KindMatrixMultiply:
		var input MatrixMultiplyPayload
		decoder := json.NewDecoder(bytes.NewReader(payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			return errors.New("matrix workload payload is invalid")
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			return errors.New("matrix workload payload must contain one JSON object")
		}
		if input.Size < 8 || input.Size > MaxMatrixSize {
			return fmt.Errorf("matrix size must be between 8 and %d", MaxMatrixSize)
		}
		if input.Seed < -1_000_000_000 || input.Seed > 1_000_000_000 {
			return errors.New("matrix seed must be between -1000000000 and 1000000000")
		}
		return nil
	default:
		return fmt.Errorf("unsupported workload kind %q", kind)
	}
}

func EstimatedMemoryBytes(task Task) (uint64, error) {
	if err := ValidatePayload(task.Kind, task.Payload); err != nil {
		return 0, err
	}
	switch task.Kind {
	case KindMatrixMultiply:
		var input MatrixMultiplyPayload
		if err := json.Unmarshal(task.Payload, &input); err != nil {
			return 0, errors.New("matrix workload payload is invalid")
		}
		cells := uint64(input.Size) * uint64(input.Size)
		// The runner stores one output matrix and accounts for bounded runtime
		// overhead. Input matrices are generated on demand, not materialized.
		return cells*8 + (8 << 20), nil
	default:
		return 0, errors.New("unsupported workload kind")
	}
}

func ValidatePolicy(policy Policy, logicalProcessors int, availableMemory uint64) error {
	if !policy.Enabled {
		return nil
	}
	if logicalProcessors < 1 {
		logicalProcessors = runtime.NumCPU()
	}
	if policy.CPUWorkers < 1 || policy.CPUWorkers > logicalProcessors || policy.CPUWorkers > 64 {
		return fmt.Errorf("CPU workers must be between 1 and %d", min(logicalProcessors, 64))
	}
	if policy.MemoryLimitBytes < MinimumMemory {
		return fmt.Errorf("memory limit must be at least %d bytes", MinimumMemory)
	}
	if availableMemory > 0 && policy.MemoryLimitBytes > availableMemory*80/100 {
		return errors.New("memory limit must leave at least 20 percent of currently available RAM unused")
	}
	return nil
}

// Execute runs only an allow-listed built-in task. The worker never evaluates
// user-supplied code, invokes a shell, or launches an uploaded executable.
func Execute(ctx context.Context, task Task, policy Policy) (json.RawMessage, error) {
	if err := ValidatePayload(task.Kind, task.Payload); err != nil {
		return nil, err
	}
	if !policy.Enabled {
		return nil, errors.New("compute sharing is disabled on this computer")
	}
	if policy.CPUWorkers < 1 || policy.CPUWorkers > 64 {
		return nil, errors.New("CPU worker limit is invalid")
	}
	requiredMemory, err := EstimatedMemoryBytes(task)
	if err != nil {
		return nil, err
	}
	if requiredMemory > policy.MemoryLimitBytes {
		return nil, fmt.Errorf("task needs %d bytes but this computer allows %d bytes", requiredMemory, policy.MemoryLimitBytes)
	}
	switch task.Kind {
	case KindMatrixMultiply:
		return executeMatrixMultiply(ctx, task.Payload, policy.CPUWorkers)
	default:
		return nil, errors.New("unsupported workload kind")
	}
}

func executeMatrixMultiply(ctx context.Context, payload json.RawMessage, workers int) (json.RawMessage, error) {
	var input MatrixMultiplyPayload
	if err := json.Unmarshal(payload, &input); err != nil {
		return nil, errors.New("matrix workload payload is invalid")
	}
	if err := ValidatePayload(KindMatrixMultiply, payload); err != nil {
		return nil, err
	}
	size := input.Size
	if workers > size {
		workers = size
	}
	values := make([]uint64, size*size)
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(firstRow int) {
			defer wg.Done()
			for row := firstRow; row < size; row += workers {
				if err := ctx.Err(); err != nil {
					errCh <- err
					return
				}
				for col := 0; col < size; col++ {
					sum := 0.0
					for k := 0; k < size; k++ {
						if k&255 == 0 {
							if err := ctx.Err(); err != nil {
								errCh <- err
								return
							}
						}
						left := matrixValue(input.Seed, row, k, 0)
						right := matrixValue(input.Seed, k, col, 1)
						sum += left * right
					}
					values[row*size+col] = math.Float64bits(sum)
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return nil, err
		}
	}

	hash := sha256.New()
	var encoded [8]byte
	for _, value := range values {
		binary.LittleEndian.PutUint64(encoded[:], value)
		_, _ = hash.Write(encoded[:])
	}
	result := MatrixMultiplyResult{
		Size: size,
		SHA256: hex.EncodeToString(hash.Sum(nil)),
		Operations: uint64(size) * uint64(size) * uint64(2*size-1),
		Verified: true,
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return raw, nil
}


func VerifyResult(task Task, raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > MaxResultBytes {
		return errors.New("workload result is empty or too large")
	}
	if err := ValidatePayload(task.Kind, task.Payload); err != nil {
		return err
	}
	if task.Kind != KindMatrixMultiply {
		return errors.New("no verifier is available for this workload kind")
	}
	var received MatrixMultiplyResult
	if err := json.Unmarshal(raw, &received); err != nil {
		return errors.New("matrix workload result is invalid")
	}
	if !received.Verified || len(received.SHA256) != 64 {
		return errors.New("matrix workload result is missing its output digest")
	}
	if _, err := hex.DecodeString(received.SHA256); err != nil {
		return errors.New("matrix workload result digest is malformed")
	}
	expectedRaw, err := executeMatrixMultiply(context.Background(), task.Payload, 1)
	if err != nil {
		return fmt.Errorf("recompute expected matrix result: %w", err)
	}
	var expected MatrixMultiplyResult
	if err := json.Unmarshal(expectedRaw, &expected); err != nil {
		return errors.New("could not decode the controller verification result")
	}
	if received.Size != expected.Size || received.Operations != expected.Operations || received.SHA256 != expected.SHA256 {
		return errors.New("worker output did not match the controller's deterministic verification")
	}
	return nil
}

func matrixValue(seed int64, row, col, stream int) float64 {
	value := (seed + int64(row*131+col*17+stream*997)) % 1009
	if value < 0 {
		value += 1009
	}
	return float64(value-504) / 504.0
}
