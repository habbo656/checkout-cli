#!/usr/bin/env bash
# Writes the formula of a published release into the Homebrew tap: .github/release/checkout-cli.rb with the version and the
# checksums of the archives. Never replaces a newer version, e.g. when an old run is repeated.
# Usage: update-tap.sh <X.Y.Z>; update-tap.sh --print <X.Y.Z> only prints the formula.
# Env: GH_REPO, GH_TOKEN (reads the release), TAP_TOKEN (writes to the tap; not needed for --print)
set -euo pipefail
cd "$(dirname "$0")"

print=
if [ "${1:-}" = --print ]; then
  print=yes
  shift
fi
version=${1:?usage: update-tap.sh [--print] <X.Y.Z>}
tap=habbo656/homebrew-tap
file=Formula/checkout-cli.rb

formula=$(sed "s/@version@/$version/g" checkout-cli.rb)
assets=$(gh api "repos/${GH_REPO:?}/releases/tags/v$version" --jq '.assets[] | [.name, .digest] | @tsv')
for platform in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
  archive="checkout-cli_${version}_$platform.tar.gz"
  digest=$(awk -F '\t' -v name="$archive" '$1 == name { print $2 }' <<<"$assets")
  [[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "::error::The release v$version has no $archive with a checksum."; exit 1; }
  formula=${formula//@$platform@/${digest#sha256:}}
done
if [ -n "$print" ]; then
  echo "$formula"
  exit
fi

# Homebrew downloads without a token, so a formula for a private repo would only produce a 404.
if [ "$(gh api "repos/$GH_REPO" --jq .private)" != false ]; then
  echo "::warning::$GH_REPO is private, so the Homebrew tap was not updated. Make it public, then re-run this job."
  exit
fi

export GH_TOKEN=${TAP_TOKEN:?}
# Lists the files instead of asking for one, so that a missing file differs from a refused token.
if ! files=$(gh api "repos/$tap/git/trees/HEAD?recursive=1" --jq '.tree[] | [.path, .sha] | @tsv'); then
  echo "::error::Cannot read $tap. Is TAP_TOKEN valid? See docs/agents/release.md."
  exit 1
fi
sha=$(awk -F '\t' -v file="$file" '$1 == file { print $2 }' <<<"$files")
if [ -n "$sha" ]; then
  current=$(gh api "repos/$tap/git/blobs/$sha" --jq .content | base64 --decode)
  if [ "$current" = "$formula" ]; then
    echo "$tap already has this formula."
    exit
  fi
  present=$(sed -nE 's/^  version "(.*)"$/\1/p' <<<"$current")
  if [ "$present" != "$version" ] && [ "$(printf '%s\n' "$present" "$version" | sort -V | tail -1)" = "$present" ]; then
    echo "::warning::$tap has the newer version $present; left as it is."
    exit
  fi
fi
gh api -X PUT "repos/$tap/contents/$file" -f message="checkout-cli $version" \
  -f content="$(base64 <<<"$formula" | tr -d '\n')" ${sha:+-f sha="$sha"} --silent
echo "Updated $tap to checkout-cli $version."
