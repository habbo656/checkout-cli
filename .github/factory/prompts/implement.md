Implement GitHub issue #{{ISSUE}} of this repository. You run unattended in CI: nobody can answer questions.

# Context

- Read the issue with its comments: `gh issue view {{ISSUE}} --json number,title,body,labels,comments`. If it has a parent issue, read that too.
- Follow `AGENTS.md` and `docs/agents/domain.md`. Read `GLOSSARY.md`, the parts of `docs/spec.md` and the ADRs in `docs/adr/` that touch the area.
- Look at the recent commits with `git log -n 10`.
- Explore the code and its tests before you change anything.

# Work

1. Work only on this issue, on the branch that is checked out. Meet every acceptance criterion.
2. Call the Skill tool with `mattpocock-skills:tdd` and build test-first where possible. The issue and the existing tests define the seams; do not wait for confirmation.
3. Run single tests often. Before you finish, `scripts/check.sh` must pass.
4. Update `README.md`, `docs/spec.md` and `GLOSSARY.md` where the change makes them wrong.
5. Commit in the style of the existing history (`fix: ...`, `feat(tui): ...`). Leave no uncommitted changes. End each commit message with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.

Do not weaken, skip or delete a test to make it pass. Do not change `.github/`, `scripts/`, `docs/agents/` or `AGENTS.md`; those control this factory.

# When something is unclear

Where the agreements say "ask the user", stop: if the issue is ambiguous in a way that changes the result, contradicts an ADR, or cannot be done, do not guess. Write what you found and your specific questions to `{{OUT}}/blocked.md` and end.

# Result

Your GitHub token is read-only. Do not push, open pull requests or comment; the workflow does that from these files:

- `{{OUT}}/pr-title.txt`: one line in the style of a commit subject.
- `{{OUT}}/pr.md`: the pull request body. Call the Skill tool with `mattpocock-skills:pr` for its format.
