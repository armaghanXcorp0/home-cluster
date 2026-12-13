package resources

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// ValidateSnapshotValues validates arithmetic and bounds without applying a
// freshness window. It is also used when loading persisted member reports.
func ValidateSnapshotValues(snapshot Snapshot) error {
	if snapshot.CollectedAtUTC.IsZero() {
		return errors.New("collection timestamp is missing")
	}
	if !finitePercent(snapshot.CPU.UtilizationPercent) || snapshot.CPU.LogicalProcessors < 1 || snapshot.CPU.LogicalProcessors > 512 {
		return errors.New("CPU measurements are outside supported bounds")
	}
	if snapshot.Memory.TotalBytes == 0 || snapshot.Memory.AvailableBytes > snapshot.Memory.TotalBytes || snapshot.Memory.UsedBytes > snapshot.Memory.TotalBytes {
		return errors.New("memory measurements are inconsistent")
	}
	if snapshot.Memory.UsedBytes != snapshot.Memory.TotalBytes-snapshot.Memory.AvailableBytes || !finitePercent(snapshot.Memory.UsedPercent) {
		return errors.New("memory usage does not match the reported available memory")
	}
	if len(snapshot.Disks) > 32 {
		return errors.New("too many disk volumes were reported")
	}
	for _, disk := range snapshot.Disks {
		if strings.TrimSpace(disk.Name) == "" || len(disk.Name) > 128 || len(disk.MountPoint) > 256 {
			return errors.New("disk identity is missing or too long")
		}
		if disk.TotalBytes == 0 || disk.FreeBytes > disk.TotalBytes || disk.AvailableBytes > disk.TotalBytes || disk.UsedBytes > disk.TotalBytes {
			return fmt.Errorf("disk %q capacity values are inconsistent", disk.Name)
		}
		if disk.UsedBytes != disk.TotalBytes-disk.FreeBytes || !finitePercent(disk.UsedPercent) {
			return fmt.Errorf("disk %q usage does not match its capacity values", disk.Name)
		}
	}
	if len(snapshot.GPUs) > 16 {
		return errors.New("too many graphics adapters were reported")
	}
	for _, gpu := range snapshot.GPUs {
		if strings.TrimSpace(gpu.Name) == "" || len(gpu.Name) > 256 || strings.TrimSpace(gpu.Vendor) == "" || len(gpu.Vendor) > 64 {
			return errors.New("graphics adapter identity is missing or too long")
		}
		if len(gpu.DeviceID) > 64 || len(gpu.BusID) > 128 || len(gpu.Driver) > 64 || len(gpu.DriverVersion) > 64 || len(gpu.DetectionSource) == 0 || len(gpu.DetectionSource) > 32 {
			return errors.New("graphics adapter metadata is outside supported bounds")
		}
		if gpu.VRAMTotalBytes > (uint64(1) << 50) {
			return errors.New("graphics adapter VRAM capacity is outside supported bounds")
		}
		if gpu.VRAMUsedBytes != nil && (gpu.VRAMTotalBytes == 0 || *gpu.VRAMUsedBytes > gpu.VRAMTotalBytes) {
			return errors.New("graphics adapter VRAM usage exceeds its known capacity")
		}
		if gpu.UtilizationPercent != nil && !finitePercent(*gpu.UtilizationPercent) {
			return errors.New("graphics adapter utilization is outside supported bounds")
		}
		if gpu.TemperatureCelsius != nil && (math.IsNaN(*gpu.TemperatureCelsius) || math.IsInf(*gpu.TemperatureCelsius, 0) || *gpu.TemperatureCelsius < -40 || *gpu.TemperatureCelsius > 150) {
			return errors.New("graphics adapter temperature is outside supported bounds")
		}
	}
	if snapshot.Network != nil && (snapshot.Network.InterfaceCount < 0 || snapshot.Network.InterfaceCount > 128) {
		return errors.New("network interface count is outside supported bounds")
	}
	if len(snapshot.Warnings) > 16 {
		return errors.New("too many resource warning messages")
	}
	for _, warning := range snapshot.Warnings {
		if len(warning) > 512 {
			return errors.New("resource warning message is too long")
		}
	}
	return nil
}

// ValidateSnapshot rejects stale and future reports before they are persisted
// and shown as current member telemetry.
func ValidateSnapshot(snapshot Snapshot, now time.Time) error {
	if err := ValidateSnapshotValues(snapshot); err != nil {
		return err
	}
	if snapshot.CollectedAtUTC.After(now.Add(time.Minute)) {
		return errors.New("collection timestamp is too far in the future")
	}
	if now.Sub(snapshot.CollectedAtUTC) > 3*time.Minute {
		return errors.New("resource report is stale")
	}
	return nil
}

func finitePercent(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 100
}
