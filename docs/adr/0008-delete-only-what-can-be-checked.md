# Delete only what can be checked

A branch is deleted only if it is merged: its work is in `origin/<default branch>`. Either that branch contains it, or a local patch comparison shows a squash merge (the complete change is the same patch as one commit there) or a rebase merge (each commit is the same patch as a commit there). Only line numbers are ignored in the comparison, and in doubt the branch is kept. There is no force option.

The tool makes this check itself, and only after it has passed does it run `git branch -D`. `git branch -d` is not a suitable check: it compares with the branch's upstream or the current `HEAD`, so it deletes pushed branches that are not merged, and keeps merged ones if the local default branch is outdated or the merge was a squash or rebase. `git cherry` is not suitable either, because it ignores whitespace.

A repository is removed only after confirmation, with its unsecured work listed; the commits of a merged branch count as secured. If unsecured work cannot be determined, for example because the directory is not a git repository, the tool refuses to delete it. Neither check uses the network or a provider API; both rely on the local state of the remote branches. The fetch of a run therefore prunes outdated remote branches.

The directory of an aborted clone is the one exception: the tool removes it without asking, because it did not exist before that clone and holds no work of the user. A directory that existed before the clone is never removed.

## Consequences

- The checks are only as fresh as the last fetch.
- Pruning can remove the last reference to commits that no local branch has.
- Merges that were adjusted or split into several commits are not recognised; such branches have to be deleted by hand.
- Stashes and ignored files (such as `.env`) are deliberately not part of the check and are deleted without a warning.
