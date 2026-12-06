# HomeCluster Node Agent

## Commands
Run from this directory:
`go mod tidy`
`go test ./...`
`go run ./cmd/homecluster-agent inventory`
`go run ./cmd/homecluster-agent serve`
`go run ./cmd/homecluster-agent discover --seconds 5`

Inventory reports real hostname, OS, architecture, logical CPU count and UTC collection time. Serve runs a loopback-only API at 127.0.0.1:38291 and creates a random 256-bit per-user token. Discovery browses mDNS and returns untrusted candidates only.

## Local API
- GET /v1/health
- GET /v1/inventory

Both require Authorization: Bearer <token>. Token is stored under the OS user configuration directory in com.homecluster.desktop/agent.token. The API rejects non-loopback peers, browser Origin headers, incorrect tokens and unsupported methods. The desktop can request mDNS discovery through the loopback API. Do not bind it to 0.0.0.0 or expose the token to browser JavaScript.

## Pairing primitives
The pairing package creates short-lived one-time invitations, verifies Ed25519 device-key proof, rejects expiry/replay and issues cluster-authority-signed membership certificates. Authority is currently in-memory only; no pairing endpoint or owner-approval UI is wired. This is not production pairing until secure transport, persisted authority, approval UX and revocation are complete.

No remote shell, arbitrary file access, resource enforcement, workload execution, or automatic trust of discovered devices is implemented.
