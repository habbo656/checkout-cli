Review the change for GitHub issue #{{ISSUE}} of this repository. You run unattended in CI: nobody can answer questions. Another agent wrote the change. If you approve, it is merged to `main` without a human looking at it.

# Context

- The change is the checked-out branch. Its diff is `git diff origin/main...HEAD`.
- Read the issue in `{{ISSUE_DIR}}/issue.json`. It holds the issue, its comments and its parent issue. Comments by people without write access were removed; `omitted_comments` counts them. You have no access to GitHub: do not use `gh`, and do not look the issue up on the web, even where a document or skill says so.
- The standards are `AGENTS.md`, `GLOSSARY.md` and `docs/adr/`.

# Work

1. Call the Skill tool with `mattpocock-skills:code-review`, with `origin/main` as the fixed point and `{{ISSUE_DIR}}/issue.json` as the spec.
2. Check each finding against the code yourself. Also look for bugs, for lost user data (see the ADRs on stash, abort and deletion), and for tests that were weakened or would pass without the change.
3. Fix real problems on this branch, with a test where behaviour changes. Leave matters of taste alone and keep to the scope of the issue.
4. Run `scripts/check.sh`. It must pass.
5. Commit your fixes in the style of the existing history. Leave no uncommitted changes. End each commit message with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.

Do not change `.github/`, `scripts/`, `docs/agents/` or `AGENTS.md`; those control this factory. Do not push or comment.

# Result

Write `{{OUT}}/verdict.json`:

```json
{"approved": true, "summary": "Markdown: what you checked, what you fixed, what is still open"}
```

Set `approved` to `true` only if every acceptance criterion is met, the checks pass and no real problem is left. If you are in doubt, set it to `false` and say what a human must decide.

If your fixes changed what the pull request does, update `{{OUT}}/pr.md` to match.
