# Node Agent Lifecycle

## Bundled desktop application

The official Linux DEB and Windows MSI installers include a platform-native copy of the HomeCluster Go node agent. A user does not need to install Go, download source code, or run terminal commands.

When the desktop app opens, its native bridge checks whether the local agent is already responding. If not, it starts the bundled agent automatically. The agent runs as the current user, keeps the loopback API on `127.0.0.1`, and continues running after the desktop window closes.

After a full computer restart, open HomeCluster once to start the agent again. The overview screen also provides an optional **Start HomeCluster when I sign in** setting. It is off by default. When enabled, the operating system starts the desktop application for the current user at sign-in; the application then starts its bundled agent. The setting can be turned off from the same control. This is a per-user startup entry, not a privileged system service.

## Building desktop installers

Go 1.27.4 is a build-time dependency only. The Tauri bundle hook runs `scripts/build-agent.mjs` to compile the correct native agent and include it in the installer.

From the repository root:

    npm install
    npm run build:desktop:linux     # Linux .deb
    npm run build:desktop:windows  # Windows .msi

The generated agent binaries under `apps/desktop/src-tauri/binaries` are build outputs and are not committed to Git.

## Optional source-based per-user service installation

The scripts below remain available for developers who want to run the agent independently of the desktop installer. These paths build from source and therefore require Go. They are not required for normal desktop-app setup.

### Linux (systemd user service)

From the repository root:

    chmod +x scripts/install-agent-linux.sh scripts/uninstall-agent-linux.sh
    ./scripts/install-agent-linux.sh

Check status/logs:

    systemctl --user status homecluster-agent.service
    journalctl --user -u homecluster-agent.service -f

Stop/disable:

    systemctl --user disable --now homecluster-agent.service

Remove the service and binary while preserving the token/config:

    ./scripts/uninstall-agent-linux.sh

The agent runs as the current user and uses a restrictive systemd sandbox. To run the user service after boot without an interactive login, systemd lingering can be enabled by an administrator with `loginctl enable-linger USERNAME`. HomeCluster does not enable lingering automatically.

### Windows (per-user logon task)

From an elevated or normal PowerShell session, at the repository root:

    Set-ExecutionPolicy -Scope Process Bypass
    .\scripts\install-agent-windows.ps1

This developer script builds the agent into `%LOCALAPPDATA%\HomeCluster\bin`, registers a Task Scheduler task for the current user with a limited run level, and starts it. It is a per-user logon task, not a Windows Service.

Check status:

    Get-ScheduledTask -TaskName HomeClusterNodeAgent
    Get-ScheduledTaskInfo -TaskName HomeClusterNodeAgent

Stop:

    Stop-ScheduledTask -TaskName HomeClusterNodeAgent

Uninstall:

    .\scripts\uninstall-agent-windows.ps1

## Local network requirements

- TCP 38291: loopback-only desktop-to-agent API.
- TCP 38292: TLS enrollment and approved peer endpoint on private LAN interfaces.
- UDP 5353: mDNS/DNS-SD multicast discovery.
- If the host firewall blocks discovery, allow UDP 5353 multicast on the trusted private network.
- If the host firewall blocks pairing, allow inbound TCP 38292 only from the trusted LAN/subnet. Do not expose either port to the public internet or configure router port-forwarding.

## Security notes

- The agent runs as the current user, not root/Administrator.
- The local API binds only to `127.0.0.1` and requires a random per-user bearer token.
- The token is stored under the user's configuration directory; it is not removed by the optional uninstall scripts.
- LAN discovery never grants trust or cluster access.
- Windows now inspects the NTFS owner and DACL for the configuration directory, agent token, cluster metadata and authority key. The current user, Local System and local Administrators are the only accepted allow principals; missing/null DACLs, broad user-group grants and unsupported ACE types fail closed. The Windows ACL path has automated tests in the Windows CI job.
