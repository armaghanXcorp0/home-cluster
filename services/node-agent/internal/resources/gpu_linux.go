//go:build linux

package resources

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func collectGPUs(ctx context.Context) ([]GPUDevice, error) {
	commandCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	output, commandErr := exec.CommandContext(commandCtx, "lspci", "-Dnn").Output()
	cancel()
	if ctx.Err() != nil { return nil, ctx.Err() }
	var devices []GPUDevice
	if commandErr == nil { devices = parseLSPCIOutput(string(output)) }
	if len(devices) == 0 { devices = collectLinuxSysfsGPUs() }
	for index := range devices { readLinuxGPUDetails(&devices[index]) }
	nvidia, err := collectNvidiaGPUs(ctx)
	if err != nil { return nil, err }
	devices = mergeNvidiaInventory(devices, nvidia)
	if len(devices) > 16 { devices = devices[:16] }
	return devices, nil
}

func collectLinuxSysfsGPUs() []GPUDevice {
	paths, err := filepath.Glob("/sys/bus/pci/devices/*")
	if err != nil { return nil }
	var devices []GPUDevice
	for _, path := range paths {
		class, readErr := os.ReadFile(filepath.Join(path, "class"))
		if readErr != nil || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(class))), "0x03") { continue }
		vendorValue, vendorErr := os.ReadFile(filepath.Join(path, "vendor"))
		deviceValue, deviceErr := os.ReadFile(filepath.Join(path, "device"))
		if vendorErr != nil || deviceErr != nil { continue }
		vendorID := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(string(vendorValue))), "0x")
		deviceID := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(string(deviceValue))), "0x")
		vendor := vendorFromPCIID(vendorID + ":" + deviceID)
		if vendor == "" { continue }
		devices = append(devices, GPUDevice{Name:vendor+" graphics adapter ("+deviceID+")", Vendor:vendor, DeviceID:vendorID+":"+deviceID, BusID:filepath.Base(path), DetectionSource:"linux-sysfs"})
	}
	return devices
}

func readLinuxGPUDetails(device *GPUDevice) {
	if device == nil || device.BusID == "" { return }
	devicePath := filepath.Join("/sys/bus/pci/devices", device.BusID)
	if resolved, err := filepath.EvalSymlinks(filepath.Join(devicePath, "driver")); err == nil {
		device.Driver = filepath.Base(resolved)
		if version, readErr := os.ReadFile(filepath.Join(devicePath, "driver", "module", "version")); readErr == nil {
			device.DriverVersion = strings.TrimSpace(string(version))
		}
	}
	if total, err := os.ReadFile(filepath.Join(devicePath, "mem_info_vram_total")); err == nil {
		if value, parseErr := strconv.ParseUint(strings.TrimSpace(string(total)), 10, 64); parseErr == nil && value <= (uint64(1)<<50) { device.VRAMTotalBytes = value }
	}
}
