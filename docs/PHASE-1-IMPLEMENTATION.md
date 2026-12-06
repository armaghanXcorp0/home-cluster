# Phase 1 Implementation Status

**Branch:** feat/phase-1-desktop-foundation  
**Milestone:** Local desktop cluster creation and multi-computer LAN enrollment.

## Source implemented
- [x] Tauri desktop shell, React UI, and app icons.
- [x] Agent host inventory and authenticated loopback API.
- [x] Local first-node cluster creation and persisted cluster authority key.
- [x] mDNS/DNS-SD local network discovery and desktop candidate list.
- [x] Private-LAN TLS enrollment listener on TCP 38292.
- [x] Signed five-minute one-time invitations with all detected private interface IP addresses.
- [x] TLS server certificate pinning to the invitation authority key and IP/DNS SAN validation.
- [x] Joining-device Ed25519 identity and proof-of-possession.
- [x] Pending owner approval, approve/reject, signed membership certificate issuance, and persistent membership state.
- [x] Joining client retries the signed hostname and private IP endpoint list.
- [x] Membership certificate and device key saved locally after owner approval.
- [x] Controller connection health check using pinned TLS identity.
- [x] Owner dashboard: issue invitations, view pending requests, approve/reject, list members and revoke members.
- [x] Linux systemd user service and Windows per-user logon task installation scripts.
- [x] GitHub Actions checks for Go tests/race/vet/build, frontend build, Linux Tauri build and Windows Rust compilation.

## Automated verification
- [ ] Latest CI must pass after the most recent LAN multi-interface and UI changes.
- [ ] Check Go race detector, TLS/enrollment tests and `go vet`.
- [ ] Verify Linux Tauri package on GitHub Actions.
- [ ] Verify Windows native compile on GitHub Actions.

## Physical acceptance still required
- [ ] Install on two Pop!_OS/Linux computers connected to the same private LAN.
- [ ] Install on two Windows computers and verify firewall/mDNS behavior.
- [ ] Verify controller discovery over Wi-Fi and Ethernet.
- [ ] Verify join via `.local` hostname and private IPv4/IPv6 fallback.
- [ ] Approve on controller; confirm member joins; reboot both sides and verify reconnect.
- [ ] Revoke member and confirm its next authenticated peer request is denied.
- [ ] Confirm behavior with different subnets/VLANs and router client isolation.
- [ ] Verify Windows per-user task and Linux systemd service lifecycle on actual hosts.

## Not yet implemented (beyond this LAN membership milestone)
- [ ] Full peer-to-peer authenticated RPC for resource/compute/storage operations.
- [ ] Persistent online/offline heartbeat registry and stale-device expiry.
- [ ] Resource metrics (RAM, GPU, disks, temperatures, network throughput).
- [ ] CPU/RAM limits and resource scheduling.
- [ ] Shared storage protocol and file transfer.
- [ ] Distributed workload execution.

A successful source build is not a substitute for two physical devices on the same network. Do not mark the physical acceptance checklist complete until tested.
