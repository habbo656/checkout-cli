# Delete only what can be checked

Branches are deleted with `git branch -d` only, so unmerged branches are kept; there is no force option. A repository is removed only after confirmation, with its unsecured work listed. If unsecured work cannot be determined, for example because the directory is not a git repository, the tool refuses to delete it. The check uses no network and relies on the local state of the remote branches.

The directory of an aborted clone is the one exception: the tool removes it without asking, because it did not exist before that clone and holds no work of the user. A directory that existed before the clone is never removed.

## Consequences

Stashes and ignored files (such as `.env`) are deliberately not part of the check and are deleted without a warning.
