package resources

import (
	"testing"
	"time"
)

func validSnapshotForValidation() Snapshot {
	return Snapshot{
		CollectedAtUTC: time.Now().UTC(),
		CPU: CPUStats{UtilizationPercent: 20, LogicalProcessors: 4},
		Memory: MemoryStats{TotalBytes: 1000, AvailableBytes: 400, UsedBytes: 600, UsedPercent: 60},
		Disks: []DiskStats{{Name: "System", MountPoint: "/", TotalBytes: 2000, FreeBytes: 1000, AvailableBytes: 900, UsedBytes: 1000, UsedPercent: 50}},
		Network: &NetworkStats{Available: true, InterfaceCount: 1, ReceivedBytes: 100, SentBytes: 200},
	}
}

func TestValidateSnapshotRejectsStaleAndInvalidValues(t *testing.T) {
	now := time.Now().UTC()
	valid := validSnapshotForValidation()
	if err := ValidateSnapshot(valid, now); err != nil { t.Fatalf("valid report rejected: %v", err) }
	stale := valid
	stale.CollectedAtUTC = now.Add(-4 * time.Minute)
	if err := ValidateSnapshot(stale, now); err == nil { t.Fatal("stale report was accepted") }
	invalidCPU := valid
	invalidCPU.CPU.UtilizationPercent = 101
	if err := ValidateSnapshot(invalidCPU, now); err == nil { t.Fatal("invalid CPU percentage was accepted") }
	invalidMemory := valid
	invalidMemory.Memory.AvailableBytes = invalidMemory.Memory.TotalBytes + 1
	if err := ValidateSnapshot(invalidMemory, now); err == nil { t.Fatal("invalid memory arithmetic was accepted") }
	future := valid
	future.CollectedAtUTC = now.Add(2 * time.Minute)
	if err := ValidateSnapshot(future, now); err == nil { t.Fatal("future report was accepted") }
}

func TestValidateSnapshotValuesAllowsHistoricalButValidReport(t *testing.T) {
	snapshot := validSnapshotForValidation()
	snapshot.CollectedAtUTC = time.Now().UTC().Add(-24 * time.Hour)
	if err := ValidateSnapshotValues(snapshot); err != nil {
		t.Fatalf("valid historical snapshot should remain loadable: %v", err)
	}
}
