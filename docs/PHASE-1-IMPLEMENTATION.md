# Phase 1 Implementation Status

**Branch:** feat/phase-1-desktop-foundation  
**Milestone:** Desktop, agent, local API, discovery and pairing foundations.

## Implemented source
- [x] Tauri 2 desktop shell and React/TypeScript UI.
- [x] Overview, create-cluster draft and join-cluster draft screens.
- [x] Honest disconnected states; no simulated metrics.
- [x] Go host inventory CLI.
- [x] Persistent per-user 256-bit agent token with restrictive file permissions.
- [x] Loopback-only local API with token authentication, Origin rejection, method restrictions, health and inventory endpoints.
- [x] Foreground agent server with signal-based graceful shutdown.
- [x] mDNS discovery of untrusted candidate peers.
- [x] One-time invitation, Ed25519 device proof, expiry/replay rejection and signed membership certificate primitives.
- [x] Linux systemd user-service unit and install/uninstall scripts.
- [x] CI workflows for Go tests/vet/build, frontend build and Linux Tauri build.
- [x] Developer setup, service and implementation docs.

## Verification status
- [ ] CI has not yet run on GitHub; inspect Actions after push.
- [ ] Go race tests and vet need CI confirmation.
- [ ] Linux desktop runtime on Pop!_OS needs physical-machine verification.
- [ ] Windows desktop build and installer need a Windows runner/device.
- [ ] mDNS discovery across two physical LAN devices needs validation.
- [ ] Local API needs native desktop integration and token access.
- [ ] Token permission behavior needs Windows/Linux validation.

The editing environment had Go 1.23.2 and no Rust/Cargo; native builds could not be executed here. Source commits must not be described as passing builds.

## Remaining Phase 1 work
- [ ] Native Tauri bridge to local agent API and secure token access.
- [ ] Desktop-managed agent process lifecycle.
- [ ] Windows service installer and lifecycle controls.
- [ ] Persist cluster authority securely.
- [ ] Expose pairing API with owner approval and revocation.
- [ ] Complete mutual-TLS peer transport.
- [ ] Discovery and pairing UI.
- [ ] Real RAM/GPU/disk/network/temperature inventory.

## Next order
1. Implement the native Tauri bridge and managed process lifecycle.
2. Complete Windows service install/uninstall and start/stop controls.
3. Persist cluster authority securely using OS-protected storage.
4. Finish pairing API, approval UX, revocation and mutual TLS.
5. Validate discovery/pairing on multiple physical Windows/Linux devices.
6. Only then begin resource scheduling and shared storage.
