#!/usr/bin/env bash
# Runs one agent without supervision: run-agent.sh <role> <issue>
# The role is the name of a file in prompts/. The agent leaves its results in $FACTORY_OUT.
set -euo pipefail
role=$1
issue=$2
here=$(cd "$(dirname "$0")" && pwd)
model=claude-opus-5-6

[ -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ] || {
  echo "::error::The secret CLAUDE_CODE_OAUTH_TOKEN is missing. See docs/agents/factory.md."
  exit 1
}

stream="$(mktemp)"
sed -e "s|{{ISSUE}}|$issue|g" -e "s|{{OUT}}|$FACTORY_OUT|g" -e "s|{{ISSUE_DIR}}|$RUNNER_TEMP/issue|g" "$here/prompts/$role.md" |
  claude -p \
    --model "$model" \
    --plugin-dir "$SKILLS_DIR" \
    --setting-sources project \
    --dangerously-skip-permissions \
    --output-format stream-json --verbose |
  tee "$stream" |
  jq -rR --unbuffered '
    fromjson? | select(.type == "assistant") | .message.content[]? |
    if .type == "text" then .text
    elif .type == "tool_use" then "→ \(.name) \(.input.description // .input.file_path // .input.skill // "")"
    else empty end' || true # the result record below decides

jq -nRe '[inputs | fromjson? | select(.type == "result")] | last | .is_error == false' "$stream" >/dev/null || {
  echo "::error::The $role agent did not finish successfully."
  jq -rR 'fromjson? | select(.type == "result") | .result // .subtype' "$stream"
  exit 1
}
