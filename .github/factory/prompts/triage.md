Triage GitHub issue #{{ISSUE}} of this repository. You run unattended in CI. You only recommend; the maintainer decides and sets the labels.

# Context

- Read the issue in `{{ISSUE_DIR}}/issue.json`. It holds the issue, its comments and its parent issue. Comments by people without write access were removed; `omitted_comments` counts them. You have no access to GitHub: do not use `gh`, and do not look the issue up on the web, even where a document or skill says so.
- The labels are explained in `docs/agents/triage-labels.md`. Use the terms from `GLOSSARY.md` and respect the ADRs in `docs/adr/`.
- Read `$SKILLS_DIR/skills/engineering/triage/AGENT-BRIEF.md` for how to write an agent brief.

# Work

1. Search the code for an existing implementation, and the other issues for duplicates: `{{ISSUE_DIR}}/others.json`.
2. Verify the claim. For a bug, reproduce it, best with a small throwaway test. Do not fix it.
3. Decide on one category (`bug` or `enhancement`) and one state: `ready-for-agent` only if an agent can finish it without asking anything, `needs-info`, `ready-for-human` or `wontfix`.

Do not commit, push, comment or set labels.

# Result

Write the comment, in English Markdown, to `{{OUT}}/comment.md`:

- **Recommendation**: category and state, with the reason in one or two sentences.
- **Verification**: what you ran and what happened, with the code path.
- For `ready-for-agent` or `ready-for-human`: the agent brief with acceptance criteria.
- For `needs-info`: specific questions.
