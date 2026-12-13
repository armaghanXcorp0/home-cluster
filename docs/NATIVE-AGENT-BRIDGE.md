# Native Desktop-to-Agent Bridge

The Tauri Rust host exposes authenticated commands to the React UI for agent health, real host inventory, cluster state, discovery, invitations, joining, membership approval/rejection, revocation and controller connection status.

The native process reads the random bearer token from the per-user HomeCluster configuration directory. The token is never passed to React/browser JavaScript. Requests to the local API are fixed to `127.0.0.1:38291`, disable environment proxies and use bounded timeouts.

## Agent lifecycle

The desktop application bundles the platform-native Go agent in its Linux DEB and Windows MSI installer. On desktop launch the UI invokes the native bridge to check and start the bundled agent when it is not already responding. Go is a build-time dependency only; end users do not need Go or a separate terminal-based service installation.

The agent runs as the current user, keeps its management API bound to loopback, and continues running after the desktop window closes. After a full computer restart, open HomeCluster once unless optional **Start HomeCluster when I sign in** has been enabled in the overview screen. That opt-in setting registers the desktop application with the operating system's per-user startup mechanism; it is off by default.

## Security boundary

The local management API uses loopback HTTP plus a high-entropy local bearer token. It is not TLS and is not intended for LAN use. The token is not exposed to the webview, logged, or sent over the network.

On Unix-like systems, private files and directories are checked against restrictive owner-only permissions. On Windows, the agent inspects NTFS owner and DACL information for its private configuration directory and sensitive files; untrusted broad principals and unsupported ACE types are rejected. Automated Windows ACL tests run in GitHub Actions, but real-device Windows installation and ACL behavior still require physical confirmation.

The UI must show an unavailable state if the agent cannot start; it must not synthesize hardware metrics.
