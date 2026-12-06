# Phase 1 Implementation Status

**Working branch:** feat/phase-1-desktop-foundation  
**Milestone:** Desktop and node-agent foundation  
**Status:** Source scaffold added; local OS builds and physical-device tests are still required.

## Scope of this milestone

- Tauri 2 desktop application structure.
- React + TypeScript UI shell.
- First-run create/join entry screens.
- Honest not-connected states; no simulated device metrics.
- Go node-agent module with a minimal host inventory CLI.
- Unit test for the Go inventory collector.
- Development and build instructions.

## Source added

- [x] Root workspace and development scripts.
- [x] Tauri configuration, Rust entrypoint, and minimal main-window capability.
- [x] React overview and create/join setup-flow screens.
- [x] Go inventory CLI for hostname, OS, architecture, logical CPU count, and collection time.
- [x] Go inventory unit-test source.
- [x] Development setup notes.
- [x] Phase 0 architecture markdown formatting cleanup.

## Verification still required

The GitHub integration can write and read repository files, but it cannot run commands on the developer's Pop!_OS or Windows machines. Therefore these results are **not yet verified**:

- [ ] npm install resolves and installs the workspace packages.
- [ ] npm run web:build passes TypeScript and Vite production build.
- [ ] npm run dev:desktop opens the Tauri app on Pop!_OS.
- [ ] Native Linux package is created on the target Pop!_OS release.
- [ ] Windows Tauri build and installer are verified on a Windows machine.
- [ ] go test ./... passes with Go 1.27.4.
- [ ] go run ./cmd/homecluster-agent inventory reports the real host facts shown in the README.

## Not implemented in this milestone

- [ ] Agent background mode and OS service installers.
- [ ] Desktop-to-agent authenticated local IPC.
- [ ] LAN discovery.
- [ ] Device identity, pairing, mutual TLS, approval, and revocation.
- [ ] Real RAM/GPU/disk/network/temperature inventory.
- [ ] CPU/RAM enforcement.
- [ ] Storage sharing and transfer.
- [ ] Workload scheduling or execution.
- [ ] Storage replication or controller failover.

## Next implementation milestones

1. Run desktop and Go build/test commands on the owner's Pop!_OS machine.
2. Fix all actual compile/runtime failures before adding networking.
3. Add local agent process lifecycle with a narrow, authenticated IPC contract.
4. Add OS-specific service installers and lifecycle handling.
5. Add LAN discovery as candidate-only discovery.
6. Implement secure pairing and mutual authentication before enabling any cluster operation.

A source scaffold is not a working cluster. Mark each feature complete only after build, integration, and relevant physical-machine acceptance checks pass.
