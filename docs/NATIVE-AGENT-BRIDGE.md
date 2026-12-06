# Native Desktop-to-Agent Bridge

The Tauri Rust host exposes two native commands to the React UI:

- `agent_health` — authenticated request to the local agent health endpoint.
- `agent_inventory` — authenticated request for real host inventory.

The native process reads the token from the same per-user configuration directory used by the Go agent. The token is not passed to React/browser JavaScript. Requests are fixed to 127.0.0.1:38291, use a three-second timeout, disable environment proxies, and send a bearer token.

## Start the agent

The bridge does not start or install the agent yet. Start it separately using the foreground command or the Linux systemd user service documented in AGENT-SERVICE.md.

## Security boundary

The API uses loopback HTTP plus a high-entropy local bearer token. It is not TLS and is not intended for LAN use. The token file is protected by OS user-directory permissions on Linux/macOS and inherited per-user ACLs on Windows; Windows ACL hardening still requires platform validation. Never send the token to the webview, log it, or bind the agent to a LAN interface.

The UI should show an unavailable state if the agent is not running; it must not synthesize metrics.
