# Connect multiple computers on one LAN

This guide covers the first secure membership flow for HomeCluster. All computers must be on a trusted private LAN (the same Wi-Fi/Ethernet network, or routable private subnets).

## 1. Install HomeCluster on each computer

1. Download the installer that matches the computer: Linux `.deb` for supported Debian/Ubuntu-based systems such as Pop!_OS, or Windows `.msi`.
2. Install HomeCluster and open it from the applications menu or Start menu.
3. The installer already includes the matching background agent. Go, source code, terminal commands and a separate agent installer are not required for normal use.
4. Keep HomeCluster open while pairing the computers. The agent continues running if you close the desktop window.

The optional **Start HomeCluster when I sign in** setting on the overview screen can start the app automatically when the current user signs in. It is off by default.

### Developer-only source build

The following steps are for developers building the agent from source, not for end users:

    cd services/node-agent
    go mod tidy
    go build -trimpath -o homecluster-agent ./cmd/homecluster-agent

Optional source-based service scripts are documented in [AGENT-SERVICE.md](AGENT-SERVICE.md).

## 2. Create the cluster on the first computer

1. Open HomeCluster.
2. On the overview screen, wait for **Computer status** to show **Connected**. Use **Start / retry service** if the local agent is still starting.
3. Select **Create a cluster**, enter a name and confirm.
4. Open **My computers**.
5. Select **Create invitation** and copy the complete invitation JSON.

The invitation lasts five minutes, is single-use and is signed by the cluster authority key. It includes the controller's `.local` hostname plus detected private interface IP addresses as fallbacks if local hostname resolution is unavailable.

## 3. Join another computer

1. Open HomeCluster on the joining computer.
2. Select **Join an existing cluster**.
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

This guide covers only discovery, invitation, secure membership, owner approval, heartbeat/last-seen and revocation. Later milestones add bounded authenticated CPU workloads and content-addressed artifact transfer; they do not create pooled physical CPU/RAM, a remote shell or a shared filesystem. GPU/Transformer execution remains a local diagnostic until a separate distributed runner and scheduler are implemented.

Physical two-computer acceptance tests are still required before the LAN pairing flow can be described as production-ready.
