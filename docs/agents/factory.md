# Software factory

GitHub Actions runs Claude Code on the issues of this repo, in the style of Matt Pocock's software factory: humans plan and specify, agents implement and review without supervision.

## Flow

```
new issue ──> Triage agent posts a recommendation, label needs-triage
                 │ you decide
                 v
label ready-for-agent ──> gate ──> implement ──> review ──> verify ──> land
                                       │                                │
                       questions: needs-info        merged, or PR + ready-for-human
```

| Job | What it does |
|---|---|
| gate | Stops if whoever started the run has no write access to the repo, or if the issue is closed, blocked by an open issue, or already has a branch |
| implement | An agent builds the issue test-first and commits. If the issue is unclear, it asks and stops |
| review | A second agent with fresh context reviews against the standards and the issue, fixes real problems and gives a verdict |
| verify | Merges the branch into the latest `main` and runs `scripts/check.sh` on Linux and macOS, without an agent |
| land | Opens the pull request and squash-merges it, which closes the issue |
| report | Comments on the issue if an agent has questions or a job failed |

Setting `ready-for-agent` is the only approval. **After that, a change can reach `main` without a human looking at it.** If its title is a `feat`, `fix` or `perf`, it is also released to Homebrew users (see `release.md`). The factory sets `ready-for-human` instead and leaves the pull request open if:

- the review agent does not approve,
- the checks fail or the branch conflicts with `main`,
- `main` moved after the checks ran,
- the change touches the Go modules (`go.mod`, `go.sum`, `go.work`, `vendor/`). Agents may add modules, but you decide whether to trust them.

If the change touches files that control the factory (`.github/`, `.claude/`, `scripts/`, `docs/agents/`, `AGENTS.md`, `CLAUDE.md`), it also sets `ready-for-human`, but does not push the branch or open a pull request: a changed workflow could start with the push and read the repo's secrets. A comment on the issue says how to get the change from the run's artifact. Read the diff before you push it. **The change is lost when GitHub deletes the artifact.** How long it is kept is set under Settings > Actions > General > Artifact and log retention.

Only people with write access to the repo can start an agent, in the factory and in triage (`.github/factory/may-start.sh`). The triage role can set labels, but that starts nothing. An issue opened by someone else gets no triage comment.

Text by others does not reach the agents, because it could carry instructions for them:

- `fetch-issue.sh` copies the issue before an agent starts. Comments by people without write access, and parent issues they opened, are left out. To pass on something useful from such a comment, write it in a comment of your own.
- The agents get that copy and no GitHub token.
- The issue itself is the exception: **setting the label approves its title and text, so read them first.** If an author without write access changes them later, the run stops and asks for a new label.
- Not covered: agents have internet access, because they need documentation and Go modules. Text on the web, including the comments left out above, can influence the code they write. Only the review agent and the checks stand between that and a release.

Issues run one at a time, in the order they were labelled, so that each builds on the one before. Up to 100 can wait.

## Operating it

- **Start**: set `ready-for-agent`, or run `gh workflow run factory.yml -f issue=<n>` for an issue that already has the label.
- **Stop**: cancel the run, or remove the label while the issue is still waiting. To stop everything: `gh workflow disable factory.yml`.
- **A job failed** (for example, the usage limit was reached): `gh run rerun <run-id> --failed`. Finished jobs are kept.
- **Start over**: close the pull request, delete the branch `factory/issue-<n>`, then remove and re-add `ready-for-agent`.

## Setup

1. Run `claude setup-token` and store the result: `gh secret set CLAUDE_CODE_OAUTH_TOKEN --env factory`. The environment `factory` must allow only the branch `main` (Settings > Environments), so that no workflow on another branch can read the token. The runs count against that Claude subscription. Renew the token when it expires.
2. Allow workflows to open pull requests (Settings > Actions > General > "Allow GitHub Actions to create and approve pull requests").
3. Install the [Claude GitHub App](https://github.com/apps/claude) for this repo, so that `claude[bot]` is the author of the pull requests.
4. Add two rulesets (Settings > Rules > Rulesets):
   - **`main`**, for the default branch: block deletion and force pushes, and require a pull request with an approval. On the bypass list are the repository admins and the Claude app, both *For pull requests only*. They can merge without an approval, but not push directly. `land` merges with `--admin`. Without the bypass, or when it falls back to the workflow token, the pull request stays open for you.
   - **`version tags`**, for `v*`: block updates, deletion and force pushes, without a bypass. New tags are allowed, because releases create them.

   Do not require status checks without trying a factory pull request first: `ci.yml` skips those.

## Design notes

- Agents run with all permissions of a Linux user of their own on a throwaway VM, without a GitHub token and without the Claude token. `sandbox.sh` keeps them from becoming root, from writing outside `/home/agent`, and from seeing the runner's files and processes. `token_proxy.py` runs outside the sandbox, adds the Claude token to model requests and sends them only to `api.anthropic.com`. An agent can therefore use the subscription while its job runs, but cannot take the token with it.
- An agent works in a copy of the repo. Nothing runs git in that copy outside the sandbox, and the agent jobs stay on `main`, because the agent controls the copy's git config and scripts.
- Agent jobs, `verify` and the checks before a release use no Go build cache. It holds compiled packages and test results, so a manipulated one could make the checks pass. Only `ci.yml` uses a cache.
- Agents pass commits on as a git bundle. Only `land` can write to the repo, and it runs neither an agent nor code from the branch.
- `land` pushes, opens and merges pull requests with a short-lived token of the Claude app (`claude-token.sh`), and the merge commit names Claude as co-author. The token comes from the same exchange that `anthropics/claude-code-action` uses, which is not a documented interface. If it fails, `land` uses the workflow token and the author is `github-actions[bot]`.
- `scripts/lint.sh` checks shell scripts, workflows, secrets and known vulnerabilities. Only `ci.yml` runs it, so a pull request by the factory is checked after the merge. The factory cannot change scripts or workflows, and changes to the Go modules wait for you anyway.
- The `verify` job runs the checks for the factory's pull requests, so `ci.yml` skips those. It covers pull requests by humans and every push to `main`, except merges made with the workflow token.
- Claude Code, the skills and all actions are pinned. Dependabot proposes updates of the actions and Go modules (`.github/dependabot.yml`). Update the others by hand in `.github/actions/setup-agent/action.yml` and `scripts/lint.sh`. The models are set in `.github/factory/run-agent.sh`: Opus implements and reviews, because their result can reach users without a human; Sonnet does the triage, which only recommends.
- The prompts are in `.github/factory/prompts/`.
