# Releases

Merging a pull request into `main` publishes a release if its title calls for one. `.github/workflows/auto-release.yml` chooses the version, runs `scripts/check.sh` on Linux and macOS and publishes the GitHub release. It then calls `release.yml`, which builds the binaries for macOS and Linux (arm64 and amd64), attaches them and updates the Homebrew tap.

**This includes merges by the factory**: such a change reaches Homebrew users without a human looking at it. To pause this, run `gh workflow disable auto-release.yml`.

## Version

The [semantic version](https://semver.org) follows from the titles of all pull requests merged since the last release; the highest one counts:

| Title | From 1.0.0 | Before 1.0.0 |
|---|---|---|
| `type!: …`, `type(scope)!: …` | major | minor |
| `feat` | minor | minor |
| `fix`, `perf` | patch | patch |
| anything else | no release | no release |

- The first release is `v0.1.0`.
- Changes without a release of their own appear in the notes of the next one.
- Only the `!` marks a breaking change; a `BREAKING CHANGE:` footer is ignored. Commits pushed without a pull request do not count.
- The title is read when the workflow runs. If it was wrong, correct it and run `gh workflow run auto-release.yml`.
- Merges made with the workflow token (the factory's fallback without the Claude app) start no workflow. The next merge includes them, or start it by hand as above.

The logic is in `.github/release/next-version.sh`. Try it with `printf 'feat: x\n' | .github/release/next-version.sh --bump 1.2.3`.

The version is stored only in the tag. `checkout --version` prints it; local builds print `dev`.

## Release by hand

For `v1.0.0`, or any other version the rules do not give: `gh release create vX.Y.Z --target main --generate-notes`, or *Releases > Draft a new release* on GitHub. The tag must be exactly `vX.Y.Z`; anything else fails the run. A ruleset keeps tags that start with `v` from being moved or deleted. To delete a wrong one, set the ruleset `version tags` to *Disabled* (Settings > Rules > Rulesets), and to *Active* again afterwards. A draft starts nothing until it is published. Automatic releases continue from the highest version.

## After a failure

Re-run the failed jobs. If the checks failed, no release exists yet, and the next merge tries again. If the build failed, the release exists without binaries until the re-run; existing archives are replaced.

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
- **This repo must stay public**, because Homebrew downloads the archives without a token. If it were private, the job *Update Homebrew tap* would only warn, and existing formulas would stop working.
- **By hand**: `GH_REPO=habbo656/checkout-cli TAP_TOKEN=$(gh auth token) .github/release/update-tap.sh X.Y.Z`. With `--print X.Y.Z` it only shows the formula.

Set up once: create a [fine-grained token](https://github.com/settings/personal-access-tokens/new) for `habbo656/homebrew-tap` only, with *Contents: Read and write*, and store it with `gh secret set TAP_TOKEN --env release`. The environment `release` must allow only the branch `main` and the tags `v*` (Settings > Environments), so that no workflow on another branch can read the token. When it has expired, the tap job fails; the binaries are attached all the same.

## Third-party licenses

`build.sh` collects the licenses of all Go modules in the binary into `THIRD_PARTY_LICENSES.txt` and fails if a module has none.

## Try it without a release

`.github/release/build.sh 0.0.1` writes the archives to `dist/`.
