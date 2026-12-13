//go:build windows

package resources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const cpuSampleInterval = 200 * time.Millisecond

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemTimes      = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatus  = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func collectPlatform(ctx context.Context) (Snapshot, error) {
	idleBefore, kernelBefore, userBefore, err := readSystemTimes()
	if err != nil {
		return Snapshot{}, fmt.Errorf("read Windows CPU counters: %w", err)
	}
	timer := time.NewTimer(cpuSampleInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	case <-timer.C:
	}
	idleAfter, kernelAfter, userAfter, err := readSystemTimes()
	if err != nil {
		return Snapshot{}, fmt.Errorf("read Windows CPU counters: %w", err)
	}
	totalBefore := kernelBefore + userBefore
	totalAfter := kernelAfter + userAfter
	if totalAfter <= totalBefore || idleAfter < idleBefore {
		return Snapshot{}, errors.New("Windows CPU counters did not advance consistently")
	}
	totalDelta := totalAfter - totalBefore
	idleDelta := idleAfter - idleBefore
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	busyDelta := totalDelta - idleDelta

	memory, err := readPhysicalMemory()
	if err != nil {
		return Snapshot{}, fmt.Errorf("read Windows physical memory: %w", err)
	}
	result := Snapshot{
		CPU: CPUStats{
			UtilizationPercent: percentage(busyDelta, totalDelta),
			LogicalProcessors:  runtime.NumCPU(),
		},
		Memory: memory,
		Warnings: []string{
			"Network byte counters are not yet available on Windows.",
		},
		Network: &NetworkStats{Available: false},
	}
	if disk, diskErr := readSystemDisk(); diskErr != nil {
		result.Warnings = append(result.Warnings, "System disk usage is unavailable: "+diskErr.Error())
	} else {
		result.Disks = []DiskStats{disk}
	}
	if gpus, gpuErr := collectGPUs(ctx); gpuErr != nil {
		if ctx.Err() != nil { return Snapshot{}, ctx.Err() }
		result.Warnings = append(result.Warnings, "GPU inventory is unavailable: "+gpuErr.Error())
	} else { result.GPUs = gpus }
	return result, nil
}

func readSystemTimes() (idle, kernel, user uint64, err error) {
	var idleTime, kernelTime, userTime syscall.Filetime
	result, _, callErr := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idleTime)),
		uintptr(unsafe.Pointer(&kernelTime)),
		uintptr(unsafe.Pointer(&userTime)),
	)
	if result == 0 {
		if callErr != syscall.Errno(0) {
			return 0, 0, 0, callErr
		}
		return 0, 0, 0, errors.New("GetSystemTimes returned failure")
	}
	return filetimeValue(idleTime), filetimeValue(kernelTime), filetimeValue(userTime), nil
}

func filetimeValue(value syscall.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}

func readPhysicalMemory() (MemoryStats, error) {
	status := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	result, _, callErr := procGlobalMemoryStatus.Call(uintptr(unsafe.Pointer(&status)))
	if result == 0 {
		if callErr != syscall.Errno(0) {
			return MemoryStats{}, callErr
		}
		return MemoryStats{}, errors.New("GlobalMemoryStatusEx returned failure")
	}
	if status.TotalPhys == 0 || status.AvailPhys > status.TotalPhys {
		return MemoryStats{}, errors.New("Windows physical memory values are invalid")
	}
	used := status.TotalPhys - status.AvailPhys
	return MemoryStats{
		TotalBytes: status.TotalPhys, AvailableBytes: status.AvailPhys,
		UsedBytes: used, UsedPercent: percentage(used, status.TotalPhys),
	}, nil
}

func readSystemDisk() (DiskStats, error) {
	drive := strings.TrimSpace(os.Getenv("SystemDrive"))
	if drive == "" {
		drive = "C:"
	}
	root := strings.TrimRight(drive, `\/`) + `\`
	path, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return DiskStats{}, err
	}
	var availableToCaller, totalBytes, totalFree uint64
	result, _, callErr := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(path)),
		uintptr(unsafe.Pointer(&availableToCaller)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if result == 0 {
		if callErr != syscall.Errno(0) {
			return DiskStats{}, callErr
		}
		return DiskStats{}, errors.New("GetDiskFreeSpaceExW returned failure")
	}
	if totalBytes == 0 || totalFree > totalBytes {
		return DiskStats{}, errors.New("system drive capacity is invalid")
	}
	used := totalBytes - totalFree
	return DiskStats{
		Name: root, MountPoint: root, TotalBytes: totalBytes,
		FreeBytes: totalFree, AvailableBytes: availableToCaller,
		UsedBytes: used, UsedPercent: percentage(used, totalBytes),
	}, nil
}
