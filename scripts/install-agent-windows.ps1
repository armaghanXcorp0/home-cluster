[CmdletBinding()]
param(
    [string]$InstallDirectory = (Join-Path $env:LOCALAPPDATA "HomeCluster\bin")
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent $PSScriptRoot
$agentDirectory = Join-Path $repoRoot "services\node-agent"
$binaryPath = Join-Path $InstallDirectory "homecluster-agent.exe"
$taskName = "HomeClusterNodeAgent"

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw "Go is required. Install the supported Go toolchain, then run this installer again."
}

New-Item -ItemType Directory -Path $InstallDirectory -Force | Out-Null
Push-Location $agentDirectory
try {
    go mod tidy
    go build -trimpath -o $binaryPath ./cmd/homecluster-agent
    if ($LASTEXITCODE -ne 0) {
        throw "The HomeCluster node agent build failed with exit code $LASTEXITCODE."
    }
}
finally {
    Pop-Location
}

$action = New-ScheduledTaskAction -Execute $binaryPath -Argument "serve" -WorkingDirectory $InstallDirectory
$trigger = New-ScheduledTaskTrigger -AtLogOn -User "$env:USERDOMAIN\$env:USERNAME"
$principal = New-ScheduledTaskPrincipal -UserId "$env:USERDOMAIN\$env:USERNAME" -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -ExecutionTimeLimit (New-TimeSpan -Days 0) -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Description "HomeCluster per-user node agent (loopback API only)" -Force | Out-Null
Start-ScheduledTask -TaskName $taskName

Write-Host ""
Write-Host "HomeCluster node agent installed for the current Windows user."
Write-Host "Startup: starts at this user's next logon."
Write-Host "Task:    $taskName"
Write-Host "Binary:  $binaryPath"
Write-Host ""
Write-Host "Status:  Get-ScheduledTask -TaskName $taskName"
Write-Host "Stop:    Stop-ScheduledTask -TaskName $taskName"
Write-Host "Remove:  .\scripts\uninstall-agent-windows.ps1"
