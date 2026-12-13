#!/usr/bin/env bash
set -euo pipefail

UNIT_DIR="${HOME}/.config/systemd/user"
BIN_DIR="${HOME}/.local/bin"
systemctl --user disable --now homecluster-agent.service 2>/dev/null || true
rm -f "$UNIT_DIR/homecluster-agent.service"
rm -f "$BIN_DIR/homecluster-agent"
systemctl --user daemon-reload
printf 'HomeCluster agent service and binary removed.\n'
printf 'The local agent token/configuration was intentionally preserved at %s/.config/com.homecluster.desktop\n' "$HOME"
