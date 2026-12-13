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
	"sort"
	"sync"
	"time"
)

const (
	KindMatrixMultiply = "matrix-multiply"
	KindTinyByteLMGradient = "tiny-byte-lm-gradient"
	MatrixShardRows = 8

	StatusQueued          = "queued"
	StatusRunning         = "running"
	StatusCompleted       = "completed"
	StatusFailed          = "failed"
	StatusCancelled       = "cancelled"
	StatusCancelRequested = "cancel_requested"

	MaxPayloadBytes = 512 << 10
	MaxResultBytes  = 512 << 10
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
	Size     int   `json:"size"`
	Seed     int64 `json:"seed"`
	RowStart int   `json:"row_start,omitempty"`
	RowEnd   int   `json:"row_end,omitempty"`
}

type MatrixMultiplyResult struct {
	Size       int      `json:"size"`
	RowStart   int      `json:"row_start"`
	RowEnd     int      `json:"row_end"`
	SHA256     string   `json:"sha256"`
	Operations uint64   `json:"operations"`
	Values     []uint64 `json:"values"`
	Verified   bool     `json:"verified"`
}

type Task struct {
	ID               string          `json:"id"`
	BatchID          string          `json:"batch_id,omitempty"`
	Kind             string          `json:"kind"`
	Payload          json.RawMessage `json:"payload"`
	Status           string          `json:"status"`
	CreatedAtUTC     time.Time       `json:"created_at_utc"`
	UpdatedAtUTC     time.Time       `json:"updated_at_utc"`
	AssignedDeviceID string          `json:"assigned_device_id,omitempty"`
	AssignedController bool          `json:"assigned_controller,omitempty"`
	CompletedDeviceID string          `json:"completed_device_id,omitempty"`
	CompletedController bool          `json:"completed_controller,omitempty"`
	LeaseExpiresAt   time.Time       `json:"lease_expires_at_utc,omitempty"`
	Attempts         int             `json:"attempts"`
	Result           json.RawMessage `json:"result,omitempty"`
	Error            string          `json:"error,omitempty"`
}

type MatrixBatchSummary struct {
	BatchID          string    `json:"batch_id"`
	Size             int       `json:"size"`
	Seed             int64     `json:"seed"`
	TotalShards      int       `json:"total_shards"`
	CompletedShards  int       `json:"completed_shards"`
	Status           string    `json:"status"`
	AggregateSHA256  string    `json:"aggregate_sha256,omitempty"`
	Operations       uint64    `json:"operations"`
	CreatedAtUTC     time.Time `json:"created_at_utc"`
	UpdatedAtUTC     time.Time `json:"updated_at_utc"`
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

func newRandomID() (string, error) {
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return "", fmt.Errorf("generate workload ID: %w", err)
	}
	return hex.EncodeToString(idBytes), nil
}

