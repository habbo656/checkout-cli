#!/usr/bin/env bash
# Checks what check.sh does not: shell scripts, workflows, secrets in the git history and known
# vulnerabilities. CI runs it. It downloads the tools at the versions below and needs the internet.
# Dependabot does not know these versions; update them by hand.
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1

shellcheck_version=0.12.0
actionlint=github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
gitleaks=github.com/zricethezav/gitleaks/v8@v8.30.1
govulncheck=golang.org/x/vuln/cmd/govulncheck@v1.11.0

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

install_shellcheck() {
  local platform sum file="$tmp/shellcheck.tar.gz"
  case "$(uname -s) $(uname -m)" in
    "Linux x86_64") platform=linux.x86_64 sum=11b3672390576d2dc9d7172d52d51a90f917100b07e0f840a1a96bcc6bc9294e ;;
    "Darwin arm64") platform=darwin.aarch64 sum=c014f7e5f766d68c9ce6f2cd322f8c2b7e531dc7ad7f008b30ec76b6d606a307 ;;
    *) echo "No shellcheck checksum for this platform; add it to scripts/lint.sh."; return 1 ;;
  esac
  curl -fsSL --retry 3 -o "$file" \
    "https://github.com/koalaman/shellcheck/releases/download/v$shellcheck_version/shellcheck-v$shellcheck_version.$platform.tar.gz" &&
    echo "$sum  $file" | shasum -a 256 -c - >/dev/null &&
    tar -xzf "$file" -C "$tmp" --strip-components 1 "shellcheck-v$shellcheck_version/shellcheck"
}
install_shellcheck || exit 1

lint_scripts() { git ls-files -z --cached --others --exclude-standard '*.sh' | xargs -0 "$tmp/shellcheck"; }

failed=0
run() { # run <name> <command...>
  local name=$1
  shift
  if "$@" >"$tmp/log" 2>&1; then
    echo "ok    $name"
  else
    failed=1
    echo "FAIL  $name"
    cat "$tmp/log"
  fi
}
run "shellcheck" lint_scripts
run "actionlint" go run "$actionlint" -shellcheck "$tmp/shellcheck"
run "gitleaks" go run "$gitleaks" git --no-banner --redact .
run "govulncheck" go run "$govulncheck" ./...
exit "$failed"
