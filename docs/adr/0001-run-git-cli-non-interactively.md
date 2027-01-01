# Run the git CLI non-interactively and fail closed

All git operations use the local `git` CLI, so the user's `~/.ssh/config` and git settings stay in effect. Because git and its helpers could otherwise disturb the TUI with password or host key prompts, git runs without a controlling terminal, askpass is disabled and ssh is forced into `BatchMode`. If `BatchMode` cannot be enforced reliably, the command is not started at all.

## Consequences

- Keys must be loaded in an agent and host keys confirmed outside the tool.
- `GIT_SSH` alone is rejected; users have to set `GIT_SSH_COMMAND`.
