//go:build linux

package workerprocess

import (
	"strings"
	"testing"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

func TestBuildSystemdRunArgsApplyCPUAndMemoryLimits(t *testing.T) {
	policy := workload.Policy{Enabled: true, CPUWorkers: 3, MemoryLimitBytes: 256 << 20}
	args := buildSystemdRunArgs("/usr/lib/homecluster/homecluster-agent", "homecluster-worker-0123456789abcdef0123456789abcdef.scope", policy)
	joined := strings.Join(args, " ")
	for _, required := range []string{
		"--user", "--scope", "--collect",
		"--property=CPUQuota=300%",
		"--property=CPUQuotaPeriodSec=100ms",
		"--property=MemoryMax=268435456",
		"--property=TasksMax=16",
		"--property=RuntimeMaxSec=45s",
		"/usr/lib/homecluster/homecluster-agent worker-run",
	} {
		if !strings.Contains(joined, required) {
			t.Fatalf("systemd command is missing %q: %s", required, joined)
		}
	}
}

func TestHasRequiredCgroupControllers(t *testing.T) {
	if !hasRequiredCgroupControllers("cpuset cpu io memory pids") {
		t.Fatal("cpu and memory controllers should be accepted")
	}
	for _, controllers := range []string{"cpu io pids", "memory io pids", ""} {
		if hasRequiredCgroupControllers(controllers) {
			t.Fatalf("incomplete controller set %q must be rejected", controllers)
		}
	}
}
