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
| Resource readings | CPU/RAM/disk match OS tools | | |
| Resource opt-in/out | No reports while disabled | | |
| Owner revokes member | Next operation rejects member; stale local state retires | | |
| Member voluntarily leaves | Controller revokes first, then local credentials are removed | | |
| Rejoin after revocation | Fresh invitation creates new membership | | |
| Windows ACL validation | End-user install accepts only approved principals | | |
| Uninstall | User data is preserved | | |

## Evidence

Attach pairing screenshots, before/after member lists, redacted logs, OS resource-monitor comparisons, installer versions/hashes and exact failure steps. Never attach invitations, bearer tokens, private keys or file contents.

## Sign-off
- Tester:
- Required checks passed:
- Known limitations:
- Follow-up defects:
