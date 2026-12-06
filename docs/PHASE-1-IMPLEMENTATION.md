# Phase 1 Implementation Status

**Branch:** feat/phase-1-desktop-foundation

## Implemented source
- [x] Tauri 2 desktop shell and React/TypeScript UI.
- [x] Desktop app icons and Linux/Windows bundle configuration.
- [x] Overview, create-cluster draft and join-cluster draft screens.
- [x] Dashboard native command calls for local agent health and host inventory.
- [x] Go host inventory CLI.
- [x] Per-user 256-bit agent token.
- [x] Loopback-only authenticated local API with health/inventory endpoints.
- [x] Foreground agent server with graceful signal shutdown.
- [x] mDNS discovery of untrusted candidate peers.
- [x] One-time Ed25519 invitation/device-proof pairing primitives, expiry/replay rejection and signed membership certificate issuance.
- [x] Linux systemd user-service unit and install/uninstall scripts.
- [x] Windows per-user Task Scheduler startup install/uninstall scripts.
- [x] CI workflows for Go tests/vet/build, frontend build and Linux/Windows native checks.
- [x] Developer, service, bridge and implementation documentation.

## Verification
- [x] Go node-agent tests/race detector/vet/build passed on GitHub Actions for commit 6431d0c.
- [x] Frontend TypeScript/Vite build passed on GitHub Actions for commit 6431d0c.
- [ ] Linux Tauri build — failed before icon assets were added; rerun after icon fix.
- [ ] Windows native check — failed before icon assets were added; rerun after icon fix.
- [ ] Windows installer / per-user task runtime needs a physical Windows test.
- [ ] Pop!_OS native desktop runtime and local service need a physical-device test.
- [ ] mDNS discovery across two physical LAN devices.
- [ ] Complete pairing workflow and mutual TLS.

The repository editing environment does not run on the user's physical Windows/Pop!_OS machines. Source commits must not be described as physical-device acceptance.

## Still not complete for Phase 1
- [ ] Persist cluster authority securely.
- [ ] Expose pairing request/approval API with owner confirmation and revocation.
- [ ] Complete mutual-TLS peer transport and trust bootstrap.
- [ ] Discovery, invite and approval screens wired to the protocol.
- [ ] Validate two-device pairing and reconnect/revoke on physical Windows/Linux machines.
- [ ] Real RAM/GPU/disk/network/temperature collection.

## Next milestones
1. Rerun Windows/Linux native builds after adding app icons.
2. Persist the cluster authority key and node identity using OS-protected storage.
3. Implement request -> owner approval -> certificate issuance -> mutual TLS.
4. Wire discovery and pairing UX to the protocol.
5. Validate on the actual Linux laptops and Windows desktop.
