# Node Agent Lifecycle

The Go agent runs independently of the HomeCluster desktop window. Platform startup behavior is installed per user, without automatically granting the agent administrator/root privileges.

## Linux (systemd user service)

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

The agent runs as the current user, uses a loopback-only local API, and has a restrictive systemd sandbox. To run the user service after boot without an interactive login, systemd lingering can be enabled by an administrator with `loginctl enable-linger USERNAME`. HomeCluster does not enable lingering automatically.

## Windows (per-user logon task)

From an elevated or normal PowerShell session, at the repository root:

    Set-ExecutionPolicy -Scope Process Bypass
    .\scripts\install-agent-windows.ps1

The script builds the agent into `%LOCALAPPDATA%\HomeCluster\bin`, registers a Task Scheduler task for the current user with a limited run level, and starts it. It starts again at that user's next logon and continues running after the desktop window closes.

Check status:

    Get-ScheduledTask -TaskName HomeClusterNodeAgent
    Get-ScheduledTaskInfo -TaskName HomeClusterNodeAgent

Stop:

    Stop-ScheduledTask -TaskName HomeClusterNodeAgent

Uninstall:

    .\scripts\uninstall-agent-windows.ps1

This is a per-user logon task, not a Windows Service. That is intentional in this milestone: the agent runs as the same user whose token is stored in that user's AppData directory. A true Windows Service needs a separate service identity, protected machine-level credential provisioning, ACL hardening, and installer/uninstaller testing before it should be shipped.

## Local network requirements

- The Go agent uses TCP 38291 on 127.0.0.1 only for desktop-to-agent API calls.
- The TLS enrollment and approved peer endpoint uses TCP 38292 on private LAN interfaces only.
- mDNS/DNS-SD discovery uses UDP 5353 multicast on the local network.
- If the host firewall blocks discovery, allow UDP 5353 multicast on the trusted private network.
- If the host firewall blocks pairing, allow inbound TCP 38292 only from the trusted LAN/subnet. Do not expose either port to the public internet or configure router port-forwarding.

## Security notes

- The agent runs as the current user, not root/Administrator.
- The local API binds only to 127.0.0.1 and requires a random bearer token.
- The token is stored under the user's config directory; it is not removed by these uninstall scripts.
- LAN discovery does not grant trust or cluster access.
- Review the scripts and service definition before using them on a production machine.
