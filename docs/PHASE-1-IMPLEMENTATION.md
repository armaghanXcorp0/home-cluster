# Phase 1 Implementation Status

**Branch:** feat/phase-1-desktop-foundation  
**Milestone:** Local cluster creation and multi-computer LAN enrollment.

## Implemented source
- [x] Tauri desktop shell, React UI, and app icons.
- [x] Go agent host inventory and authenticated loopback API.
- [x] Local first-node cluster creation and persisted cluster authority key.
- [x] mDNS/DNS-SD discovery and nearby-device UI.
- [x] Private-LAN TLS enrollment listener on TCP 38292.
- [x] Signed five-minute invitations with private interface IP fallbacks.
- [x] TLS pinning to invitation authority key and IP/DNS SAN validation.
- [x] Joining device proof-of-possession using a new Ed25519 key.
- [x] Owner pending-request approval/rejection.
- [x] Signed membership certificates and persistent member/revocation state.
- [x] Controller reconnect health using mutual TLS client certificates.
- [x] Thirty-second member heartbeat and ONLINE/OFFLINE last-seen state.
- [x] Dashboard invitation, pending approval, member listing and revoke controls.
- [x] Linux systemd user service and Windows per-user Task Scheduler lifecycle scripts.
- [x] GitHub Actions for Go tests/race/vet/build, frontend build, Linux Tauri and Windows native compilation.

## Automated verification
- [ ] Latest GitHub Actions run for current branch head must finish successfully.
- [ ] Confirm Go race tests, vet and agent build.
- [ ] Confirm frontend and native desktop builds on Linux/Windows runners.

## Physical acceptance required
- [ ] Two Pop!_OS/Linux computers on the same private LAN.
- [ ] Two Windows computers; validate firewall and mDNS.
- [ ] Wi-Fi and Ethernet discovery.
- [ ] Join over .local hostname and private IP fallback.
- [ ] Owner approval and certificate issuance.
- [ ] Reboot controller/member and validate heartbeat reconnect.
- [ ] Revoke a member and verify the next mTLS heartbeat is rejected.
- [ ] Test with Wi-Fi client isolation, VLAN/subnet separation and firewall rules.
- [ ] Verify actual per-user startup service behavior on each OS.

## Not included in this LAN-membership milestone
- [ ] General authenticated peer-to-peer RPC for resources/storage.
- [ ] RAM/GPU/disk/temperature/network metrics.
- [ ] CPU/RAM resource scheduling or pooling.
- [ ] Shared storage/file transfer.
- [ ] Distributed workload execution.

Source CI is not a substitute for the physical two-device acceptance tests.
