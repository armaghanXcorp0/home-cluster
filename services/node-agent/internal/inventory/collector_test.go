package inventory

import (
	"os"
	"runtime"
	"testing"
)

func TestCollectReturnsRealHostFacts(t *testing.T) {
	got, err := Collect()
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	hostname, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname() error = %v", err)
	}

	if got.Hostname != hostname {
		t.Errorf("Hostname = %q, want %q", got.Hostname, hostname)
	}
	if got.OperatingSystem != runtime.GOOS {
		t.Errorf("OperatingSystem = %q, want %q", got.OperatingSystem, runtime.GOOS)
	}
	if got.Architecture != runtime.GOARCH {
		t.Errorf("Architecture = %q, want %q", got.Architecture, runtime.GOARCH)
	}
	if got.LogicalProcessors != runtime.NumCPU() {
		t.Errorf("LogicalProcessors = %d, want %d", got.LogicalProcessors, runtime.NumCPU())
	}
	if got.CollectedAtUTC.IsZero() {
		t.Error("CollectedAtUTC must be set")
	}
	if got.CollectedAtUTC.Location().String() != "UTC" {
		t.Errorf("CollectedAtUTC location = %v, want UTC", got.CollectedAtUTC.Location())
	}
}
