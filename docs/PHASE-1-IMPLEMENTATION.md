# Phase 1 Implementation Status

**Branch:** feat/phase-1-desktop-foundation  
**Milestone:** Desktop, agent, local API and discovery/pairing foundations.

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
- [x] Developer setup and implementation docs.

## Verification not yet performed
- [ ] Go 1.27.4 tests and race detector.
- [ ] Linux desktop build and runtime on Pop!_OS.
- [ ] Windows desktop build and installer.
- [ ] mDNS discovery across two physical LAN devices.
- [ ] Local API authentication from native desktop runtime.
- [ ] Permission behavior for token storage on Windows and Linux.

The current environment used for repository editing has Go 1.23.2 and no Rust/Cargo; Go 1.27.4 and native Tauri builds could not be executed here. Source commits must not be described as passing builds.

## Remaining Phase 1 work
- [ ] Native Tauri bridge to local agent API and token access.
- [ ] Agent process lifecycle managed by desktop app.
- [ ] OS service installers and autostart controls.
- [ ] Persist cluster authority securely.
- [ ] Expose pairing API with owner approval and revocation.
- [ ] Complete mutual-TLS peer transport.
- [ ] Discovery UI and physical LAN validation.
- [ ] Real RAM/GPU/disk/network/temperature inventory.

## Next order
1. Implement the native Tauri bridge and managed process lifecycle.
2. Add service install/uninstall and start/stop controls.
3. Persist cluster authority using OS-protected storage.
4. Finish pairing API, approval UX, revocation and TLS.
5. Validate discovery/pairing on multiple physical Windows/Linux devices.
6. Only then begin resource scheduling and shared storage.
