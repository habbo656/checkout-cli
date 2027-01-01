#!/usr/bin/env bash
# Tests which changes land.sh merges and which it leaves to a human.
# Runs land.sh in throwaway repos, with a stub for gh and a local directory instead of GitHub.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

export GIT_CONFIG_GLOBAL="$tmp/gitconfig" GIT_CONFIG_NOSYSTEM=1
git config --global user.name test
git config --global user.email test@example.com
git config --global init.defaultBranch main
git config --global url."$tmp/remote.git".insteadOf "https://x-access-token:stub@github.com/owner/repo.git"

mkdir "$tmp/bin"
cat >"$tmp/bin/gh" <<'STUB'
#!/usr/bin/env bash
echo "$*" >>"$GH_LOG"
case "$1 $2" in
  "pr create") echo "https://github.com/owner/repo/pull/1" ;;
  "issue comment") cat >>"$GH_LOG" ;;
esac
STUB
chmod +x "$tmp/bin/gh"

mkdir "$tmp/in"
echo '{"approved": true, "summary": "ok"}' >"$tmp/in/verdict.json"
echo "fix: something" >"$tmp/in/pr-title.txt"

failed=0
expect() { # expect <merged|human> <name> <command that changes the repo...>
  local want=$1 name=$2 got
  shift 2
  rm -rf "$tmp/repo" "$tmp/remote.git" "$tmp/gh.log"
  git init -q --bare "$tmp/remote.git"
  git init -q "$tmp/repo"
  cd "$tmp/repo"
  mkdir -p scripts docs/agents .github/workflows internal
  seq 1 50 >scripts/check.sh
  seq 51 100 >.github/workflows/ci.yml
  seq 101 150 >docs/agents/factory.md
  seq 151 200 >AGENTS.md
  seq 201 250 >internal/code.go
  git add -A
  git commit -qm base
  git switch -qc factory/issue-1
  "$@"
  git add -A
  git commit -qm change

  if ! env PATH="$tmp/bin:$PATH" GH_LOG="$tmp/gh.log" GH_TOKEN=stub PR_TOKEN='' GH_REPO=owner/repo \
    ISSUE=1 BRANCH=factory/issue-1 CHECKS=success VERIFIED_MAIN="$(git rev-parse main)" \
    IN="$tmp/in" RUN_URL=https://example.com "$here/land.sh" >"$tmp/land.log" 2>&1; then
    got="an error"
  elif grep -q '^pr merge ' "$tmp/gh.log"; then
    got=merged
  elif grep -q -- '--add-label ready-for-human' "$tmp/gh.log" &&
    grep -q 'files that control the factory' "$tmp/gh.log"; then
    got=human
  else
    got="neither"
  fi
  if [ "$got" = "$want" ]; then
    echo "ok    $name"
  else
    failed=1
    echo "FAIL  $name: want $want, got $got"
    cat "$tmp/land.log"
  fi
}

add() { # add <path>
  case "$1" in */*) mkdir -p "${1%/*}" ;; esac
  echo new >"$1"
}
append() { echo more >>"$1"; }
move() { # move <from> <to>
  mkdir -p "$(dirname "$2")"
  git mv "$1" "$2"
}

expect merged "change an ordinary file" append internal/code.go
expect merged "move an ordinary file" move internal/code.go internal/other.go
expect merged "add an ordinary file with a non-ASCII name" add $'internal/\303\251.go'
expect merged "add a file whose name only resembles a protected one" add internal/scripts/NOT-AGENTS.md

expect human "add a protected file" add .github/workflows/new.yml
expect human "change a protected file" append scripts/check.sh
expect human "delete a protected file" git rm -q docs/agents/factory.md
expect human "move a protected file away" move scripts/check.sh tools/check.sh
expect human "move a file to a protected path" move internal/code.go scripts/code.go
expect human "move AGENTS.md" move AGENTS.md docs/notes.md
expect human "add a nested AGENTS.md" add internal/AGENTS.md
expect human "add a nested CLAUDE.md" add internal/CLAUDE.md
expect human "add .claude as a symlink" ln -s internal .claude

expect human "add a protected path with a non-ASCII name" add $'.github/workflows/\303\251.yml'
expect human "add a protected path with quotes" add '.github/workflows/a"b.yml'
expect human "add a protected path with a line break" add $'.github/workflows/a\nb.yml'
expect human "add AGENTS.md below a non-ASCII directory" add $'\303\251/AGENTS.md'
expect human "add AGENTS.md below a directory with a line break" add $'a\nb/AGENTS.md'

exit "$failed"
