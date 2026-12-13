//go:build linux

package workerprocess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

const (
	maxWorkerStdoutBytes = maxWorkerResponseBytes + 1
	maxWorkerStderrBytes = 8 << 10
)

type cappedBuffer struct {
	buffer   bytes.Buffer
	limit    int
	exceeded bool
}

func (b *cappedBuffer) Write(value []byte) (int, error) {
	original := len(value)
	remaining := b.limit - b.buffer.Len()
	if remaining <= 0 {
		b.exceeded = true
		return original, nil
	}
	if len(value) > remaining {
		b.exceeded = true
		value = value[:remaining]
	}
	_, _ = b.buffer.Write(value)
	return original, nil
}

func platformAvailability() LimitsAvailability {
	controllers, controllerErr := os.ReadFile("/sys/fs/cgroup/cgroup.controllers")
	if controllerErr != nil || !hasRequiredCgroupControllers(string(controllers)) {
		return LimitsAvailability{
			Available: false,
			Backend:   "systemd cgroup v2 scope",
			Note:      "a unified cgroup v2 hierarchy with both cpu and memory controllers is required; workloads are not started without it",
		}
	}
	systemdRun, runErr := exec.LookPath("systemd-run")
	systemctl, ctlErr := exec.LookPath("systemctl")
	if runErr != nil || ctlErr != nil {
		return LimitsAvailability{
			Available: false,
			Backend:   "systemd cgroup v2 scope",
			Note:      "systemd-run and systemctl are required; workloads are not started without OS resource limits",
		}
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	probe := exec.CommandContext(probeCtx, systemctl, "--user", "show-environment")
	if err := probe.Run(); err != nil {
		return LimitsAvailability{
			Available: false,
			Backend:   "systemd cgroup v2 scope",
			Note:      "the systemd user manager is unavailable; sign in to a supported systemd user session before sharing compute",
		}
	}
	return LimitsAvailability{
		Available: true,
		Backend:   "systemd cgroup v2 scope",
		Note:      "each workload runs in a transient systemd scope with CPUQuota and MemoryMax; the scope is rejected if the kernel cannot apply either limit",
	}
}

func hasRequiredCgroupControllers(raw string) bool {
	foundCPU, foundMemory := false, false
	for _, controller := range strings.Fields(raw) {
		switch controller {
		case "cpu":
			foundCPU = true
		case "memory":
			foundMemory = true
		}
	}
	return foundCPU && foundMemory
}

func buildSystemdRunArgs(executable, unit string, policy workload.Policy) []string {
	return []string{
		"--user",
		"--scope",
		"--quiet",
		"--collect",
		"--unit=" + unit,
		"--property=CPUQuota=" + strconv.Itoa(policy.CPUWorkers*100) + "%",
		"--property=CPUQuotaPeriodSec=100ms",
		"--property=MemoryMax=" + strconv.FormatUint(policy.MemoryLimitBytes, 10),
		"--property=TasksMax=16",
		"--property=RuntimeMaxSec=45s",
		"--",
		executable,
		"worker-run",
	}
}

func runWorkerCommand(ctx context.Context, executable, taskID string, input []byte, policy workload.Policy) ([]byte, error) {
	systemdRun, err := exec.LookPath("systemd-run")
	if err != nil {
		return nil, errors.New("systemd-run is required for enforced Linux CPU and memory limits")
	}
	unit := "homecluster-worker-" + taskID + ".scope"
	args := buildSystemdRunArgs(executable, unit, policy)
	command := exec.CommandContext(ctx, systemdRun, args...)
	command.Stdin = bytes.NewReader(input)
	stdout := &cappedBuffer{limit: maxWorkerStdoutBytes}
	stderr := &cappedBuffer{limit: maxWorkerStderrBytes}
	command.Stdout = stdout
	command.Stderr = stderr
	command.WaitDelay = 2 * time.Second
	command.Cancel = func() error {
		if command.Process == nil {
			return nil
		}
		// Killing the transient scope first ensures no worker survives after
		// its controller/agent context has been cancelled.
		killErr := exec.Command("systemctl", "--user", "kill", "--kill-whom=all", unit).Run()
		processErr := command.Process.Kill()
		if errors.Is(processErr, os.ErrProcessDone) {
			processErr = nil
		}
		return errors.Join(killErr, processErr)
	}
	if err := command.Run(); err != nil {
		detail := strings.TrimSpace(stderr.buffer.String())
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if detail != "" {
			return nil, fmt.Errorf("systemd could not apply CPUQuota/MemoryMax or the isolated worker failed: %s", detail)
		}
		return nil, fmt.Errorf("systemd could not start a resource-limited worker: %w", err)
	}
	if stdout.exceeded || stderr.exceeded {
		return nil, errors.New("resource-limited worker exceeded the output safety limit")
	}
	return io.ReadAll(bytes.NewReader(stdout.buffer.Bytes()))
}
