# HomeCluster Physical Acceptance Report

Complete this report on real Pop!_OS laptops and the Windows computer. CI success does not substitute for physical-device checks.

## Test environment
- Date/time:
- Desktop version / commit:
- Agent version:
- Controller computer / OS build:
- Joining computer / OS build:
- Router / network:
- Wi-Fi or Ethernet:
- Firewall profile:
- CPU / RAM / GPU / driver on each computer:

## Results

| Test | Expected result | Actual evidence | Pass / fail / blocked |
|---|---|---|---|
| Wi-Fi discovery | Controller appears as an untrusted candidate | | |
| Ethernet discovery | Controller appears as an untrusted candidate | | |
| Join via local hostname | Invitation and TLS pin verify | | |
| Private-IP fallback | Private address and SAN verify | | |
| Owner approval/rejection | Only approved nodes receive certificates | | |
| Expired/replayed invitation | Enrollment rejected | | |
| Restart/reconnect | Identity and heartbeat recover | | |
| Close desktop window | Agent stays alive | | |
| Sign-in startup ON/OFF | Both settings work | | |
| DHCP address change | Member rediscovers controller | | |
| Firewall/client isolation | UI explains connection failure | | |
| Resource readings | CPU/RAM/disk match OS tools | |
| NVIDIA GPU telemetry (when supported) | VRAM used/total, utilization and temperature match nvidia-smi; unavailable values remain unavailable | |
| Unsupported GPU telemetry | No fabricated utilization, temperature or VRAM values are shown | | |
| Local GPU execution smoke test | Detected CUDA/ROCm/DirectML device completes fixed forward/backward operation; failed devices remain unverified | | |
| Local Transformer benchmark | Record backend, device, steps/s, tokens/s, final loss and elapsed time; GPU-only never silently falls back | | |
| Transformer benchmark resource bounds | Reject more than 20 steps; terminate at 45 seconds; no user data/file/script is read | | |
| Resource opt-in/out | No reports while disabled | | |
| Owner revokes member | Next operation rejects member; stale local state retires | | |
| Member voluntarily leaves | Controller revokes first, then local credentials are removed | | |
| Rejoin after revocation | Fresh invitation creates new membership | | |
| Windows ACL validation | End-user install accepts only approved principals | |
| Compute policy opt-in | Controller host and joined worker do not claim jobs until their respective explicit opt-in | |
| CPU worker setting | OS CPUQuota (Linux) / Job Object hard cap (Windows) matches the selected worker budget | |
| Worker isolation | Task process runs separately from the desktop/node-agent process | |
| OS limit failure | A task is not executed when the OS refuses CPU or memory enforcement | |
| Memory task admission | Jobs with estimated memory above policy are skipped/rejected | |
| Worker memory ceiling | Task process stays within the selected cgroup/Job Object memory limit or is terminated by the OS | |
| Workload mTLS claim | Only approved member certificate can claim a task; controller host claims only through its local agent authority | |
| Workload result verification | Controller recomputes deterministic matrix digest and rejects mismatches | |
| Lease recovery | Kill worker during a job; controller requeues after lease expiry | |
| Workload cancellation | Queued task cancels immediately; running task reaches cancelled state on completion | |
| Automatic training step target | Run commits exactly the configured number of global steps and does not queue another after completion | | |
| Automatic next-step scheduling | Next batch is queued only after every rank is verified and the previous model/checkpoint commit is durable | | |
| Pause during active global step | Current step finishes atomically, then status becomes paused and no further batch is queued | | |
| Resume paused automatic run | Scheduler continues from the last committed model and stops at the saved target | | |
| Restart during automatic run | Target, pause state, current batch and committed-step counter recover without duplicate optimizer updates | | |
| Failed automatic training rank | Current step fails without advancing the model and the scheduler does not queue another automatic step | | |
| Worker revocation | Assigned tasks are requeued or cancelled when member is revoked | | |
| Uninstall | User data is preserved | | |

## Evidence

Attach pairing screenshots, before/after member lists, redacted logs, OS resource-monitor comparisons, installer versions/hashes and exact failure steps. Never attach invitations, bearer tokens, private keys or file contents.

## Sign-off
- Tester:
- Required checks passed:
- Known limitations:
- Follow-up defects:
