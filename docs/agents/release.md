# Releases

The maintainer publishes a GitHub release. `.github/workflows/release.yml` then runs `scripts/check.sh`, builds the binaries for macOS and Linux (arm64 and amd64), attaches them to the release and updates the Homebrew tap.

## Publish

1. Choose the next [semantic version](https://semver.org).
2. `gh release create vX.Y.Z --target main --generate-notes`, or *Releases > Draft a new release* on GitHub. The tag must be exactly `vX.Y.Z`; anything else fails the run. A draft starts nothing until it is published.
3. After a failure, re-run the failed jobs. Existing archives are replaced.

The version comes from the tag and is stored nowhere in the repo. `checkout --version` prints it; local builds print `dev`.

## Release notes

GitHub generates them from the pull requests merged since the last release and groups them by label (`.github/release.yml`). The workflow `release-label.yml` sets the label from the PR title, again whenever the title changes:

| Title | Group |
|---|---|
| `type!: …`, `type(scope)!: …` | Breaking Changes |
| `type(security): …`, e.g. `fix(security): …` | Security |
| `feat` | Features |
| `fix` | Bug Fixes |
| `perf` | Performance |
| `docs` | Documentation |
| anything else (`ci`, `chore`, `build`, `refactor`, `test`) | Other Changes |

The first matching row wins. To move a pull request to another group before a release, change its title, even after the merge.

Pull requests from forks, and those the factory opens without the Claude app, are not labelled automatically. Label them by hand: `GH_REPO=habbo656/checkout-cli .github/release/label-pr.sh <number> "<title>"`.

## Homebrew tap

`brew install habbo656/tap/checkout-cli` installs the command `checkout` from the public repo `habbo656/homebrew-tap`.

- **The formula** is `.github/release/checkout-cli.rb`. Change it here, never in the tap: each release overwrites `Formula/checkout-cli.rb` there.
- **This repo must be public**, because Homebrew downloads the archives without a token. While it is private, the job *Update Homebrew tap* only warns. Finish #9 before making it public, then re-run that job for the latest release.
- **By hand**: `GH_REPO=habbo656/checkout-cli TAP_TOKEN=$(gh auth token) .github/release/update-tap.sh X.Y.Z`. With `--print X.Y.Z` it only shows the formula.

Set up once: create a [fine-grained token](https://github.com/settings/personal-access-tokens/new) for `habbo656/homebrew-tap` only, with *Contents: Read and write*, and store it with `gh secret set TAP_TOKEN`. When it has expired, the tap job fails; the binaries are attached all the same.

## Third-party licenses

`build.sh` collects the licenses of all Go modules in the binary into `THIRD_PARTY_LICENSES.txt` and fails if a module has none.

## Try it without a release

`.github/release/build.sh 0.0.1` writes the archives to `dist/`.
