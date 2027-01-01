#!/usr/bin/env bash
# Tests which version next-version.sh chooses and which label label-pr.sh gives a title.
# Uses throwaway repos and a stub for gh.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

failed=0
check() { # check <name> <want> <got>
  if [ "$2" = "$3" ]; then
    echo "ok    $1"
  else
    failed=1
    echo "FAIL  $1: want '$2', got '$3'"
  fi
}

bump() { # bump <last version> <want> <title...>
  local last=$1 want=$2
  shift 2
  check "after '$last': $*" "$want" "$(printf '%s\n' "$@" | "$here/next-version.sh" --bump "$last")"
}
bump "" 0.1.0 "fix: a"
bump "" "" "docs: a"
bump 1.2.3 2.0.0 "feat!: a"
bump 1.2.3 2.0.0 "chore(deps)!: a"
bump 1.2.3 1.3.0 "feat(tui): a"
bump 1.2.3 1.2.4 "fix: a"
bump 1.2.3 1.2.4 "perf: a"
bump 1.2.3 "" "ci: a" "build(deps): b" "refactor: c"
bump 1.2.3 1.3.0 "fix: a" "feat: b" "docs: c"
bump 0.2.3 0.3.0 "fix!: a"
bump 0.9.9 0.10.0 "feat: a"
bump 1.2.3 "" "feature: a" "feat:no space" "Feat: upper case" "Merge feat: a"

label() { check "label: $1" "$2" "$("$here/label-pr.sh" --print "$1")"; } # label <title> <want>
label "feat!: a" "notes: breaking"
label "fix(security)!: a" "notes: breaking"
label "fix(security): a" "notes: security"
label "feat(tui): a" "notes: features"
label "fix: a" "notes: fixes"
label "perf: a" "notes: performance"
label "docs: a" "notes: docs"
label "ci: a" ""
label "no type" ""

# The choice from tags and merged pull requests. The stub lists every commit that has a title in $TITLES.
export GIT_CONFIG_GLOBAL="$tmp/gitconfig" GIT_CONFIG_NOSYSTEM=1 TITLES="$tmp/titles"
git config --global user.name test
git config --global user.email test@example.com
mkdir "$tmp/bin" "$tmp/repo"
# shellcheck disable=SC2016 # for the stub to expand
printf '#!/usr/bin/env bash\ncat "$TITLES"\n' >"$tmp/bin/gh"
chmod +x "$tmp/bin/gh"
cd "$tmp/repo"
git init -q
: >"$TITLES"
merge() { # merge <title>: a commit with a merged pull request
  git commit -q --allow-empty -m x
  echo "$(git rev-parse HEAD) $1" >>"$TITLES"
}
next() { PATH="$tmp/bin:$PATH" GH_REPO=owner/repo "$here/next-version.sh" 2>/dev/null; }

merge "feat: first"
check "the first release" 0.1.0 "$(next)"
git tag v0.9.0
git tag v0.10.0
git tag v0.11.0-rc1
git tag v1
check "nothing merged since the last release" "" "$(next)"
merge "fix: second"
check "only what was merged since the highest version tag" 0.10.1 "$(next)"
git commit -q --allow-empty -m "feat: pushed without a pull request"
check "a commit without a pull request does not count" 0.10.1 "$(next)"
git tag v0.10.1
git checkout -q v0.10.0
check "an old run after a newer release" "" "$(next)"

exit "$failed"
