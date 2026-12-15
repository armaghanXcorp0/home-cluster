# HomeCluster Physical Acceptance Report

**Status:** Evidence has not yet been supplied for the target physical computers. CI results are not physical acceptance.

Complete this report on the actual Pop!_OS laptops and Windows computer. Use a separate row for each controller/worker OS combination. Replace "not run" with a dated result and attach redacted evidence. Do not put invitation payloads, bearer tokens, private keys, passwords or user data in the report.

## Test environment

- Date/time and timezone:
- Desktop version / commit:
- Agent version:
- Controller computer / OS build:
- Joining computer / OS build:
- Router / network:
- Wi-Fi or Ethernet / negotiated link speed:
- Firewall profile:
- CPU / RAM / GPU / driver / runtime on each computer:
- Available storage on each computer:

## Results

| Test | Expected result | Actual evidence | Pass / fail / blocked |
|---|---|---|---|
| Wi-Fi discovery | Controller appears as an untrusted candidate | | Not run |
| Ethernet discovery | Controller appears as an untrusted candidate | | Not run |
| Join via local hostname | Invitation and TLS pin verify | | Not run |
| Private-IP fallback | Private address and SAN verify | | Not run |
| Owner approval/rejection | Only approved nodes receive certificates | | Not run |
| Expired/replayed invitation | Enrollment rejected | | Not run |
| Restart/reconnect | Identity and heartbeat recover | | Not run |
| Close desktop window | Agent stays alive | | Not run |
| Sign-in startup ON/OFF | Both settings work | | Not run |
| DHCP address change | Member rediscovers controller | | Not run |
| Firewall/client isolation | UI explains connection failure | | Not run |
| Resource readings | CPU/RAM/disk match OS tools | | Not run |
| NVIDIA GPU telemetry (when supported) | VRAM use/total, utilization and temperature match `nvidia-smi`; unavailable values remain unavailable | | Not run |
| Unsupported GPU telemetry | No fabricated utilization, temperature or VRAM values are shown | | Not run |
| Local GPU execution smoke test | Each detected CUDA/ROCm/DirectML device completes the fixed forward/backward operation or remains unverified | | Not run |
| Local Transformer benchmark | Record backend, device, steps/sec, tokens/sec, final loss and elapsed time; GPU-only never silently falls back | | Not run |
| Transformer resource bounds | Reject more than 20 steps; terminate at 45 seconds; no user data/file/script is read | | Not run |
| Resource opt-in/out | No reports while disabled | | Not run |
| Owner revokes member | Next operation rejects member; stale local state retires | | Not run |
| Member voluntarily leaves | Controller revokes first, then local credentials are removed | | Not run |
| Rejoin after revocation | Fresh invitation creates new membership | | Not run |
| Windows ACL validation | End-user install accepts only approved principals | | Not run |
| Compute policy opt-in | Controller host and joined worker do not claim jobs until their own explicit opt-in | | Not run |
| CPU worker setting | Linux CPUQuota / Windows Job Object cap matches selected worker budget | | Not run |
| Worker isolation | Task runs separately from the desktop/node-agent process | | Not run |
| OS limit failure | Task does not execute if the OS refuses CPU or memory enforcement | | Not run |
| Memory task admission | Jobs above the declared memory estimate are rejected/skipped | | Not run |
| Worker memory ceiling | Worker stays within selected process-memory limit or is terminated by the OS | | Not run |
| Workload mTLS claim | Only an approved member certificate can claim a task | | Not run |
| Workload result verification | Controller recomputes the deterministic matrix digest and rejects mismatches | | Not run |
| Lease recovery | Kill a worker during a task; controller recovers it according to the retry policy | | Not run |
| Workload cancellation | Queued task cancels immediately; running task observes cancellation at its documented safe boundary | | Not run |
| Automatic training target | TinyByteLM run commits exactly the configured number of global steps | | Not run |
| Multi-rank automatic training | Every rank on separate computers is independently verified before one global update commits | | Not run |
| Automatic next-step scheduling | Next batch is queued only after the prior global step and checkpoint are durable | | Not run |
| Pause/resume | Pause takes effect at a committed-step boundary; resume continues from the last commit | | Not run |
| Controller/worker restart | Run state and leases recover without duplicate optimizer updates | | Not run |
| Failed training rank | An incomplete global step does not advance model state | | Not run |
| Controller backup/restore | Wrong password/tamper is rejected; restore succeeds on a clean install without overwriting existing identity | | Not run |
| Artifact transfer | Publish/sync a file larger than one chunk; all chunk hashes and full-file hash match | | Not run |
| Artifact interruption | Interrupt a transfer, retry identical chunks and verify final artifact digest | | Not run |
| Artifact recovery | Restore controller backup, re-sync artifact bytes from a member and verify every digest | | Not run |
| Network/performance baseline | Record single-node vs multi-node task time, traffic, CPU/RAM and link speed on Ethernet and Wi-Fi | | Not run |
| Uninstall | User data behavior matches the documented choice; no unapproved deletion | | Not run |

## Not yet testable as a shipped feature

The current product does not expose distributed PyTorch/Transformer training, distributed GPU workers or model/tensor parallelism. Do not mark these as passed. Their acceptance tests belong to the relevant future implementation milestone and must be added when that code exists.

## Evidence

Attach pairing screenshots, before/after member lists, redacted logs, OS resource-monitor comparisons, installer versions/hashes, benchmark JSON and exact failure steps. Never attach invitations, bearer tokens, private keys, backup passwords, datasets, model weights or checkpoint contents.

## Sign-off

- Tester:
- Required current-feature checks passed:
- Checks failed/blocked and reason:
- Known limitations:
- Follow-up defects:
