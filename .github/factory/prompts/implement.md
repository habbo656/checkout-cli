Implement GitHub issue #{{ISSUE}} of this repository. You run unattended in CI: nobody can answer questions.

# Context

- Read the issue in `{{ISSUE_DIR}}/issue.json`. It holds the issue, its comments and its parent issue. Comments by people without write access were removed; `omitted_comments` counts them. You have no access to GitHub: do not use `gh`, and do not look the issue up on the web, even where a document or skill says so.
- Follow `AGENTS.md` and `docs/agents/domain.md`. Read `GLOSSARY.md`, the parts of `docs/spec.md` and the ADRs in `docs/adr/` that touch the area.
- Look at the recent commits with `git log -n 10`.
- Explore the code and its tests before you change anything.

# Work

1. Work only on this issue, on the branch that is checked out. Meet every acceptance criterion.
2. Call the Skill tool with `mattpocock-skills:tdd` and build test-first where possible. The issue and the existing tests define the seams; do not wait for confirmation.
3. Run single tests often. Before you finish, `scripts/check.sh` must pass.
4. Update `README.md`, `docs/usage.md`, `docs/configuration.md`, `docs/spec.md` and `GLOSSARY.md` where the change makes them wrong.
5. Commit in the style of the existing history (`fix: ...`, `feat(tui): ...`). Leave no uncommitted changes. End each commit message with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.

Add a Go module only if the issue needs it. A change to `go.mod` or `go.sum` is not merged without a human: say in the pull request body why the module is needed and what you checked about it.

Do not weaken, skip or delete a test to make it pass. Do not change `.github/`, `scripts/`, `docs/agents/` or `AGENTS.md`; those control this factory.

# When something is unclear

Where the agreements say "ask the user", stop: if the issue is ambiguous in a way that changes the result, contradicts an ADR, or cannot be done, do not guess. Write what you found and your specific questions to `{{OUT}}/blocked.md` and end.

# Result

Do not push, open pull requests or comment; the workflow does that from these files:

- `{{OUT}}/pr-title.txt`: one line in the style of a commit subject (Conventional Commits). It decides the next release: `feat` raises the minor version, `fix` and `perf` the patch version, `!` marks a breaking change, other types release nothing.
- `{{OUT}}/pr.md`: the pull request body. Call the Skill tool with `mattpocock-skills:pr` for its format.
