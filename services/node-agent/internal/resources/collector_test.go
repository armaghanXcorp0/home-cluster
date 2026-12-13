package resources

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestCollectReturnsValidHostMeasurements(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snapshot, err := Collect(ctx)
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if snapshot.CollectedAtUTC.IsZero() || snapshot.CollectedAtUTC.Location() != time.UTC {
		t.Fatalf("CollectedAtUTC must be set in UTC: %v", snapshot.CollectedAtUTC)
	}
	if snapshot.CPU.LogicalProcessors < 1 {
		t.Errorf("logical processor count = %d, want at least 1", snapshot.CPU.LogicalProcessors)
	}
	if math.IsNaN(snapshot.CPU.UtilizationPercent) || snapshot.CPU.UtilizationPercent < 0 || snapshot.CPU.UtilizationPercent > 100 {
		t.Errorf("CPU utilization outside 0-100%%: %v", snapshot.CPU.UtilizationPercent)
	}
	if snapshot.Memory.TotalBytes == 0 {
		t.Fatal("physical memory total must be available")
	}
	if snapshot.Memory.AvailableBytes > snapshot.Memory.TotalBytes || snapshot.Memory.UsedBytes > snapshot.Memory.TotalBytes {
		t.Errorf("invalid memory measurements: %+v", snapshot.Memory)
	}
	if snapshot.Memory.UsedPercent < 0 || snapshot.Memory.UsedPercent > 100 {
		t.Errorf("memory utilization outside 0-100%%: %v", snapshot.Memory.UsedPercent)
	}
	for _, disk := range snapshot.Disks {
		if disk.TotalBytes == 0 || disk.AvailableBytes > disk.TotalBytes || disk.UsedBytes > disk.TotalBytes {
			t.Errorf("invalid disk measurements: %+v", disk)
		}
		if disk.UsedPercent < 0 || disk.UsedPercent > 100 {
			t.Errorf("disk utilization outside 0-100%%: %v", disk.UsedPercent)
		}
	}
	if snapshot.Network != nil && snapshot.Network.Available && snapshot.Network.InterfaceCount < 0 {
		t.Errorf("invalid network interface count: %d", snapshot.Network.InterfaceCount)
	}
}

func TestCollectHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Collect(ctx); err == nil {
		t.Fatal("Collect() succeeded with an already-cancelled context")
	}
}
