# Finish updates that have begun when the user aborts

Killing git in the middle of an update could leave the user's changes in a stash, or a half-finished rebase, without any message. Once an update has started to change a repository, an abort lets it finish; a pull gets a short grace period. Clones and fetches are still cancelled immediately: git is asked to end with `SIGTERM`, so that it can clean up, and killed if it has not ended after a short grace period. This also applies to `Ctrl+C`: the program waits for such updates before it exits.

The tool addresses its own stash by commit, never as "the latest stash", because git may report success without creating one (for example when only submodules have changed).

## Consequences

- Leaving the view can take a few seconds, or longer if a git hook hangs.
- If something is left behind, the view stays open and shows it.
