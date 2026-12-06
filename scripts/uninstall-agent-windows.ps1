[CmdletBinding()]
param(
    [string]$InstallDirectory = (Join-Path $env:LOCALAPPDATA "HomeCluster\bin")
)

$ErrorActionPreference = "Stop"
$taskName = "HomeClusterNodeAgent"

$task = Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
if ($task) {
    Stop-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
    Unregister-ScheduledTask -TaskName $taskName -Confirm:$false
}

$binaryPath = Join-Path $InstallDirectory "homecluster-agent.exe"
if (Test-Path $binaryPath) {
    Remove-Item -Path $binaryPath -Force
}

Write-Host "HomeCluster agent startup task and binary removed."
Write-Host "User configuration and agent token were preserved under $env:APPDATA\com.homecluster.desktop"
