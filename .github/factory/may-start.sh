#!/usr/bin/env bash
# Succeeds only if $ACTOR can write to the repo. Every workflow that runs an agent asks this first.
# GitHub's author association "CONTRIBUTOR" is no substitute: it only means a commit was merged once.
set -euo pipefail
# The API reports the roles maintain as "write" and triage as "read". Any error counts as no.
permission=$(gh api "repos/$GH_REPO/collaborators/$ACTOR/permission" --jq .permission) || permission=unknown
case "$permission" in
  admin | write) echo "$ACTOR may start agents ($permission)." ;;
  *)
    echo "::warning::$ACTOR may not start agents: write access is required (has: $permission)."
    exit 1
    ;;
esac
