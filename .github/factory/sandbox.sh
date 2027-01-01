#!/usr/bin/env bash
# Runs a command as the user "agent", walled off from the runner: sandbox.sh <command...>
# The command can use the internet, but it can write only to /home/agent and a /tmp of its own. It
# cannot see /home/runner, become root, or read the memory and environment of the runner's processes,
# which hold the secrets. When it ends, everything it started is killed.
# setup-agent creates the user. SANDBOX_ENV may hold more variables, one NAME=value per line.
set -euo pipefail
properties=(
  NoNewPrivileges=yes
  CapabilityBoundingSet=
  ProtectSystem=strict
  ProtectHome=tmpfs
  BindPaths=/home/agent
  ReadWritePaths=/home/agent
  PrivateTmp=yes
  ProtectProc=invisible
  ProtectKernelTunables=yes
  ProtectControlGroups=yes
  "InaccessiblePaths=-/run/docker.sock -/run/containerd"
  WorkingDirectory=/home/agent/repo
)
args=()
for property in "${properties[@]}"; do args+=(-p "$property"); done
while IFS= read -r variable; do
  [ -z "$variable" ] || args+=(--setenv="$variable")
done <<<"${SANDBOX_ENV:-}"

exec sudo systemd-run --quiet --pipe --wait --collect --uid=agent --gid=agent "${args[@]}" \
  --setenv=CI=true --setenv=LANG=C.UTF-8 --setenv=HOME=/home/agent \
  --setenv=PATH="$(dirname "$(command -v go)"):/home/agent/go/bin:/usr/local/bin:/usr/bin:/bin" \
  -- "$@"
