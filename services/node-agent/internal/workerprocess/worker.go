package workerprocess

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

const (
	maxWorkerRequestBytes  = 1 << 20
	maxWorkerResponseBytes = 1 << 20
)

type request struct {
	Task   workload.Task   `json:"task"`
	Policy workload.Policy `json:"policy"`
}

type response struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type LimitsAvailability struct {
	Available bool   `json:"available"`
	Backend   string `json:"backend"`
	Note      string `json:"note"`
}

// Availability reports whether this operating system has a supported
// process-isolation backend. The backend still verifies that the requested
// kernel limits can be applied before the worker receives its task.
func Availability() LimitsAvailability {
	return platformAvailability()
}

// Execute starts the built-in workload in a separate OS-managed process.
// The child does not receive its input until resource limits have been
// installed. Platforms that cannot enforce the limits fail closed.
func Execute(ctx context.Context, task workload.Task, policy workload.Policy) (json.RawMessage, error) {
	if ctx == nil {
		return nil, errors.New("worker execution requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !policy.Enabled {
		return nil, errors.New("compute sharing is disabled on this computer")
	}
	if err := workload.ValidatePolicy(policy, runtime.NumCPU(), 0); err != nil {
		return nil, err
	}
	if err := workload.ValidatePayload(task.Kind, task.Payload); err != nil {
		return nil, err
	}
	estimated, err := workload.EstimatedMemoryBytesForWorkers(task, policy.CPUWorkers)
	if err != nil {
		return nil, err
	}
	if estimated > policy.MemoryLimitBytes {
		return nil, fmt.Errorf("task needs %d bytes but this computer allows %d bytes", estimated, policy.MemoryLimitBytes)
	}
	if len(task.ID) != 32 {
		return nil, errors.New("workload task ID is invalid")
	}
	decodedID, err := hex.DecodeString(task.ID)
	if err != nil || len(decodedID) != 16 {
		return nil, errors.New("workload task ID is invalid")
	}
	if availability := Availability(); !availability.Available {
		return nil, fmt.Errorf("OS resource enforcement is unavailable: %s", availability.Note)
	}

	rawRequest, err := json.Marshal(request{Task: task, Policy: policy})
	if err != nil {
		return nil, fmt.Errorf("encode isolated workload request: %w", err)
	}
	if len(rawRequest) > maxWorkerRequestBytes {
		return nil, errors.New("isolated workload request exceeds the size limit")
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate the HomeCluster worker executable: %w", err)
	}
	rawResponse, err := runWorkerCommand(ctx, executable, task.ID, rawRequest, policy)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if len(rawResponse) == 0 || len(rawResponse) > maxWorkerResponseBytes {
		return nil, errors.New("isolated worker returned an empty or oversized response")
	}
	var decoded response
	decoder := json.NewDecoder(bytes.NewReader(rawResponse))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return nil, errors.New("isolated worker returned an invalid response")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("isolated worker response must contain one JSON object")
	}
	if decoded.Error != "" {
		return nil, errors.New(decoded.Error)
	}
	if len(decoded.Result) == 0 || len(decoded.Result) > workload.MaxResultBytes {
		return nil, errors.New("isolated worker did not return a valid workload result")
	}
	return append(json.RawMessage(nil), decoded.Result...), nil
}

// RunChild is only the private worker-run command used by the parent process.
// It accepts one bounded request and executes only workload.Execute's
// allow-listed task types. It never launches a shell or user-supplied code.
func RunChild(input io.Reader, output io.Writer) error {
	raw, err := io.ReadAll(io.LimitReader(input, maxWorkerRequestBytes+1))
	if err != nil {
		return fmt.Errorf("read isolated workload request: %w", err)
	}
	if len(raw) == 0 || len(raw) > maxWorkerRequestBytes {
		return errors.New("isolated workload request is empty or too large")
	}
	var requestValue request
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&requestValue); err != nil {
		return errors.New("isolated workload request is invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("isolated workload request must contain one JSON object")
	}
	if err := workload.ValidatePolicy(requestValue.Policy, runtime.NumCPU(), 0); err != nil {
		return err
	}
	if err := workload.ValidatePayload(requestValue.Task.Kind, requestValue.Task.Payload); err != nil {
		return err
	}
	runtime.GOMAXPROCS(requestValue.Policy.CPUWorkers)
	result, runErr := workload.Execute(context.Background(), requestValue.Task, requestValue.Policy)
	responseValue := response{Result: result}
	if runErr != nil {
		responseValue = response{Error: runErr.Error()}
	}
	encoded, err := json.Marshal(responseValue)
	if err != nil {
		return fmt.Errorf("encode isolated workload response: %w", err)
	}
	if len(encoded) > maxWorkerResponseBytes {
		return errors.New("isolated workload response exceeds the size limit")
	}
	if _, err := output.Write(append(encoded, '\n')); err != nil {
		return fmt.Errorf("write isolated workload response: %w", err)
	}
	return nil
}
