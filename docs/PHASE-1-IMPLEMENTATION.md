# Phase 1 Implementation Status

**Branch:** feat/phase-1-desktop-foundation

## Implemented source
- [x] Tauri 2 desktop shell and React/TypeScript UI.
- [x] Go host inventory CLI.
- [x] Per-user 256-bit agent token.
- [x] Loopback-only authenticated local API with health/inventory endpoints.
- [x] Native Tauri commands for authenticated health and inventory requests; token remains in Rust host.
- [x] Foreground agent server with graceful signal shutdown.
- [x] mDNS candidate discovery (untrusted).
- [x] One-time Ed25519 invitation/device-proof pairing primitives, expiry/replay rejection and signed membership certificate issuance.
- [x] Linux systemd user-service unit and install/uninstall scripts.
- [x] CI workflows for Go tests/vet/build, frontend build and Linux Tauri build.
- [x] Developer and service documentation.

## Not verified yet
- [ ] GitHub Actions workflow result.
- [ ] Go 1.27.4 race tests and vet.
- [ ] Pop!_OS native Tauri build and runtime.
- [ ] Windows build/installer and token ACL behavior.
- [ ] Two-device physical LAN discovery.
- [ ] End-to-end desktop bridge against a running local agent.

The editing environment had Go 1.23.2 and no Rust/Cargo, so native compilation was not possible here. Do not treat source commits as successful builds.

## Remaining Phase 1
- [x] Overview calls native Tauri commands and displays actual local agent health/host inventory when connected.
- [ ] Desktop-managed agent process lifecycle.
- [ ] Windows service installer and lifecycle controls.
- [ ] Secure persisted cluster authority.
- [ ] Pairing API, owner approval UI, revocation and mutual TLS.
- [ ] Discovery/pairing UI and physical LAN validation.
- [ ] Real RAM/GPU/disk/network/temperature inventory.

## Next order
1. Wire the native commands into dashboard UI with truthful unavailable/connected states.
2. Add process lifecycle controls and Windows service installer.
3. Persist cluster authority securely.
4. Complete pairing API, approval UX, revocation and mutual TLS.
5. Validate on multiple physical Windows/Linux devices.