func NewTask(kind string, payload json.RawMessage, now time.Time) (Task, error) {
	if err := ValidatePayload(kind, payload); err != nil {
		return Task{}, err
	}
	id, err := newRandomID()
	if err != nil {
		return Task{}, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	return Task{
		ID: id, Kind: kind,
		Payload: append(json.RawMessage(nil), payload...),
		Status: StatusQueued,
		CreatedAtUTC: now.UTC(),
		UpdatedAtUTC: now.UTC(),
	}, nil
}

// NewMatrixBatch splits one deterministic matrix output into independent,
// fixed-size row shards. Different LAN workers can calculate these shards at
// the same time; the controller later verifies and joins their ordered output.
func NewMatrixBatch(size int, seed int64, now time.Time) ([]Task, error) {
	if size < 8 || size > MaxMatrixSize {
		return nil, fmt.Errorf("matrix size must be between 8 and %d", MaxMatrixSize)
	}
	if seed < -1_000_000_000 || seed > 1_000_000_000 {
		return nil, errors.New("matrix seed must be between -1000000000 and 1000000000")
	}
	batchID, err := newRandomID()
	if err != nil {
		return nil, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	tasks := make([]Task, 0, (size+MatrixShardRows-1)/MatrixShardRows)
	for start := 0; start < size; start += MatrixShardRows {
		end := min(start+MatrixShardRows, size)
		payload, err := json.Marshal(MatrixMultiplyPayload{
			Size: size, Seed: seed, RowStart: start, RowEnd: end,
		})
		if err != nil {
			return nil, fmt.Errorf("encode matrix shard: %w", err)
		}
		task, err := NewTask(KindMatrixMultiply, payload, now)
		if err != nil {
			return nil, err
		}
		task.BatchID = batchID
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func matrixBounds(input MatrixMultiplyPayload) (int, int, error) {
	start, end := input.RowStart, input.RowEnd
	if start == 0 && end == 0 {
		end = input.Size
	}
	if start < 0 || end <= start || end > input.Size {
		return 0, 0, errors.New("matrix row range is invalid")
	}
	return start, end, nil
}

func ValidatePayload(kind string, payload json.RawMessage) error {
	if len(payload) == 0 || len(payload) > MaxPayloadBytes {
		return errors.New("workload payload is empty or exceeds the size limit")
	}
	switch kind {
	case KindTinyByteLMGradient:
		return validateTinyByteLMGradientPayload(payload)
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
		if _, _, err := matrixBounds(input); err != nil {
			return err
		}
		return nil
	default:
		return fmt.Errorf("unsupported workload kind %q", kind)
	}
}

func EstimatedMemoryBytes(task Task) (uint64, error) {
	return EstimatedMemoryBytesForWorkers(task, 1)
}

// EstimatedMemoryBytesForWorkers includes per-thread gradient buffers when
// a node allocates multiple CPU workers to one local training rank.
func EstimatedMemoryBytesForWorkers(task Task, workers int) (uint64, error) {
	if err := ValidatePayload(task.Kind, task.Payload); err != nil {
		return 0, err
	}
	switch task.Kind {
	case KindTinyByteLMGradient:
		return estimateTinyByteLMGradientMemory(task.Payload, workers)
	case KindMatrixMultiply:
		var input MatrixMultiplyPayload
		if err := json.Unmarshal(task.Payload, &input); err != nil {
			return 0, errors.New("matrix workload payload is invalid")
		}
		start, end, err := matrixBounds(input)
		if err != nil {
			return 0, err
		}
		cells := uint64(end-start) * uint64(input.Size)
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

// Execute runs only an allow-listed built-in task. It never evaluates user
// code, invokes a shell, or launches an uploaded executable.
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
	requiredMemory, err := EstimatedMemoryBytesForWorkers(task, policy.CPUWorkers)
	if err != nil {
		return nil, err
	}
	if requiredMemory > policy.MemoryLimitBytes {
		return nil, fmt.Errorf("task needs %d bytes but this computer allows %d bytes", requiredMemory, policy.MemoryLimitBytes)
	}
	switch task.Kind {
	case KindTinyByteLMGradient:
		return executeTinyByteLMGradient(ctx, task.Payload, policy.CPUWorkers)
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
	start, end, err := matrixBounds(input)
	if err != nil {
		return nil, err
	}
	rowCount := end-start
	if workers > rowCount {
		workers = rowCount
	}
	values := make([]uint64, rowCount*input.Size)
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(firstOffset int) {
			defer wg.Done()
			for offset := firstOffset; offset < rowCount; offset += workers {
				if err := ctx.Err(); err != nil {
					errCh <- err
					return
				}
				row := start+offset
				for col := 0; col < input.Size; col++ {
					sum := 0.0
					for k := 0; k < input.Size; k++ {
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
					values[offset*input.Size+col] = math.Float64bits(sum)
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
		Size: input.Size, RowStart: start, RowEnd: end,
		SHA256: hex.EncodeToString(hash.Sum(nil)),
		Operations: uint64(rowCount)*uint64(input.Size)*uint64(2*input.Size-1),
		Values: values, Verified: true,
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxResultBytes {
		return nil, errors.New("matrix shard output exceeds the result size limit")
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
	if task.Kind == KindTinyByteLMGradient {
		return verifyTinyByteLMGradient(task.Payload, raw)
	}
	if task.Kind != KindMatrixMultiply {
		return errors.New("no verifier is available for this workload kind")
	}
	var received MatrixMultiplyResult
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&received); err != nil {
		return errors.New("matrix workload result is invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("matrix workload result must contain one JSON object")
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
	if received.Size != expected.Size || received.RowStart != expected.RowStart ||
		received.RowEnd != expected.RowEnd || received.Operations != expected.Operations ||
		received.SHA256 != expected.SHA256 || len(received.Values) != len(expected.Values) {
		return errors.New("worker output did not match the controller's deterministic verification")
	}
	for i := range expected.Values {
		if received.Values[i] != expected.Values[i] {
			return errors.New("worker output matrix values did not match controller verification")
		}
	}
	return nil
}

// SummarizeMatrixBatches combines fully verified row shards in row order. The
// digest is over the entire result matrix, not an order-dependent list of
// per-worker digest strings.
func SummarizeMatrixBatches(tasks []Task) []MatrixBatchSummary {
	groups := make(map[string][]Task)
	for _, task := range tasks {
		if task.BatchID != "" && task.Kind == KindMatrixMultiply {
			groups[task.BatchID] = append(groups[task.BatchID], task)
		}
	}
	summaries := make([]MatrixBatchSummary, 0, len(groups))
	for batchID, items := range groups {
		sort.Slice(items, func(i, j int) bool {
			var a, b MatrixMultiplyPayload
			_ = json.Unmarshal(items[i].Payload, &a)
			_ = json.Unmarshal(items[j].Payload, &b)
			return a.RowStart < b.RowStart
		})
		var first MatrixMultiplyPayload
		_ = json.Unmarshal(items[0].Payload, &first)
		summary := MatrixBatchSummary{
			BatchID: batchID, Size: first.Size, Seed: first.Seed,
			TotalShards: len(items), Status: StatusQueued,
			CreatedAtUTC: items[0].CreatedAtUTC, UpdatedAtUTC: items[0].UpdatedAtUTC,
		}
		hasRunning, hasCancelRequest := false, false
		for _, task := range items {
			if task.CreatedAtUTC.Before(summary.CreatedAtUTC) { summary.CreatedAtUTC = task.CreatedAtUTC }
			if task.UpdatedAtUTC.After(summary.UpdatedAtUTC) { summary.UpdatedAtUTC = task.UpdatedAtUTC }
			switch task.Status {
			case StatusFailed:
				summary.Status = StatusFailed
			case StatusCancelled:
				if summary.Status != StatusFailed { summary.Status = StatusCancelled }
			case StatusCancelRequested:
				hasCancelRequest = true
			case StatusRunning:
				hasRunning = true
			case StatusCompleted:
				summary.CompletedShards++
			}
		}
		if summary.Status != StatusFailed && summary.Status != StatusCancelled {
			if hasCancelRequest {
				summary.Status = StatusCancelRequested
			} else if hasRunning {
				summary.Status = StatusRunning
			}
		}

		if summary.Status != StatusFailed && summary.Status != StatusCancelled && summary.CompletedShards == summary.TotalShards {
			hash := sha256.New()
			var encoded [8]byte
			nextRow := 0
			valid := true
			for _, task := range items {
				var payload MatrixMultiplyPayload
				var output MatrixMultiplyResult
				if json.Unmarshal(task.Payload, &payload) != nil || json.Unmarshal(task.Result, &output) != nil {
					valid = false
					break
				}
				start, end, boundsErr := matrixBounds(payload)
				if boundsErr != nil || start != nextRow || payload.Size != first.Size || payload.Seed != first.Seed ||
					output.Size != first.Size || output.RowStart != start || output.RowEnd != end ||
					len(output.Values) != (end-start)*first.Size || !output.Verified {
					valid = false
					break
				}
				shardHash := sha256.New()
				for _, value := range output.Values {
					binary.LittleEndian.PutUint64(encoded[:], value)
					_, _ = shardHash.Write(encoded[:])
					_, _ = hash.Write(encoded[:])
				}
				if output.SHA256 != hex.EncodeToString(shardHash.Sum(nil)) ||
					output.Operations != uint64(end-start)*uint64(first.Size)*uint64(2*first.Size-1) {
					valid = false
					break
				}
				nextRow = end
				summary.Operations += output.Operations
			}
			if valid && nextRow == first.Size {
				summary.Status = StatusCompleted
				summary.AggregateSHA256 = hex.EncodeToString(hash.Sum(nil))
			} else {
				summary.Status = StatusFailed
			}
		}
		summaries = append(summaries, summary)
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].CreatedAtUTC.After(summaries[j].CreatedAtUTC)
	})
	return summaries
}

func matrixValue(seed int64, row, col, stream int) float64 {
	value := (seed + int64(row*131+col*17+stream*997)) % 1009
	if value < 0 {
		value += 1009
	}
	return float64(value-504) / 504.0
}
