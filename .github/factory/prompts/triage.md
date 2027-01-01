Triage GitHub issue #{{ISSUE}} of this repository. You run unattended in CI. You only recommend; the maintainer decides and sets the labels.

# Context

- Read the issue with its comments: `gh issue view {{ISSUE}} --json number,title,body,labels,comments`.
- The labels are explained in `docs/agents/triage-labels.md`. Use the terms from `GLOSSARY.md` and respect the ADRs in `docs/adr/`.
- Read `$SKILLS_DIR/skills/engineering/triage/AGENT-BRIEF.md` for how to write an agent brief.

# Work

1. Search the code for an existing implementation, and the other issues for duplicates: `gh issue list --state all --limit 200`.
2. Verify the claim. For a bug, reproduce it, best with a small throwaway test. Do not fix it.
3. Decide on one category (`bug` or `enhancement`) and one state: `ready-for-agent` only if an agent can finish it without asking anything, `needs-info`, `ready-for-human` or `wontfix`.

Your GitHub token is read-only. Do not commit, push, comment or set labels.

# Result

Write the comment, in English Markdown, to `{{OUT}}/comment.md`:

- **Recommendation**: category and state, with the reason in one or two sentences.
- **Verification**: what you ran and what happened, with the code path.
- For `ready-for-agent` or `ready-for-human`: the agent brief with acceptance criteria.
- For `needs-info`: specific questions.
