//go:build windows

package workerprocess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

const (
	jobInfoExtendedLimitInformation = 9
	jobInfoCPURateControlInformation = 15

	jobObjectLimitActiveProcess  = 0x00000008
	jobObjectLimitProcessMemory  = 0x00000100
	jobObjectLimitKillOnJobClose = 0x00002000

	jobObjectCPURateControlEnable  = 0x1
	jobObjectCPURateControlHardCap = 0x4

	maxWorkerStdoutBytes = maxWorkerResponseBytes + 1
)

var (
	kernel32Worker                 = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW           = kernel32Worker.NewProc("CreateJobObjectW")
	procSetInformationJobObject    = kernel32Worker.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject   = kernel32Worker.NewProc("AssignProcessToJobObject")
)

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type jobObjectCPURateControlInformation struct {
	ControlFlags uint32
	CPURate      uint32
}

func platformAvailability() LimitsAvailability {
	job, _, callErr := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return LimitsAvailability{
			Available: false,
			Backend:   "Windows Job Object",
			Note:      windowsCallError("CreateJobObjectW", callErr).Error(),
		}
	}
	defer syscall.CloseHandle(syscall.Handle(job))

	probeMemory := jobObjectExtendedLimitInformation{
		BasicLimitInformation: jobObjectBasicLimitInformation{
			LimitFlags: jobObjectLimitActiveProcess | jobObjectLimitProcessMemory | jobObjectLimitKillOnJobClose,
			ActiveProcessLimit: 1,
		},
		ProcessMemoryLimit: 64 << 20,
	}
	if err := setJobInformation(job, jobInfoExtendedLimitInformation, unsafe.Pointer(&probeMemory), unsafe.Sizeof(probeMemory)); err != nil {
		return LimitsAvailability{Available: false, Backend: "Windows Job Object", Note: err.Error()}
	}
	probeCPU := jobObjectCPURateControlInformation{
		ControlFlags: jobObjectCPURateControlEnable | jobObjectCPURateControlHardCap,
		CPURate:      10000,
	}
	if err := setJobInformation(job, jobInfoCPURateControlInformation, unsafe.Pointer(&probeCPU), unsafe.Sizeof(probeCPU)); err != nil {
		return LimitsAvailability{Available: false, Backend: "Windows Job Object", Note: err.Error()}
	}
	return LimitsAvailability{
		Available: true,
		Backend:   "Windows Job Object",
		Note:      "each workload runs in a Job Object with a hard CPU rate, process-memory ceiling, one-process limit and kill-on-close",
	}
}

func runWorkerCommand(ctx context.Context, executable, _ string, input []byte, policy workload.Policy) ([]byte, error) {
	job, _, callErr := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return nil, windowsCallError("CreateJobObjectW", callErr)
	}
	defer syscall.CloseHandle(syscall.Handle(job))

	if uint64(uintptr(policy.MemoryLimitBytes)) != policy.MemoryLimitBytes {
		return nil, errors.New("configured memory limit cannot be represented by this Windows build")
	}
	limits := jobObjectExtendedLimitInformation{
		BasicLimitInformation: jobObjectBasicLimitInformation{
			LimitFlags: jobObjectLimitActiveProcess | jobObjectLimitProcessMemory | jobObjectLimitKillOnJobClose,
			ActiveProcessLimit: 1,
		},
		ProcessMemoryLimit: uintptr(policy.MemoryLimitBytes),
	}
	if err := setJobInformation(job, jobInfoExtendedLimitInformation, unsafe.Pointer(&limits), unsafe.Sizeof(limits)); err != nil {
		return nil, err
	}

	logicalProcessors := runtime.NumCPU()
	if logicalProcessors < 1 {
		logicalProcessors = 1
	}
	cpuLimits := jobObjectCPURateControlInformation{
		ControlFlags: jobObjectCPURateControlEnable | jobObjectCPURateControlHardCap,
		CPURate:      calculateWindowsCPURate(policy.CPUWorkers, logicalProcessors),
	}
	if err := setJobInformation(job, jobInfoCPURateControlInformation, unsafe.Pointer(&cpuLimits), unsafe.Sizeof(cpuLimits)); err != nil {
		return nil, err
	}

	command := exec.CommandContext(ctx, executable, "worker-run")
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open isolated worker input: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open isolated worker output: %w", err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start isolated worker process: %w", err)
	}
	processHandle, openErr := syscall.OpenProcess(
		0x0001|0x0100|0x0400, // PROCESS_TERMINATE | PROCESS_SET_QUOTA | PROCESS_QUERY_INFORMATION
		false,
		uint32(command.Process.Pid),
	)
	if openErr != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("open isolated worker process for Job Object assignment: %w", openErr)
	}
	defer syscall.CloseHandle(processHandle)
	assigned, _, assignErr := procAssignProcessToJobObject.Call(job, uintptr(processHandle))
	if assigned == 0 {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, windowsCallError("AssignProcessToJobObject", assignErr)
	}

	// The child is waiting for its first JSON object. Send no task data until
	// the Job Object limits are active and the process has been assigned.
	if _, err := stdin.Write(input); err != nil {
		_ = stdin.Close()
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("send task to isolated Windows worker: %w", err)
	}
	if err := stdin.Close(); err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil, fmt.Errorf("close isolated worker input: %w", err)
	}
	rawOutput, readErr := io.ReadAll(io.LimitReader(stdout, maxWorkerStdoutBytes+1))
	waitErr := command.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if readErr != nil {
		return nil, fmt.Errorf("read isolated Windows worker output: %w", readErr)
	}
	if len(rawOutput) > maxWorkerStdoutBytes {
		return nil, errors.New("isolated Windows worker exceeded the output safety limit")
	}
	if waitErr != nil {
		if detail := bytes.TrimSpace(stderr.Bytes()); len(detail) > 0 {
			return nil, fmt.Errorf("isolated Windows worker failed: %s", detail)
		}
		return nil, fmt.Errorf("isolated Windows worker failed: %w", waitErr)
	}
	return rawOutput, nil
}

func calculateWindowsCPURate(workers, logicalProcessors int) uint32 {
	if logicalProcessors < 1 {
		logicalProcessors = 1
	}
	if workers < 1 {
		workers = 1
	}
	rate := uint64(workers) * 10000 / uint64(logicalProcessors)
	if rate < 1 {
		rate = 1
	}
	if rate > 10000 {
		rate = 10000
	}
	return uint32(rate)
}

func setJobInformation(job uintptr, class uint32, value unsafe.Pointer, size uintptr) error {
	result, _, callErr := procSetInformationJobObject.Call(job, uintptr(class), uintptr(value), size)
	if result == 0 {
		return windowsCallError("SetInformationJobObject", callErr)
	}
	return nil
}

func windowsCallError(operation string, callErr error) error {
	if callErr == nil || callErr == syscall.Errno(0) {
		return fmt.Errorf("%s failed", operation)
	}
	return fmt.Errorf("%s failed: %w", operation, callErr)
}
