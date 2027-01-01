#!/usr/bin/env bash
# Writes what the agents may know about $ISSUE to a directory: fetch-issue.sh <dir> [--with-others]
#   issue.json   the issue, its comments and its parent
#   others.json  all other issues, for finding duplicates (only with --with-others)
# Text by people without write access is left out, because it could carry instructions for
# the agents. The one exception is the issue itself: the label approves it (see gate.sh).
set -euo pipefail
dir=$1
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$dir"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
api="repos/$GH_REPO/issues"

# trusted <file with a JSON array of issues or comments>: prints the trusted authors as a JSON array.
trusted() {
  jq -r '.[] | select(.user.type == "User") | .user.login' "$1" | sort -u | while read -r login; do
    if ACTOR=$login "$here/may-start.sh" >/dev/null 2>&1; then echo "$login"; fi
  done | jq -nR '[inputs, "github-actions[bot]"]'
}

pages() { gh api --paginate "$1" | jq -s 'add // []'; } # pages <path>

describe() { # describe <file with one issue>: adds the trusted comments
  local number
  number=$(jq .number "$1")
  pages "$api/$number/comments?per_page=100" >"$tmp/comments"
  trusted "$tmp/comments" >"$tmp/authors"
  jq --slurpfile comments "$tmp/comments" --slurpfile authors "$tmp/authors" '
    ($comments[0] | map(select(.user.login as $l | $authors[0] | index($l)))) as $kept |
    {number, title, body, state, author: .user.login, labels: [.labels[].name],
     comments: ($kept | map({author: .user.login, created_at, body})),
     omitted_comments: (($comments[0] | length) - ($kept | length))}' "$1"
}

gh api "$api/$ISSUE" >"$tmp/issue"
describe "$tmp/issue" >"$tmp/described"

echo null >"$tmp/parent"
if gh api "$api/$ISSUE/parent" >"$tmp/raw-parent" 2>"$tmp/error"; then
  jq -s . "$tmp/raw-parent" >"$tmp/parents"
  trusted "$tmp/parents" >"$tmp/authors"
  if jq -e --arg repo "/repos/$GH_REPO" --slurpfile authors "$tmp/authors" '
    (.repository_url | endswith($repo)) and (.user.login as $l | $authors[0] | index($l) != null)' \
    "$tmp/raw-parent" >/dev/null; then
    describe "$tmp/raw-parent" >"$tmp/parent"
  else
    echo "::warning::The parent issue was left out: wrong repo, or its author has no write access."
  fi
elif ! grep -q 'HTTP 404' "$tmp/error"; then
  cat "$tmp/error" >&2
  exit 1
fi
jq --slurpfile parent "$tmp/parent" '. + {parent: $parent[0]}' "$tmp/described" >"$dir/issue.json"
echo "Comments left out: $(jq '.omitted_comments + (.parent.omitted_comments // 0)' "$dir/issue.json")"

if [ "${2:-}" = --with-others ]; then
  pages "$api?state=all&per_page=100" >"$tmp/all"
  trusted "$tmp/all" >"$tmp/authors"
  jq --argjson self "$ISSUE" --slurpfile authors "$tmp/authors" '
    map(select(has("pull_request") | not) | select(.number != $self)
      | select(.user.login as $l | $authors[0] | index($l))
      | {number, title, body, state, labels: [.labels[].name]})' "$tmp/all" >"$dir/others.json"
fi
