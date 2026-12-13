#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
AGENT_DIR="$ROOT_DIR/services/node-agent"
BIN_DIR="${HOME}/.local/bin"
UNIT_DIR="${HOME}/.config/systemd/user"
BINARY="$BIN_DIR/homecluster-agent"
UNIT="$UNIT_DIR/homecluster-agent.service"

command -v go >/dev/null 2>&1 || { echo "Go is required. Install the supported Go toolchain first." >&2; exit 1; }
mkdir -p "$BIN_DIR" "$UNIT_DIR"
(
  cd "$AGENT_DIR"
  go mod tidy
  go build -trimpath -o "$BINARY" ./cmd/homecluster-agent
)
chmod 0755 "$BINARY"
install -m 0644 "$ROOT_DIR/services/node-agent/systemd/homecluster-agent.service" "$UNIT"
systemctl --user daemon-reload
systemctl --user enable --now homecluster-agent.service
printf '\nHomeCluster agent installed and started for this Linux user.\n'
printf 'Status: systemctl --user status homecluster-agent.service\n'
printf 'Logs:   journalctl --user -u homecluster-agent.service -f\n'
printf 'Stop:   systemctl --user disable --now homecluster-agent.service\n'
