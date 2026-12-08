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
- [x] Linux systemd user service and Windows per-user Task Scheduler lifecycle scripts (optional source-based developer path).
- [x] Linux DEB and Windows MSI bundle hooks that compile and include a native Go agent.
- [x] Desktop starts the bundled agent on first launch without requiring Go on the user's PC.
- [x] Optional per-user OS sign-in startup setting in the overview; off by default.
- [x] Windows NTFS owner/DACL validation for the config directory, agent token, cluster metadata and authority private key.
- [x] Windows ACL allowlist tests and a dedicated Windows node-agent CI job.

## Latest verified installer baseline

GitHub Actions run [48089197591](https://github.com/armaghanXcorp0/home-cluster/actions/runs/48089197591), for commit `0b8ba07c2f1128d7968d6d86c850a40848c53a0d`, completed successfully:

- [x] Linux Go race tests, vet and agent build.
- [x] Windows node-agent tests, ACL tests, vet and agent build.
- [x] Desktop TypeScript/Vite build.
- [x] Linux DEB installer packaging.
- [x] Windows MSI installer packaging.
- [x] Linux DEB inspected: the package contains `usr/bin/homecluster-desktop` and `usr/lib/HomeCluster/binaries/homecluster-agent`.
- [x] Linux and Windows installer artifacts were generated from that build.

Resource telemetry was added after this verified baseline. Its Go, frontend and installer checks are pending the CI run for the current branch head.

## Physical acceptance required

- [ ] Install the DEB on two real Pop!_OS/Linux computers.
- [ ] Install the MSI on two real Windows computers; confirm install, launch and uninstall.
- [ ] Wi-Fi and Ethernet discovery.
- [ ] Join over .local hostname and private IP fallback.
- [ ] Owner approval and certificate issuance.
- [ ] Reboot controller/member and validate heartbeat reconnect.
- [ ] Revoke a member and verify the next mTLS heartbeat is rejected.
- [ ] Test with Wi-Fi client isolation, VLAN/subnet separation and firewall rules.
- [ ] Verify agent startup and desktop-close persistence on real Linux and Windows devices.
- [ ] Verify optional sign-in startup ON/OFF on both operating systems.
- [ ] Confirm Windows ACL validation with a real end-user installation.
- [ ] Verify local CPU/RAM/disk readings against OS tools on Linux and Windows.
- [ ] Verify Linux network byte counters against OS tools.

## Not included in Phase 1

- [ ] General authenticated peer-to-peer RPC for resource/storage data.
- [ ] Cluster-wide resource aggregation and resource reservation.
- [ ] CPU/RAM/GPU workload limits or enforcement.
- [ ] GPU and hardware sensor inventory/telemetry.
- [ ] Shared storage/file transfer.
- [ ] Distributed workload execution and scheduling.
- [ ] Storage replication and controller failover.

Windows ACL validation is implemented in source with automated Windows-hosted tests; its behavior still needs confirmation on a real end-user Windows installation. Source CI is not a substitute for physical two-device acceptance tests.
