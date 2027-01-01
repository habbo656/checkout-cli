#!/usr/bin/env bash
# All automated checks. CI, the factory and its agents run this same script.
# The checks run at the same time; the output of each is printed when it ends.
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

pids=()
names=()
start() { # start <name> <command...>
  local name=$1 log="$tmp/${#pids[@]}.log"
  shift
  "$@" >"$log" 2>&1 &
  pids+=($!)
  names+=("$name")
}

formatted() {
  local files
  files=$(gofmt -l cmd internal) || return 1
  [ -z "$files" ] || { echo "Run gofmt -w on:"; echo "$files"; return 1; }
}

# The tui tests mostly wait, so splitting them over processes saves time.
tui_shards=4
tui_shard() { # tui_shard <index>
  local pattern
  pattern=$(awk -v n="$tui_shards" -v i="$1" 'NR % n == i' "$tmp/tui-tests" | paste -sd '|' -)
  [ -z "$pattern" ] || "$tmp/tui.test" -test.timeout 10m -test.run "^($pattern)\$"
}
tui_tests() {
  go test -race -c -o "$tmp/tui.test" ./internal/tui || return 1
  cd internal/tui || return 1
  "$tmp/tui.test" -test.list . >"$tmp/tui-tests" || return 1
  [ -s "$tmp/tui-tests" ] || { echo "No tui tests found"; return 1; }
  local i pid failed=0 shard_pids=()
  for ((i = 0; i < tui_shards; i++)); do
    tui_shard "$i" &
    shard_pids+=($!)
  done
  for pid in "${shard_pids[@]}"; do wait "$pid" || failed=1; done
  return "$failed"
}

other_tests() {
  local packages
  packages=$(go list ./... | grep -v '/internal/tui$') || return 1
  # shellcheck disable=SC2086 # one argument per package
  go test -race $packages
}

start "gofmt" formatted
start "go mod tidy" go mod tidy -diff
start "vet linux" env GOOS=linux go vet ./...
start "vet darwin" env GOOS=darwin go vet ./...
start "tests (tui)" tui_tests
start "tests (other packages)" other_tests
start "tests (factory: land)" .github/factory/land_test.sh
start "tests (release)" .github/release/release_test.sh
start "tests (factory: token proxy)" python3 -B .github/factory/token_proxy_test.py

failed=0
for i in "${!pids[@]}"; do
  if wait "${pids[$i]}"; then
    echo "ok    ${names[$i]}"
  else
    failed=1
    echo "FAIL  ${names[$i]}"
    cat "$tmp/$i.log"
  fi
done
exit "$failed"
