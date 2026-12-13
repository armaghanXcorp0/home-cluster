//go:build windows

package resources

import (
	"context"
	"os/exec"
	"time"
)

const windowsGPUInventoryCommand = `[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new(); Get-CimInstance -ClassName Win32_VideoController | ForEach-Object { $n=($_.Name -replace '[\r\n|]',' '); $id=($_.PNPDeviceID -replace '[\r\n|]',' '); $d=($_.DriverVersion -replace '[\r\n|]',' '); Write-Output ($n+'|'+$id+'|'+$d) }`

func collectGPUs(ctx context.Context) ([]GPUDevice, error) {
	commandCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	output, commandErr := exec.CommandContext(commandCtx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", windowsGPUInventoryCommand).Output()
	cancel()
	if ctx.Err() != nil { return nil, ctx.Err() }
	var devices []GPUDevice
	if commandErr == nil { devices = parseWindowsGPUOutput(string(output)) }
	nvidia, err := collectNvidiaGPUs(ctx)
	if err != nil { return nil, err }
	devices = mergeNvidiaInventory(devices, nvidia)
	if len(devices) > 16 { devices = devices[:16] }
	return devices, nil
}
