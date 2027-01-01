# checkout-cli

A terminal tool that keeps a chosen set of GitHub and GitLab repositories checked out and up to date in one directory. The user interface uses these terms.

## Language

### Configuration

**Provider**:
A configured account on a GitHub or GitLab server from which repositories are offered.
_Avoid_: Host, remote, service

**Start directory**:
The directory the tool was started in. All checked-out repositories live directly inside it.
_Avoid_: Target directory, workspace

**Root config**:
The user-wide configuration shared by all start directories.
_Avoid_: Global config, default config

**Local config**:
The configuration that belongs to one start directory and also holds its repo list.
_Avoid_: Project config

### Repositories

**Repo list**:
The repositories the user has chosen for a start directory.
_Avoid_: Selection, favourites

**Entry**:
One repository in the repo list, together with the directory name it uses in the start directory.
_Avoid_: Item, record

**Checked out**:
An entry whose directory exists in the start directory as its own git repository.
_Avoid_: Installed, downloaded

**Missing entry**:
An entry that its provider, although reachable, no longer offers.
_Avoid_: Deleted repo, orphan

**Name collision**:
A directory name that is already used by another entry or by a directory that is not a clone of this repository.
_Avoid_: Conflict (reserved for git conflicts)

### Updating

**Run**:
One pass over the whole repo list that clones entries that are not checked out and updates the others.
_Avoid_: Sync, job

**Default branch switch**:
The optional step of a run that moves a repository to its default branch before updating it.
_Avoid_: Reset to main

**Local changes**:
Uncommitted changes to tracked files. Untracked files do not count.
_Avoid_: Dirty state, unsecured work

**Abort**:
Ending a run early. Nothing new is started, and updates that have begun are finished.
_Avoid_: Kill, cancel

**Keep**:
Leaving the repositories as they are after an abort.

**Reset**:
Undoing the branch switches and stashes of an aborted run. Clones and pulled commits stay.
_Avoid_: Rollback, revert

### Cleaning up

**Protected branch**:
The default branch and the current branch, which the tool never offers for deletion.
_Avoid_: Locked branch

**Merged branch**:
A local branch whose work is in the default branch on the remote, as of the last fetch. Squash and rebase merges count; being pushed, or merged only into another branch, does not.
_Avoid_: Pushed branch, finished branch

**Unsecured work**:
Work that would be lost if the repository's directory were deleted: uncommitted changes including untracked files, and commits that exist only locally, unless they belong to a merged branch. Stashes and ignored files do not count.
_Avoid_: Local changes, unsaved work
