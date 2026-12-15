# Phase 1 Implementation Status

**Historical baseline:** feat/phase-1-desktop-foundation  
**Milestone:** Local cluster creation and multi-computer LAN enrollment.

> This file records the original Phase 1 foundation, not the complete current product status. Later CPU workload, artifact transfer, TinyByteLM training, controller backup/restore and local Transformer/GPU qualification milestones are tracked in [IMPLEMENTATION-STATUS-AND-ACCEPTANCE.md](IMPLEMENTATION-STATUS-AND-ACCEPTANCE.md).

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
- [x] Local CPU, memory and system-volume telemetry; Linux cumulative network byte counters.
- [x] Resource-sharing opt-in, disabled by default, stored with the joining device's protected membership state.
- [x] Approved members can report fresh resource snapshots over their TLS client-certificate connection.
- [x] Controller validates member identity/report bounds, stores the latest snapshot and removes it on revocation.
- [x] Dashboard shows per-member resource reports separately; it does not sum or pool compute.
- [x] Joined member can leave through an mTLS-authenticated controller request that revokes membership before local credentials are removed.
- [x] Explicit pinned-controller rejection retires the matching protected local membership, enabling fresh enrollment.
- [x] Resource-sharing preference refreshes when the Resources screen refreshes.
- [x] Shared desktop brand/status components and pure formatting helpers are extracted from the main screen.
- [x] Pure formatting functions have Node-native unit tests.
- [x] CI bootstraps npm, Go and Rust dependency lockfiles and uses npm ci after the npm lockfile exists.
- [x] GPU model/vendor/PCI identity inventory on Linux and Windows, with optional NVIDIA driver/VRAM enrichment and bounded report validation.

## Automated verification

The local GPU/Transformer qualification milestone was delivered in PR [#7](https://github.com/armaghanXcorp0/home-cluster/pull/7), merged on 15 December 2026 after its pull-request CI run [#775](https://github.com/armaghanXcorp0/home-cluster/actions/runs/49561293472) passed. That workflow included Go agent tests, Windows ACL tests, frontend checks, Linux DEB, Windows MSI and a CPU-only PyTorch Transformer optimizer-step smoke test. The run validates the PR's software and packaging checks; it does not certify physical GPUs or cross-computer behavior.

Older run IDs below are historical evidence for the initial foundation only. Consult the current workflow attached to the latest commit before describing a build as verified.

## Physical acceptance required

- [ ] Install the DEB on two real Pop!_OS/Linux computers.
- [ ] Install the MSI on two real Windows computers; confirm install, launch and uninstall.
- [ ] Wi-Fi and Ethernet discovery.
- [ ] Join over .local hostname and private IP fallback.
- [ ] Owner approval and certificate issuance.
- [ ] Reboot controller/member and validate heartbeat reconnect.
- [ ] Revoke a member and verify the next mTLS heartbeat/report is rejected and its saved report disappears.
- [ ] Test with Wi-Fi client isolation, VLAN/subnet separation and firewall rules.
- [ ] Verify agent startup and desktop-close persistence on real Linux and Windows devices.
- [ ] Verify optional sign-in startup ON/OFF on both operating systems.
- [ ] Confirm Windows ACL validation with a real end-user installation.
- [ ] Verify local CPU/RAM/disk readings against OS tools on Linux and Windows.
- [ ] Verify Linux network byte counters against OS tools.
- [ ] Compare GPU model/vendor/device identifiers with lspci or Windows Device Manager on real devices.
- [ ] Where NVIDIA tooling is installed, compare driver version and VRAM with nvidia-smi.
- [ ] Verify opt-in/opt-out, periodic report freshness, controller display and revocation with two real devices.

### Not included in the original Phase 1 scope

The following items were outside the original foundation milestone; later milestones have since implemented some of them. Use the consolidated status document for current state.

- [ ] General authenticated peer-to-peer RPC for arbitrary resources/storage.
- [ ] Cluster-wide resource aggregation into one combined total.
- [ ] CPU/RAM/GPU workload limits, reservations or enforcement.
- [ ] GPU utilization, temperature, fan, power and battery telemetry.
- [ ] Accelerator driver/runtime readiness and workload compatibility.
- [ ] Shared storage/file transfer.
- [ ] Distributed workload execution and scheduling.
- [ ] Storage replication and controller failover.

Windows ACL validation is implemented in source with automated Windows-hosted tests; its behavior still needs confirmation on a real end-user Windows installation. Source CI is not a substitute for physical two-device acceptance tests.
