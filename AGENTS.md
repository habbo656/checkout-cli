# checkout-cli

## Working agreements

- Don't make assumptions. Ask the user when something is unclear.
- Write all documentation, code comments, test names and issues in English.
- All user-facing text in the TUI is English, no German.
- Run `scripts/check.sh` before you commit. CI and the factory run the same script.
- If you change shell scripts, workflows or dependencies, also run `scripts/lint.sh`. CI runs it too.

## Agent skills

### Issue tracker

Issues and specs are tracked in GitHub Issues (`habbo656/checkout-cli`). See `docs/agents/issue-tracker.md`. The baseline spec of what is already implemented is `docs/spec.md`.

### Triage labels

The five canonical triage roles, using their default names. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.

### Software factory

Labelling an issue `ready-for-agent` starts agents in GitHub Actions that implement, review and merge it without a human. See `docs/agents/factory.md`.

### Releases

Merging a `feat`, `fix`, `perf` or breaking (`!`) pull request publishes a release, builds the binaries and updates the Homebrew tap. The PR title decides the version, so it must follow Conventional Commits. See `docs/agents/release.md`.
