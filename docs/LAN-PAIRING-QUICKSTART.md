# Connect multiple computers on one LAN

This guide covers the first secure membership flow for HomeCluster. All computers must be on a trusted private LAN (same Wi-Fi/Ethernet network, or routable private subnets).

## 1. Prepare each computer

Install the supported Go toolchain (Go 1.27.4) and build the node agent from the repository:

    cd services/node-agent
    go mod tidy
    go build -trimpath -o homecluster-agent ./cmd/homecluster-agent

Install or copy the agent binary to each computer. The user service installers currently build it locally from the repository source tree.

### Linux / Pop!_OS

From the repository root:

    chmod +x scripts/install-agent-linux.sh scripts/uninstall-agent-linux.sh
    ./scripts/install-agent-linux.sh

The agent runs as the current desktop user using a systemd user service. It does not require root access to run.

### Windows

Open PowerShell in the repository root:

    Set-ExecutionPolicy -Scope Process Bypass
    .\scripts\install-agent-windows.ps1

This registers a per-user Task Scheduler logon task at a limited run level. It is not a machine-wide Windows Service.

## 2. Create the cluster on the first computer

1. Open HomeCluster.
2. Select **Check agent connection** on the overview screen.
3. Select **Create a cluster**, enter a name and confirm.
4. Open **My computers**.
5. Select **Create invitation** and copy the complete invitation JSON.

The invitation lasts five minutes, is single-use and is signed by the cluster authority key. It includes the controller's .local hostname plus detected private interface IP addresses as fallbacks if local hostname resolution is unavailable.

## 3. Join another computer

1. Ensure the node agent is running on the joining computer.
2. Open HomeCluster and select **Join an existing cluster**.
3. Check **Nearby HomeCluster computers**. This is discovery only; it does not trust or connect a device by itself.
4. Paste the complete invitation JSON from the controller owner.
5. Enter a device name and confirm that you trust the invitation source.
6. Select **Request to join**.

The joining device verifies the invitation signature, pins TLS to the invitation authority key, proves possession of a newly generated device key, and submits a pending request. The private device key never leaves the joining computer.

## 4. Approve the joining computer

On the controller computer:

1. Open **My computers**.
2. Refresh **Requests waiting for you**.
3. Confirm the computer name and select **Approve** (or **Reject** if it is not expected).

Only after approval does the controller issue a cluster-signed membership certificate. The joining computer stores the certificate and private device key in its per-user HomeCluster configuration.

## 5. Check connection and revoke access

The joining agent sends an authenticated TLS client-certificate heartbeat to the controller every 30 seconds. It tries the saved private addresses first; if they stop working after a DHCP/interface change, it rediscovers mDNS controllers advertising the same cluster ID and verifies the replacement endpoint against the saved cluster authority before updating the stored address. On the controller, refresh the member list to see **ONLINE** or **OFFLINE** and the last-seen time.

Selecting **Revoke access** invalidates the member in the controller's persistent membership state. Subsequent controller health/peer checks reject that certificate. A revoked device must be paired again with a new device identity and a new invitation.

## Network and firewall

- TCP 38291 is loopback-only and is used by the local desktop to communicate with its local agent.
- TCP 38292 is the TLS enrollment and approved peer-health listener, bound only to private LAN interface addresses.
- UDP 5353 multicast is used by mDNS/DNS-SD discovery.
- Allow inbound TCP 38292 and UDP 5353 only on the trusted private network profile/subnet as needed.
- Do not configure router port forwarding or expose these ports to the public internet.
- Client isolation on Wi-Fi, VLAN separation, multicast suppression, VPN routing and host firewalls can prevent discovery or direct LAN pairing.

## Current scope

This milestone establishes discovery, invitation, secure membership, owner approval, heartbeat/last-seen and revocation. It does not yet provide distributed CPU/GPU pooling, remote shell, general peer-to-peer RPC, shared storage, workload execution, or scheduling.