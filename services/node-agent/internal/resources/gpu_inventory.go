package resources

import (
	"context"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

func collectNvidiaGPUs(ctx context.Context) ([]GPUDevice, error) {
	commandCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(commandCtx, "nvidia-smi",
		"--query-gpu=name,pci.bus_id,memory.total,memory.used,driver_version,utilization.gpu,temperature.gpu",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		if ctx.Err() != nil { return nil, ctx.Err() }
		// Older drivers may not support every telemetry query field. Retry the
		// basic identity query so a working adapter is not hidden by that gap.
		fallbackCtx, fallbackCancel := context.WithTimeout(ctx, 2*time.Second)
		output, err = exec.CommandContext(fallbackCtx, "nvidia-smi",
			"--query-gpu=name,pci.bus_id,memory.total,driver_version",
			"--format=csv,noheader,nounits").Output()
		fallbackCancel()
		if err != nil {
			if ctx.Err() != nil { return nil, ctx.Err() }
			return nil, nil // Optional tool; base OS inventory remains useful.
		}
	}
	return parseNvidiaSMIOutput(string(output)), nil
}

func parseNvidiaSMIOutput(output string) []GPUDevice {
	var devices []GPUDevice
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(line, ",")
		if len(fields) < 4 { continue }
		name := strings.TrimSpace(fields[0])
		if name == "" || strings.Contains(strings.ToLower(name), "failed") { continue }
		device := GPUDevice{Name: name, Vendor: "NVIDIA", BusID: strings.TrimSpace(fields[1]), DetectionSource: "nvidia-smi"}
		totalIndex, driverIndex := 2, 3
		if len(fields) >= 7 {
			// Current query format includes VRAM used, utilization and temperature.
			totalIndex, driverIndex = 2, 4
			if used, ok := parseNvidiaMiB(fields[3]); ok {
				device.VRAMUsedBytes = &used
			}
			if utilization, ok := parseGPUPercent(fields[5]); ok {
				device.UtilizationPercent = &utilization
			}
			if temperature, ok := parseGPUTemperature(fields[6]); ok {
				device.TemperatureCelsius = &temperature
			}
		}
		device.DriverVersion = strings.TrimSpace(fields[driverIndex])
		if total, ok := parseNvidiaMiB(fields[totalIndex]); ok {
			device.VRAMTotalBytes = total
		}
		devices = append(devices, device)
	}
	return devices
}

func parseLSPCIOutput(output string) []GPUDevice {
	var devices []GPUDevice
	for _, line := range strings.Split(output, "\n") {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "vga compatible controller") && !strings.Contains(lower, "3d controller") && !strings.Contains(lower, "display controller") { continue }
		fields := strings.Fields(line)
		if len(fields) < 2 { continue }
		marker := strings.Index(line, "]: ")
		if marker < 0 { continue }
		description := strings.TrimSpace(line[marker+3:])
		busID, name, deviceID := fields[0], description, ""
		if open := strings.LastIndex(description, "["); open >= 0 {
			if close := strings.Index(description[open:], "]"); close > 0 {
				candidate := strings.TrimSpace(description[open+1:open+close])
				if len(candidate) == 9 && candidate[4] == ':' {
					deviceID, name = strings.ToLower(candidate), strings.TrimSpace(description[:open])
				}
			}
		}
		vendor := vendorFromPCIID(deviceID)
		if vendor == "" { vendor = vendorFromName(name) }
		if name == "" || vendor == "" { continue }
		devices = append(devices, GPUDevice{Name:name, Vendor:vendor, DeviceID:deviceID, BusID:busID, DetectionSource:"lspci"})
	}
	return devices
}

func parseWindowsGPUOutput(output string) []GPUDevice {
	var devices []GPUDevice
	for _, line := range strings.Split(output, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), "|", 3)
		if len(fields) != 3 { continue }
		name, pnpID := strings.TrimSpace(fields[0]), strings.TrimSpace(fields[1])
		if name == "" || pnpID == "" { continue }
		upperID := strings.ToUpper(pnpID)
		vendorID, deviceID := valueAfterMarker(upperID, "VEN_"), valueAfterMarker(upperID, "DEV_")
		vendor := vendorFromPCIID(vendorID + ":" + deviceID)
		if vendor == "" { vendor = vendorFromName(name) }
		if vendor == "" { continue }
		id := ""
		if len(vendorID) == 4 && len(deviceID) == 4 { id = strings.ToLower(vendorID + ":" + deviceID) }
		devices = append(devices, GPUDevice{Name:name, Vendor:vendor, DeviceID:id, DriverVersion:strings.TrimSpace(fields[2]), DetectionSource:"windows-wmi"})
	}
	return devices
}

func valueAfterMarker(value, marker string) string {
	index := strings.Index(value, marker)
	if index < 0 || len(value) < index+len(marker)+4 { return "" }
	candidate := value[index+len(marker):index+len(marker)+4]
	for _, char := range candidate {
		if !((char >= '0' && char <= '9') || (char >= 'A' && char <= 'F')) { return "" }
	}
	return candidate
}

func vendorFromPCIID(deviceID string) string {
	parts := strings.Split(strings.ToLower(deviceID), ":")
	if len(parts) != 2 { return "" }
	switch parts[0] {
	case "10de": return "NVIDIA"
	case "1002", "1022": return "AMD"
	case "8086": return "Intel"
	default: return ""
	}
}

func vendorFromName(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "nvidia"): return "NVIDIA"
	case strings.Contains(lower, "advanced micro devices"), strings.Contains(lower, "amd"): return "AMD"
	case strings.Contains(lower, "intel"): return "Intel"
	default: return ""
	}
}

func mergeNvidiaInventory(base, nvidia []GPUDevice) []GPUDevice {
	if len(nvidia) == 0 { sortGPUs(base); return base }
	merged := make([]GPUDevice, 0, len(base)+len(nvidia))
	for _, device := range base { if device.Vendor != "NVIDIA" { merged = append(merged, device) } }
	merged = append(merged, nvidia...)
	sortGPUs(merged)
	return merged
}

func sortGPUs(devices []GPUDevice) {
	sort.Slice(devices, func(i,j int) bool {
		if devices[i].Vendor != devices[j].Vendor { return devices[i].Vendor < devices[j].Vendor }
		return devices[i].Name < devices[j].Name
	})
}


// NVIDIA reports memory capacities in MiB. Unknown values such as N/A are omitted.
func parseNvidiaMiB(raw string) (uint64, bool) {
	value, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || value > (uint64(1)<<50)/(1024*1024) {
		return 0, false
	}
	return value * 1024 * 1024, true
}

func parseGPUPercent(raw string) (float64, bool) {
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "%"))
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(value >= 0 && value <= 100) {
		return 0, false
	}
	return value, true
}

func parseGPUTemperature(raw string) (float64, bool) {
	raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "C"))
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(value >= -40 && value <= 150) {
		return 0, false
	}
	return value, true
}
