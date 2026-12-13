//go:build linux

package resources

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"runtime"
)

const cpuSampleInterval = 200 * time.Millisecond

func collectPlatform(ctx context.Context) (Snapshot, error) {
	idleBefore, totalBefore, err := readCPUCounters()
	if err != nil {
		return Snapshot{}, fmt.Errorf("read Linux CPU counters: %w", err)
	}
	timer := time.NewTimer(cpuSampleInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	case <-timer.C:
	}
	idleAfter, totalAfter, err := readCPUCounters()
	if err != nil {
		return Snapshot{}, fmt.Errorf("read Linux CPU counters: %w", err)
	}
	if totalAfter <= totalBefore || idleAfter < idleBefore {
		return Snapshot{}, errors.New("Linux CPU counters did not advance consistently")
	}
	totalDelta := totalAfter - totalBefore
	idleDelta := idleAfter - idleBefore
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	busyDelta := totalDelta - idleDelta

	totalMemory, availableMemory, err := readMemoryCounters("/proc/meminfo")
	if err != nil {
		return Snapshot{}, fmt.Errorf("read Linux memory counters: %w", err)
	}
	usedMemory := totalMemory - availableMemory

	result := Snapshot{
		CPU: CPUStats{
			UtilizationPercent: percentage(busyDelta, totalDelta),
			LogicalProcessors:  runtime.NumCPU(),
		},
		Memory: MemoryStats{
			TotalBytes: totalMemory, AvailableBytes: availableMemory,
			UsedBytes: usedMemory, UsedPercent: percentage(usedMemory, totalMemory),
		},
	}

	if disk, diskErr := readRootDisk(); diskErr != nil {
		result.Warnings = append(result.Warnings, "System disk usage is unavailable: "+diskErr.Error())
	} else {
		result.Disks = []DiskStats{disk}
	}
	if network, networkErr := readNetworkCounters(); networkErr != nil {
		result.Warnings = append(result.Warnings, "Network byte counters are unavailable: "+networkErr.Error())
	} else {
		result.Network = &network
	}
	if gpus, gpuErr := collectGPUs(ctx); gpuErr != nil {
		if ctx.Err() != nil { return Snapshot{}, ctx.Err() }
		result.Warnings = append(result.Warnings, "GPU inventory is unavailable: "+gpuErr.Error())
	} else { result.GPUs = gpus }
	return result, nil
}

func readCPUCounters() (idle, total uint64, err error) {
	file, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		if scanErr := scanner.Err(); scanErr != nil {
			return 0, 0, scanErr
		}
		return 0, 0, errors.New("aggregate CPU line is missing")
	}
	fields := strings.Fields(scanner.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, errors.New("aggregate CPU line is malformed")
	}
	for index, raw := range fields[1:] {
		value, parseErr := strconv.ParseUint(raw, 10, 64)
		if parseErr != nil {
			return 0, 0, fmt.Errorf("parse CPU counter: %w", parseErr)
		}
		if ^uint64(0)-total < value {
			return 0, 0, errors.New("CPU counter overflow")
		}
		total += value
		if index == 3 || index == 4 { // idle + iowait
			idle += value
		}
	}
	return idle, total, nil
}

func readMemoryCounters(path string) (totalBytes, availableBytes uint64, err error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()

	values := make(map[string]uint64, 2)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		if key != "MemTotal" && key != "MemAvailable" {
			continue
		}
		kilobytes, parseErr := strconv.ParseUint(fields[1], 10, 64)
		if parseErr != nil {
			return 0, 0, fmt.Errorf("parse %s: %w", key, parseErr)
		}
		if kilobytes > ^uint64(0)/1024 {
			return 0, 0, fmt.Errorf("%s value overflows bytes", key)
		}
		values[key] = kilobytes * 1024
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return 0, 0, scanErr
	}
	totalBytes, hasTotal := values["MemTotal"]
	availableBytes, hasAvailable := values["MemAvailable"]
	if !hasTotal || totalBytes == 0 || !hasAvailable {
		return 0, 0, errors.New("MemTotal or MemAvailable is missing")
	}
	if availableBytes > totalBytes {
		availableBytes = totalBytes
	}
	return totalBytes, availableBytes, nil
}

func readRootDisk() (DiskStats, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return DiskStats{}, err
	}
	if stat.Bsize <= 0 {
		return DiskStats{}, errors.New("filesystem block size is invalid")
	}
	blockSize := uint64(stat.Bsize)
	total := stat.Blocks * blockSize
	free := stat.Bfree * blockSize
	available := stat.Bavail * blockSize
	if total == 0 || free > total {
		return DiskStats{}, errors.New("root filesystem capacity is invalid")
	}
	used := total - free
	return DiskStats{
		Name: "System volume", MountPoint: "/",
		TotalBytes: total, FreeBytes: free, AvailableBytes: available,
		UsedBytes: used, UsedPercent: percentage(used, total),
	}, nil
}

func readNetworkCounters() (NetworkStats, error) {
	content, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return NetworkStats{}, err
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return NetworkStats{}, err
	}
	active := make(map[string]struct{}, len(interfaces))
	for _, item := range interfaces {
		if item.Name != "lo" && item.Flags&net.FlagUp != 0 && item.Flags&net.FlagLoopback == 0 {
			active[item.Name] = struct{}{}
		}
	}

	var stats NetworkStats
	stats.Available = true
	for _, line := range strings.Split(string(content), "\n")[2:] {
		name, rawCounters, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if _, isActive := active[name]; !isActive {
			continue
		}
		fields := strings.Fields(rawCounters)
		if len(fields) < 9 {
			continue
		}
		received, rxErr := strconv.ParseUint(fields[0], 10, 64)
		sent, txErr := strconv.ParseUint(fields[8], 10, 64)
		if rxErr != nil || txErr != nil {
			continue
		}
		stats.InterfaceCount++
		stats.ReceivedBytes += received
		stats.SentBytes += sent
	}
	return stats, nil
}
