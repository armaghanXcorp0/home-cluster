//go:build !linux && !windows

package workerprocess

import (
	"context"
	"errors"

	"github.com/armaghanxcorp0/home-cluster/services/node-agent/internal/workload"
)

func platformAvailability() LimitsAvailability {
	return LimitsAvailability{
		Available: false,
		Backend:   "unsupported",
		Note:      "hard worker CPU and memory enforcement is not implemented for this operating system; workloads are not started",
	}
}

func runWorkerCommand(context.Context, string, string, []byte, workload.Policy) ([]byte, error) {
	return nil, errors.New("hard worker CPU and memory enforcement is unavailable on this operating system")
}
