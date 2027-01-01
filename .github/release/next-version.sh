#!/usr/bin/env bash
# Prints the version (X.Y.Z) the checked-out commit should be released as, or nothing if no release is due.
# It follows from the titles of the pull requests merged since the last release. See docs/agents/release.md.
# Usage: next-version.sh; needs the full history and all tags.
# next-version.sh --bump <last X.Y.Z or ""> reads the titles from stdin instead, one per line.
# Env: GH_REPO, GH_TOKEN (not needed for --bump)
set -euo pipefail

bump() { # bump <last version or "">, titles on stdin
  local pattern='^([a-z]+)(\([^)]*\))?(!)?: ' title level=0 this major minor patch
  while IFS= read -r title; do
    [[ $title =~ $pattern ]] || continue
    this=0
    case ${BASH_REMATCH[1]} in
      feat) this=2 ;;
      fix | perf) this=1 ;;
    esac
    if [ -n "${BASH_REMATCH[3]}" ]; then this=3; fi
    if [ "$this" -gt "$level" ]; then level=$this; fi
  done
  [ "$level" -gt 0 ] || return 0
  if [ -z "$1" ]; then echo 0.1.0; return; fi
  IFS=. read -r major minor patch <<<"$1"
  # Before 1.0.0, a breaking change raises the minor version. 1.0.0 itself is released by hand.
  if [ "$level" = 3 ] && [ "$major" = 0 ]; then level=2; fi
  case $level in
    3) echo "$((major + 1)).0.0" ;;
    2) echo "$major.$((minor + 1)).0" ;;
    1) echo "$major.$minor.$((patch + 1))" ;;
  esac
}

if [ "${1:-}" = --bump ]; then
  bump "${2-}"
  exit
fi

number='(0|[1-9][0-9]*)'
last=$(git tag --list | { grep -E "^v$number\.$number\.$number\$" || true; } | sort -V | tail -n 1)
# An old run that is repeated after a newer release has nothing to do.
if [ -n "$last" ] && ! git merge-base --is-ancestor "$last" HEAD; then
  echo "$last is not part of this commit's history; no release." >&2
  exit
fi

# The titles as they are now, not the commit messages: GitHub may take those from the only commit of a pull request,
# and a title can be corrected after the merge. Commits without a pull request do not count.
merged=$(gh pr list --repo "${GH_REPO:?}" --base main --state merged --limit 1000 \
  --json mergeCommit,title --jq '.[] | select(.mergeCommit) | .mergeCommit.oid + " " + .title')
commits=$(git rev-list "${last:+$last..}HEAD")
titles=$(awk 'NR == FNR { new[$1]; next } $1 in new { sub(/^[^ ]+ /, ""); print }' <(echo "$commits") <(echo "$merged"))
echo "Merged since ${last:-the beginning}:" >&2
echo "${titles:-nothing}" >&2
bump "${last#v}" <<<"$titles"
