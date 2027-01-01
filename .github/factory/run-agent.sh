#!/usr/bin/env bash
# Runs one agent without supervision: run-agent.sh <role> <issue> [branch]
# The role is the name of a file in prompts/. The agent works in a copy of this repo with the branch
# checked out (default: main), as a user of its own without the Claude token (see sandbox.sh).
# Its results end up in $FACTORY_OUT, its commits also in the branch of this repo.
#
# Never run git or anything else in the agent's copy outside the sandbox: its git config and hooks
# are the agent's, and would run with the rights of the runner. For the same reason, call this from
# a checkout of main, not of the agent's branch.
set -euo pipefail
role=$1
issue=$2
branch=${3:-main}
here=$(cd "$(dirname "$0")" && pwd)
home=/home/agent
# Triage only recommends. The others decide what reaches main, and with it the users.
case "$role" in
  triage) model=claude-sonnet-5-6 ;;
  *) model=claude-opus-5-6 ;;
esac

[ -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ] || {
  echo "::error::The secret CLAUDE_CODE_OAUTH_TOKEN is missing. See docs/agents/factory.md."
  exit 1
}

# What the agent gets
git clone -q --no-hardlinks --branch "$branch" . "$RUNNER_TEMP/agent-repo"
git -C "$RUNNER_TEMP/agent-repo" remote set-url origin "https://github.com/$GH_REPO"
sudo mv "$RUNNER_TEMP/agent-repo" "$home/repo"
sudo cp -r "$RUNNER_TEMP/issue" "$home/issue"
sudo cp -r "$SKILLS_DIR" "$home/skills"
rm -f "$FACTORY_OUT/branch.bundle"
sudo cp -r "$FACTORY_OUT" "$home/out"
sudo chown -R agent:agent "$home"

port_file="$RUNNER_TEMP/token-proxy.port"
rm -f "$port_file"
python3 "$here/token_proxy.py" "$port_file" &
proxy=$!
trap 'kill "$proxy" 2>/dev/null || true' EXIT
unset CLAUDE_CODE_OAUTH_TOKEN
for _ in $(seq 50); do
  if [ -s "$port_file" ]; then break; fi
  sleep 0.1
done

stream="$(mktemp)"
sed -e "s|{{ISSUE}}|$issue|g" -e "s|{{OUT}}|$home/out|g" -e "s|{{ISSUE_DIR}}|$home/issue|g" "$here/prompts/$role.md" |
  SANDBOX_ENV="ANTHROPIC_BASE_URL=http://127.0.0.1:$(cat "$port_file")
CLAUDE_CODE_OAUTH_TOKEN=placeholder
SKILLS_DIR=$home/skills" "$here/sandbox.sh" claude -p \
    --model "$model" \
    --plugin-dir "$home/skills" \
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

# What the agent leaves. Read inside the sandbox, so that a symlink leads nowhere.
"$here/sandbox.sh" git status --short
for file in blocked.md comment.md pr-title.txt pr.md verdict.json; do
  rm -f "$FACTORY_OUT/$file"
  if "$here/sandbox.sh" test -f "$home/out/$file"; then
    "$here/sandbox.sh" head -c 500000 "$home/out/$file" >"$FACTORY_OUT/$file"
  fi
done
[ "$branch" != main ] || exit 0
# git refuses to bundle nothing; then the branch stays as it was.
if "$here/sandbox.sh" git bundle create - "origin/main..$branch" >"$RUNNER_TEMP/agent.bundle"; then
  git fetch -q --no-tags "$RUNNER_TEMP/agent.bundle" "+refs/heads/$branch:refs/heads/$branch"
fi
if [ "$(git rev-list --count "main..$branch")" -gt 0 ]; then
  git bundle create -q "$FACTORY_OUT/branch.bundle" "main..$branch"
fi
