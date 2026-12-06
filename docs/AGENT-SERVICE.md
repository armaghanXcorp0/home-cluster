# Node Agent Service

## Linux user service

The repository includes a systemd **user** unit. It runs as the logged-in user, not as root, and the local API remains bound to 127.0.0.1.

From the repository root:

    chmod +x scripts/install-agent-linux.sh scripts/uninstall-agent-linux.sh
    ./scripts/install-agent-linux.sh

Check status and logs:

    systemctl --user status homecluster-agent.service
    journalctl --user -u homecluster-agent.service -f

Stop/disable:

    systemctl --user disable --now homecluster-agent.service

Uninstall the service and binary (keeps the token/config):

    ./scripts/uninstall-agent-linux.sh

To allow the user service to start after boot without an interactive login, systemd lingering can be enabled by an administrator with `loginctl enable-linger USERNAME`. HomeCluster does not enable lingering automatically.

## Security notes

- Service runs as the current user, without root privileges.
- systemd sandboxing is enabled where supported.
- The agent token remains in the user's config directory and is not deleted by uninstall.
- The service only exposes a loopback API; LAN discovery is separate and does not authenticate peers.
- Review the unit before installing it on a production machine.

## Windows

The Go agent can run in a terminal on Windows:

    go run ./cmd/homecluster-agent serve

A Windows Service wrapper/installer and native desktop-managed process lifecycle are not yet included. Do not register an ad-hoc service with an unreviewed third-party wrapper.
