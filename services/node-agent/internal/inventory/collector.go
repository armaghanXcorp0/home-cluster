package inventory

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

// Collect returns a minimal, real inventory snapshot from the current host.
// It deliberately does not guess RAM, GPU, disk, or network details.
func Collect() (HostInventory, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return HostInventory{}, fmt.Errorf("read host name: %w", err)
	}

	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		return HostInventory{}, fmt.Errorf("operating system returned an empty host name")
	}

	processors := runtime.NumCPU()
	if processors < 1 {
		return HostInventory{}, fmt.Errorf("runtime returned an invalid logical processor count")
	}

	return HostInventory{
		Hostname:          hostname,
		OperatingSystem:   runtime.GOOS,
		Architecture:      runtime.GOARCH,
		LogicalProcessors: processors,
		CollectedAtUTC:    time.Now().UTC(),
	}, nil
}
