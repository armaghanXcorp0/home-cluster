# HomeCluster — Architecture as Built

Snapshot: 13 December 2026. This document distinguishes existing implementation from the target architecture in Phase 0.

## Current implementation

| Area | Implemented design | Boundary |
|---|---|---|
| Desktop | Tauri 2, Rust commands, React 19, TypeScript and Vite | Single main screen hub; shared brand/status components and formatting helpers extracted |
| Local agent | Go 1.27 binary bundled into installers | Started by desktop; not a Windows Service Control Manager service |
| Desktop-to-agent | Authenticated HTTP on 127.0.0.1:38291 with a per-user bearer token | Loopback only; browser Origin requests rejected |
| Discovery | mDNS/DNS-SD over UDP 5353 | Candidate discovery never grants trust |
| Enrollment/peer operations | HTTPS/TLS on private interfaces, TCP 38292 | Signed one-use invitation, pinned authority key, Ed25519 identity and membership certificate |
| Controller persistence | Protected JSON files and persisted Ed25519 authority key | Single controller, no high availability |
| Presence | mTLS heartbeat every 30 seconds | ONLINE/OFFLINE last-seen status only |
| Resource telemetry | Linux/Windows CPU, memory and system volume; Linux network counters; GPU adapter model/vendor/PCI identity | Optional driver/VRAM details only where exposed; no GPU utilization or compute pooling |
| Resource contribution | Explicit member opt-in for telemetry | Telemetry is not workload execution or resource reservation |
| Storage | Protected local selected-folder registry, file browsing handlers, and content-addressed artifact store with mTLS peer manifest/chunk APIs | Artifact desktop upload/download UI and agent-driven transfer orchestration remain incomplete |
| Packaging | Linux DEB and Windows MSI with bundled agent | CI packaging exists; physical install QA remains |
| Persistence | Protected per-user JSON files | SQLite not implemented |

## Phase 0 proposal versus Phase 1 source

The Phase 0 document proposes gRPC, native IPC, SQLite, Linux systemd and a Windows Service Control Manager service. Implemented Phase 1 instead uses loopback HTTP for UI-to-agent calls, HTTPS/mTLS for selected LAN operations, JSON persistence, an optional systemd user-service developer path and a per-user Windows lifecycle. Proposed architecture is not shipped functionality.

## Security boundaries

- The local API uses a high-entropy per-user bearer token, checks loopback peers and rejects browser Origin requests.
- The LAN listener binds private interfaces, not public wildcard addresses.
- Pairing invitations are signed, expire and are single-use.
- Joining nodes create their own Ed25519 identity; the controller signs membership only after owner approval.
- The client pins the LAN certificate to the authority public key in the signed invitation.
- Sensitive member operations verify active client certificates.
- Resource sharing is opt-in and disabled by default.
- Voluntary leave asks the pinned controller to revoke the authenticated member before local key/certificate removal.
- Explicit rejection by the pinned controller retires only the matching protected local membership.
- There is no arbitrary remote shell.

## CI versus physical acceptance

Previous feature-branch CI run 48110287534 on 8 December 2026 passed Linux/Windows Go tests, frontend build, Linux DEB and Windows MSI. Audit-fix changes need their own successful run.

Physical testing remains required for cross-OS discovery/enrollment, Windows ACL behavior on end-user install, startup lifecycle, DHCP reconnect, firewall/client isolation, OS resource-reading and GPU inventory comparison, and revoke/rejoin end-to-end.

## Planned, not shipped

SQLite, generic gRPC, task scheduling, workload reservations/enforcement, GPU utilization and execution, accelerator readiness checks, complete remote-folder transfer, replication and controller failover remain future milestones with separate security reviews and acceptance gates. Basic GPU model/vendor inventory is implemented.
