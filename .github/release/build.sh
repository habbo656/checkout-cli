#!/usr/bin/env bash
# Builds the archives of a release into dist/: one per platform, with the command `checkout` and the licenses.
# Usage: build.sh <X.Y.Z>
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

version=${1:?usage: build.sh <X.Y.Z>}
number='(0|[1-9][0-9]*)'
[[ $version =~ ^$number\.$number\.$number$ ]] || { echo "::error::'$version' is not a version like 1.2.3"; exit 1; }

export CGO_ENABLED=0
pkg=./cmd/checkout
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
rm -rf dist
mkdir dist

# The licenses of everything that is compiled into the binary, which must be passed on with it.
third_party() { # third_party <goos> <goarch>
  local goroot modules path moduleversion dir file found
  printf 'checkout-cli contains the following third-party software.\n'
  printf '\n==== Go standard library ====\n\n'
  goroot=$(go env GOROOT)
  # Homebrew's Go keeps the file next to GOROOT.
  cat "$goroot/LICENSE" 2>/dev/null || cat "$goroot/../LICENSE"
  modules=$(GOOS=$1 GOARCH=$2 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' "$pkg" | sort -u)
  while read -r path moduleversion dir; do
    [ -n "$path" ] || continue
    printf '\n==== %s %s ====\n' "$path" "$moduleversion"
    found=
    for file in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE*; do
      [ -f "$file" ] || continue
      case $file in */NOTICE*) ;; *) found=yes ;; esac
      echo
      cat "$file"
    done
    [ -n "$found" ] || { echo "::error::$path has no license file" >&2; return 1; }
  done <<<"$modules"
}

for platform in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
  goos=${platform%_*} goarch=${platform#*_}
  out="$tmp/$platform"
  mkdir "$out"
  GOOS=$goos GOARCH=$goarch go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/checkout" "$pkg"
  third_party "$goos" "$goarch" >"$out/THIRD_PARTY_LICENSES.txt"
  cp LICENSE.md README.md "$out"
  tar -czf "dist/checkout-cli_${version}_$platform.tar.gz" -C "$out" checkout LICENSE.md README.md THIRD_PARTY_LICENSES.txt
  echo "Built dist/checkout-cli_${version}_$platform.tar.gz"
done
