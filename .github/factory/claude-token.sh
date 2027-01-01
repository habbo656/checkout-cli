#!/usr/bin/env bash
# Gets a short-lived token of the Claude GitHub App, so that pull requests come from claude[bot].
# Writes token=... to $GITHUB_OUTPUT. Without a token, land.sh falls back to the workflow token.
# Same exchange as in anthropics/claude-code-action (src/github/token.ts). Needs id-token: write.
set -uo pipefail

give_up() {
  echo "::warning::No token of the Claude app: $1. The pull request will come from github-actions[bot]."
  exit 0
}

curl=(curl -sS --max-time 20 --retry 3)
oidc=$("${curl[@]}" -H "Authorization: Bearer ${ACTIONS_ID_TOKEN_REQUEST_TOKEN:-}" \
  "${ACTIONS_ID_TOKEN_REQUEST_URL:-}&audience=claude-code-github-action" | jq -r '.value // empty') ||
  give_up "GitHub did not issue an OIDC token"
[ -n "$oidc" ] || give_up "GitHub did not issue an OIDC token"
echo "::add-mask::$oidc"

response=$("${curl[@]}" -X POST -H "Authorization: Bearer $oidc" \
  https://api.anthropic.com/api/github/github-app-token-exchange) || give_up "the exchange is not reachable"
token=$(jq -r '.token // .app_token // empty' <<<"$response" 2>/dev/null)
[ -n "$token" ] || give_up "$(jq -r '.error.message // .message // "unknown error"' <<<"$response" 2>/dev/null | head -n 1)"
echo "::add-mask::$token"
echo "token=$token" >>"$GITHUB_OUTPUT"
