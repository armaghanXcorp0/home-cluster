# HomeCluster Node Agent

This module is the starting point for the per-computer Go agent.

## Current functionality

The initial CLI reports a small set of real host facts:

- Hostname from the operating system.
- Operating system and architecture from the Go runtime.
- Logical processor count from the Go runtime.
- UTC time when the inventory was collected.

Run it from this directory:

    go test ./...
    go run ./cmd/homecluster-agent inventory
    go run ./cmd/homecluster-agent version

## Not implemented yet

This is not a background service or a cluster daemon yet. It does not:

- Install or register a systemd/Windows service.
- Listen on a network port.
- Discover other computers.
- Pair devices or issue certificates.
- Communicate with the desktop app.
- Read RAM, GPU, disk, NIC, temperature, or battery metrics.
- Enforce CPU/RAM limits or execute workloads.

Those features must be added behind explicit platform and security boundaries. Do not expose an unrestricted remote command handler.
