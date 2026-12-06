# HomeCluster — Phase 0 Architecture Baseline

**Status:** Proposed architecture; implementation and physical validation pending  
**Repository:** \`armaghanXcorp0/home-cluster\`  
**Default branch:** \`main\`  
**Working branch:** \`docs/phase-0-architecture\`

> Product principle: Complex technology underneath. Simple decisions and controls on the screen.

## 1. Executive summary

HomeCluster is a desktop-managed, LAN-first system for connecting a user's own Windows and Linux computers. It can coordinate selected workloads and selected-folder storage between participating computers. It cannot transparently turn heterogeneous computers into one general-purpose CPU, one physical RAM pool, or one local GPU.

Each computer remains an independent operating system with its own CPU, RAM, GPU, disks, drivers, and failure modes. The cluster controller coordinates membership, permissions, monitoring, and explicitly supported tasks. The node agent performs local operations and enforces only those limits the host operating system actually supports.

The first product milestone is intentionally narrow: install the desktop app and background agent, create or join a cluster, discover peers, securely approve a second device, display real hardware inventory, and maintain truthful online/offline status.

### 1.1 Initial architecture decision

- Desktop: Tauri 2, React, TypeScript.
- Node agent: Go, running independently of the desktop window.
- Linux background process: systemd service.
- Windows background process: Windows Service Control Manager.
- Local UI-to-agent communication: restricted OS-native IPC.
- Node-to-node communication: gRPC over mutually authenticated TLS.
- Discovery: mDNS / DNS-SD where available, with QR/code/manual local pairing fallback.
- Local metadata: SQLite.
- Storage MVP: explicitly selected shared folders and verified file transfer.
- Workloads: typed, built-in task definitions; no arbitrary remote shell.

### 1.2 Explicit first-release non-goals

- Transparent CPU pooling for arbitrary desktop applications.
- Shared physical RAM or a unified memory address space.
- Making a remote GPU appear as a local GPU to arbitrary applications.
- Unrestricted SSH, PowerShell, shell, or arbitrary remote command execution.
- Automatic disk formatting, partitioning, or whole-drive sharing.
- Distributed filesystem, replication, or controller failover in the first MVP.
- Mandatory Internet, cloud account, public IP, domain, or hosted control plane.

## 2. Feasibility and capability boundaries

| Capability | Feasibility | First-release boundary |
|---|---|---|
| Discover computers on the same LAN | Feasible | Discovery is a hint only; multicast may be blocked |
| Windows/Linux communication | Feasible | Shared protocol with OS-specific adapters and tests |
| Explicit device approval | Feasible | Short-lived invitation, user approval, device identity |
| Hardware inventory | Feasible | Some GPU and sensor details depend on drivers |
| CPU/RAM monitoring | Feasible | Values remain per-device |
| CPU/RAM enforcement | OS-dependent | Show as enforced only after verifying the host control |
| GPU discovery | Feasible | Detection does not imply remote workload compatibility |
| Remote GPU processing | Feasible for specific jobs | Requires a compatible worker/runtime and a defined task |
| Selected-folder sharing | Feasible | Implement application-managed transfer first |
| Storage replication | Advanced | Defer until consistency, conflict, and recovery behavior are designed |
| Workload retry | Feasible for safe tasks | Only idempotent or checkpointed work may be reassigned |
| High availability | Advanced | No HA claim before controller failover is implemented and tested |

The application must distinguish these states: **detected**, **configured**, **available**, **compatible**, **running**, and **verified**. A detected GPU is not automatically a working remote GPU. Aggregate compute figures must always include per-device breakdowns. Never label combined node RAM as one shared memory pool.

## 3. Platform compatibility baseline

This table is a proposed support matrix, not a claim that HomeCluster already builds or passes QA on these platforms.

| Area | Pop!_OS / Ubuntu-based Linux | Windows 10/11 |
|---|---|---|
| Desktop shell | Tauri 2 using WebKitGTK | Tauri 2 using WebView2 |
| Frontend | React + TypeScript | React + TypeScript |
| Background agent | Go binary managed by systemd | Go binary managed by Windows Service Control Manager |
| Local IPC | Unix-domain socket with restrictive permissions | Named pipe with restrictive ACL |
| Peer transport | gRPC over TLS | gRPC over TLS |
| Discovery | mDNS / DNS-SD where permitted | mDNS / DNS-SD where available; fallback is required |
| Resource enforcement | cgroups v2 only when controller and permissions are available | Windows Job Objects or other verified OS-supported mechanism |
| Local metadata | SQLite | SQLite |
| Secret storage | OS account permissions; evaluate Secret Service support and headless-service constraints | Windows-protected secret/key storage; validate service-account behavior |
| Packaging | Debian package first; AppImage after runtime testing | Signed installer; choose EXE/MSI after install/upgrade tests |

### 3.1 Compatibility rules

1. Linux packaging must validate the actual target distribution's WebKitGTK and native runtime dependencies. A package format alone does not guarantee portability.
2. Windows and Linux service installation, permissions, IPC, firewall behavior, hardware collection, and resource controls must use separate adapters.
3. A background service must not require an interactive desktop session.
4. A resource limit is only presented as enforced after the agent detects and verifies the OS mechanism and its permissions.
5. If a host cannot provide a control, display it as unavailable or advisory. Do not simulate success.
6. Other Linux distributions become supported only after packaging, service, networking, and hardware tests pass.
7. Verify the supported Windows lifecycle and release targets before each HomeCluster release.

## 4. System architecture

### 4.1 Desktop application

The desktop app provides the setup wizard, overview, device list, resource views, storage controls, workload history, security, and settings. Tauri commands expose a narrow, allow-listed API to the frontend. The frontend must not receive private keys, service credentials, or unrestricted filesystem/process access.

Closing the window must not stop the node agent.

### 4.2 Node agent

A Go agent runs separately on each participating computer. Responsibilities:

- Collect minimum necessary host inventory and health data.
- Maintain the computer's stable cryptographic identity.
- Announce a discoverable service endpoint.
- Authenticate and communicate with approved peers.
- Enforce authorized typed operations.
- Apply only verified host resource controls.
- Maintain local state and bounded operational logs.
- Report heartbeat and health status.
- Stop accepting cluster operations after revocation.

### 4.3 Cluster controller

One computer holds the controller role in the MVP. The controller owns:

- Cluster identity and membership.
- Pending pairing requests and approval decisions.
- Device role and permission assignments.
- Cluster policy and shared-folder registry.
- Workload metadata and scheduling decisions in later phases.
- Audit events for sensitive actions.

Controller redundancy is a later feature. The first implementation must make the single-controller limitation visible and documented.

### 4.4 Logical component diagram

\`\`\`mermaid
flowchart TB
    U[User] --> UI[Desktop UI]
    UI --> TAURI[Tauri command boundary]
    TAURI --> IPC[Restricted local IPC]
    IPC --> A[Go Node Agent]
    A --> DB[(Local SQLite)]
    A <--> |mTLS gRPC| B[Peer Node Agent]
    A --> DISC[LAN Discovery]
    A --> C[Controller Role]
    C --> MEMBERS[Cluster Membership]
    C --> POLICY[Permissions and Policy]
    C --> QUEUE[Future Workload Queue]
    B --> DB2[(Peer Local State)]
\`\`\`

### 4.5 Process boundary

The desktop UI is a client of the local agent, not the cluster runtime. The agent is installed and managed as a host service. UI closure, UI crash, or user sign-out must not silently stop the node. Stopping/uninstalling the service is a separate, visible operation.

### 4.6 Local IPC boundary

- Linux: protected Unix-domain socket.
- Windows: named pipe with an explicit security descriptor.
- Use typed, versioned request/response messages.
- Include operation IDs, deadlines, caller authorization, and bounded payload sizes.
- Reject unknown operations and malformed messages.
- Do not expose a generic "run command" method.
- Operations requiring elevation must explain why and request explicit approval.
- Restrict Tauri capabilities to the minimum required surface.

## 5. Discovery, identity, and pairing

### 5.1 Discovery is not authorization

mDNS/DNS-SD is used to locate a candidate HomeCluster agent on the local network. A discovered device always starts as **Not approved**. A hostname, IP address, MAC address, or discovery packet never grants cluster access.

Discovery announcements should disclose only minimum metadata needed for the device list. Do not publish credentials, private keys, shared-folder paths, or file data.

### 5.2 Pairing sequence

1. The joining computer selects **Join an Existing Cluster**.
2. The controller creates a short-lived pairing invitation with a cryptographically random challenge and expiry.
3. The joining device generates its own private key locally.
4. It sends its public key and the minimum device summary needed for approval.
5. Both applications display a matching short verification code/word sequence or QR-assisted confirmation.
6. The cluster owner reviews the device and requested role/permissions.
7. The owner explicitly approves on the controller; the joining user confirms on the joining computer.
8. The controller binds the approved identity to the joining public key and provisions its cluster credentials/certificate.
9. Both devices establish mutually authenticated TLS communication.
10. The controller records approval and granted permissions in the audit log.

### 5.3 Pairing safeguards

- Invitation is short-lived and single-use.
- QR payload must not contain a reusable password or long-lived private secret.
- Private keys are generated and retained on their own devices.
- Matching verification is checked on both screens to reduce endpoint substitution.
- A pending device cannot access shares, receive jobs, or issue cluster commands.
- Pairing attempts are rate-limited and logged.
- Revocation blocks future authenticated operations.
- Manual address entry is only a connectivity fallback; it never skips cryptographic approval.

### 5.4 Discovery fallback and limitations

Discovery may fail when multicast is disabled, clients are isolated, computers are on separate VLANs, firewall traffic is blocked, or a device is asleep. The UI should explain these possibilities in simple language and offer refresh, network selection, QR/code pairing, or manual local address entry. Static IP configuration must not be the default requirement.

Stable identity is based on cryptographic device identity, not the IP address. The agent must rediscover its current endpoint after DHCP address changes.

### 5.5 Device lifecycle

\`\`\`mermaid
stateDiagram-v2
    [*] --> Unpaired
    Unpaired --> Discovered: Agent announcement
    Discovered --> Pending: Pairing started
    Pending --> Approved: Both sides confirm
    Pending --> Rejected: Rejected or expired
    Approved --> Online: Authenticated heartbeat
    Online --> Offline: Heartbeat timeout
    Offline --> Online: Reconnect and authenticate
    Online --> Revoked: Owner revokes
    Offline --> Revoked: Owner revokes
    Revoked --> [*]
\`\`\`

## 6. Resource accounting and enforcement

### CPU

- Collect actual host model, logical processor count, utilization, and load.
- Let the user set a cluster workload budget while preserving capacity for normal computer use.
- Linux may use cgroups v2 only when required controllers and permissions are verified.
- Windows may use Job Objects or another verified supported mechanism.
- Do not report an enforced limit if only a UI setting has been saved.

### RAM

- Report physical and available memory separately for each computer.
- Maintain a per-node workload memory budget.
- Preserve memory for the OS and desktop with conservative defaults.
- Refuse/defer a job when its declared memory requirement cannot fit the target node.
- Never claim physical RAM has been merged.

### GPU

Use explicit capability stages:

1. Adapter detected.
2. Driver/runtime detected.
3. Backend available.
4. Requested workload compatible.
5. Workload executed and output verified.

Initial GPU manager may be inventory-only. Remote GPU execution is added only for named, tested workloads and compatible backends. NVIDIA, AMD, and Intel support must be proven separately.

### Temperature and power

- Report temperature only when a supported sensor provides a valid reading.
- Missing readings are **Unavailable**, never zero.
- Pause/throttle on thermal conditions only after sensors and policy are validated.
- AC/battery protection is not advertised until tested on each supported platform and device class.

### Capacity language

Use "available across connected computers" with a per-device breakdown. Do not use "unified RAM", "combined local CPU", or "one GPU".

## 7. Storage safety model

### 7.1 MVP approach

Share only folders explicitly selected by the user. Do not expose whole drives, system directories, or disks by default. Never format, repartition, or erase an existing drive.

### 7.2 Safety requirements

- Show the full folder path and access mode before saving.
- Require explicit read-only or read/write permission.
- Canonicalize and validate paths against approved roots.
- Prevent path traversal and unsafe symlink/reparse-point escapes.
- Use quotas and check free space before a transfer.
- Stream into a temporary destination.
- Calculate and verify a cryptographic checksum.
- Finalize completed writes atomically where the filesystem supports it.
- Preserve interrupted-transfer state and never silently overwrite a valid destination.
- Handle disk-full, destination removal, network interruption, and duplicate writes.
- Log share creation, access changes, writes, deletion (when later supported), and revocation.
- Do not implement remote delete in the initial storage milestone.

A primary folder without a replica is a single point of failure. Replication consumes additional physical storage and is not a substitute for independent backup/retention.

### 7.3 Replication gate

Do not start replication until transfer integrity, interrupted transfer recovery, duplicate/conflict behavior, disk-full handling, and node-disconnect recovery have repeatable passing tests.

## 8. Security threat model

| Threat | Required mitigation |
|---|---|
| Unknown device announces itself | Discovery never grants trust; show as unapproved |
| Fake or intercepted pairing | Expiring challenge, two-sided approval, matching verification, public-key binding |
| Replayed requests | Nonces/request IDs, expiry, idempotency rules |
| Stolen node state | Per-device identity, protected key storage, revocation |
| Malicious workload input | Typed task allow-list, validation, time/resource limits; no arbitrary shell |
| Path traversal | Canonical root-bound filesystem operations |
| Compromised UI | Narrow Tauri capability surface and authenticated local IPC |
| LAN denial of service | Rate limits, bounded payloads, deadlines, concurrency caps |
| Stale node status | Heartbeat timeout and explicit Offline state |
| Malicious update | Verify signed update metadata/artifacts before installation |
| Privilege escalation | Least-privilege service, narrow elevated helper, explicit consent |

### Security invariants

1. No unauthenticated peer can run a workload or access a share.
2. Discovery metadata does not establish identity or permissions.
3. No unrestricted remote shell is part of normal cluster operations.
4. Every sensitive operation checks the caller's identity and permissions.
5. All filesystem operations remain within explicitly approved roots.
6. Privileged actions explain why elevation is required.
7. Revocation is logged and prevents future operations.
8. Private keys and credentials are never committed to Git.
9. Logs do not contain credentials, private keys, or file contents.
10. Unsupported security controls are reported as unavailable, not silently assumed enabled.

## 9. UI/UX screen inventory

### First-run wizard

1. **Welcome** — Create a New Cluster / Join an Existing Cluster.
2. **Find Computers** — Show hostname, OS, CPU, RAM, GPU, storage summary, connection type, and approval state.
3. **Approve Connection** — QR/code verification, matching confirmation, and owner approval.
4. **Choose Roles** — Cluster Manager, Computing Device, Storage Device, or Combined Role, with plain-language explanations.
5. **Choose Contribution** — CPU, RAM, GPU permission, storage, and network limits with safe recommendations.
6. **Choose Primary Storage** — Explicit folder selection, access mode, quota, and no-formatting assurance.
7. **Review** — Devices, per-device capacity, roles, storage shares, and security summary.
8. **Cluster Ready** — Real status, connected devices, and any unavailable capabilities.

### Main navigation

- Overview
- My Devices
- Compute Resources
- Storage Manager
- GPU Manager
- Workloads
- Network
- Monitoring
- Security
- Settings

### UX rules

- Never use fake data or fabricated success states in production views.
- Explain errors in plain language and provide a safe next action.
- Prefer "Computer", "Shared folder", and "Connection" over specialist terminology.
- Put advanced diagnostics behind an optional details view.
- Distinguish detected, configured, available, compatible, and working.
- Show disconnected devices as Offline after heartbeat expiry.
- Do not use color alone to communicate status.
- Terminal commands are not the default repair workflow.

## 10. Proposed repository structure

This is the target structure, not a statement that these folders already exist.

\`\`\`text
home-cluster/
├── apps/
│   └── desktop/
│       ├── src/
│       │   ├── app/
│       │   ├── components/
│       │   ├── features/
│       │   ├── hooks/
│       │   ├── lib/
│       │   └── styles/
│       ├── src-tauri/
│       │   ├── capabilities/
│       │   └── src/
│       └── package.json
├── services/
│   └── node-agent/
│       ├── cmd/homecluster-agent/
│       ├── internal/
│       │   ├── agent/
│       │   ├── discovery/
│       │   ├── identity/
│       │   ├── inventory/
│       │   ├── ipc/
│       │   ├── platform/
│       │   ├── storage/
│       │   └── transport/
│       └── go.mod
├── proto/homecluster/v1/
├── packaging/
│   ├── linux/
│   └── windows/
├── tests/
│   ├── integration/
│   ├── hardware/
│   └── security/
├── docs/
│   ├── decisions/
│   └── diagrams/
└── .github/workflows/
\`\`\`

Keep platform-specific code behind small interfaces. Avoid creating packages for trivial types unless implementation complexity justifies them.

## 11. Phase 1 MVP requirements

| ID | Requirement | Acceptance criteria |
|---|---|---|
| HC-001 | Linux desktop install | Supported Linux machine opens the setup wizard |
| HC-002 | Windows desktop/service install | Supported Windows machine opens UI and reports service status |
| HC-003 | Create cluster | First node receives a persistent cluster identity |
| HC-004 | Discover peers | Candidate devices appear but remain unapproved |
| HC-005 | Pair a device | Both sides confirm matching verification and owner approves |
| HC-006 | Reject/expire invitation | Rejected or expired pairing cannot access cluster features |
| HC-007 | Authenticate peers | Approved nodes communicate with mutual authentication |
| HC-008 | Hardware inventory | UI displays actual host-reported inventory |
| HC-009 | Online/offline state | Heartbeat expiry transitions node to Offline |
| HC-010 | Restart/reconnect | Approved device identity survives service and machine restart |
| HC-011 | Close desktop window | Background agent remains active |
| HC-012 | Revoke device | Revoked device cannot perform subsequent cluster operations |

### Non-functional acceptance

- A non-technical user completes create/join/pair without typing terminal commands.
- Normal local cluster operation does not require Internet.
- Service lifecycle is independent from UI lifecycle.
- No fake telemetry is used.
- Pairing invitations expire and are single-use.
- Malformed, oversized, unauthenticated, and unsupported requests are rejected.
- Identity survives reboot.
- Errors are understandable and actionable.
- Uninstall does not delete user-selected shared data.

### Explicit Phase 1 exclusions

No distributed workload scheduler, remote GPU execution, unified memory, storage replication, or controller failover is considered complete in Phase 1.

## 12. Development roadmap and exit gates

### Phase 0 — Research and architecture
- Feasibility, platform compatibility, and security baseline.
- Device identity, pairing, and protocol design.
- Local IPC boundaries.
- UI flow and acceptance criteria.
- Physical hardware inventory.

**Exit gate:** Architecture and risks reviewed; unsupported pooling claims excluded.

### Phase 1 — Desktop MVP
- Tauri desktop shell.
- Go node agent.
- OS-specific service installer.
- Restricted local IPC.
- LAN discovery.
- Secure pairing and revocation.
- Device inventory and heartbeat.
- Linux/Linux and Windows/Linux physical integration tests.

**Exit gate:** A non-technical user creates a cluster, approves a second physical computer, sees real inventory and online/offline status, and may close the UI without stopping the service.

### Phase 2 — Resource visibility and controls
- CPU/RAM telemetry.
- Verified per-OS limits.
- GPU/storage inventory.
- Reservations and power-aware status.

**Exit gate:** Each displayed control is enforced and tested, or visibly marked advisory/unavailable.

### Phase 3 — Selected-folder storage
- Folder selection and permissions.
- Transfer protocol and quotas.
- Checksums and interrupted transfer recovery.
- Disk-full and unplugged-drive handling.

**Exit gate:** Integrity and recovery tests pass on supported Linux and Windows hosts.

### Phase 4 — Distributed workloads
- Versioned task definitions.
- Queue, scheduler, progress, cancellation, retry.
- Built-in independent file/CPU tasks.
- Resource-aware placement.

**Exit gate:** A task runs on another physical node and produces a verified output.

### Phase 5 — Replication and recovery
- Replication policy and conflict behavior.
- Replica health and repair.
- Retry/reassignment where safe.
- Failure and recovery testing.

**Exit gate:** Failure scenarios pass; product claims match measured behavior.

### Phase 6 — Advanced GPU workloads
- NVIDIA/AMD-specific backends.
- Compatibility matrix.
- Real workload and output validation.

**Exit gate:** Only tested workload/backend combinations are advertised as supported.

## 13. Initial hardware verification plan

The project owner reported the following lab. These details are not yet independently verified by HomeCluster.

| Device | Reported hardware | Must verify |
|---|---|---|
| Linux Laptop A | Intel Core i7-2700MQ as reported, 8 GB RAM, Pop!_OS, NVIDIA GPU | Exact CPU, RAM, GPU device ID, driver, disk, Ethernet/Wi-Fi |
| Linux Laptop B | Intel Core i7-2700MQ as reported, 8 GB RAM, Pop!_OS, NVIDIA GPU | Verify independently; do not assume identical hardware |
| Windows Desktop C | Intel Core i5, about 3.4 GHz, 16 GB RAM, Windows, AMD Radeon RX 5500 XT | Exact CPU SKU, Windows build, GPU driver/device ID, disk, Ethernet/Wi-Fi |

Reported physical memory totals approximately 32 GB across three computers. It is not one shared memory pool.

### Physical test matrix

1. Linux A discovers Linux B.
2. Linux A discovers Windows C.
3. Windows C discovers Linux A.
4. Both sides approve and pair.
5. Wrong verification code is rejected.
6. Expired invitation is rejected.
7. Replayed pairing request is rejected.
8. Unknown device remains unapproved.
9. Service survives UI close.
10. Service starts after reboot.
11. Wi-Fi loss and recovery.
12. Ethernet loss and recovery.
13. DHCP address change.
14. Firewall block is explained in the UI.
15. Sleep/power-off results in Offline state.
16. Revoked node cannot reconnect.
17. Malformed/oversized RPC request is rejected.
18. Uninstall preserves shared user data and removes only HomeCluster-owned configuration.

For every test, record OS build, desktop build, agent build, network type, steps, expected result, actual result, logs, and pass/fail. Simulated tests do not replace physical tests.

## 14. Major risks and mitigations

| Risk | Mitigation |
|---|---|
| Multicast blocked by router/Wi-Fi | QR/code/manual local pairing fallback |
| OS/hardware differences | Platform adapters and independent test matrix |
| Older laptops have limited RAM | Lightweight agent, conservative defaults, bounded queues |
| Firewall blocks discovery | Explain issue and request narrowly scoped approval |
| cgroups not delegated | Verify availability; use advisory mode otherwise |
| GPU/runtime incompatibility | Discovery first; workload-specific backends later |
| Interrupted file transfer | Temporary files, checksum, atomic finalization, recovery metadata |
| Node disappears | Heartbeat timeout and explicit Offline state |
| Excessive service privilege | Least privilege and narrow elevation helper |
| Scope expands too quickly | Phase exit gates; defer advanced features until prerequisites pass |

## 15. Assumptions requiring validation

- Exact CPU and NVIDIA GPU models in both Linux laptops.
- Exact CPU SKU and Windows version/build on the desktop.
- Whether all three computers are on the same subnet.
- Whether Wi-Fi and Ethernet are bridged on the router.
- Whether AP/client isolation or multicast filtering is enabled.
- Whether required firewall rules can be added with clear consent.
- Secure key storage behavior for a headless service on each OS.
- Tauri build/runtime compatibility on the installed Pop!_OS release.
- GPU workload compatibility for a specific chosen workload.
- Availability and reliability of temperature and battery sensors.

Do not silently convert any assumption into a supported product claim.

## 16. Official technical references

These references are starting points for implementation research; they do not prove that HomeCluster has passed compatibility testing.

- Tauri 2 prerequisites: https://v2.tauri.app/start/prerequisites/
- Tauri capabilities: https://v2.tauri.app/security/capabilities/
- Tauri WebView versions: https://tauri.app/reference/webview-versions/
- Windows Services: https://learn.microsoft.com/en-us/windows/win32/services/about-services
- Windows Firewall: https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall
- gRPC authentication: https://grpc.io/docs/guides/auth/
- grpc-go: https://github.com/grpc/grpc-go
- Linux cgroups v2: https://docs.kernel.org/admin-guide/cgroup-v2.html
- Multicast DNS: https://www.rfc-editor.org/rfc/rfc6762
- DNS-Based Service Discovery: https://www.rfc-editor.org/rfc/rfc6763

## 17. Definition of done for this document

This file is an architecture baseline only. It does not implement or prove any product capability. A feature may be marked implemented only when source code exists, builds on its supported targets, has automated tests where practical, and passes relevant physical-device acceptance tests.
