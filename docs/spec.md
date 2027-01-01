# Spec: checkout-cli

This is the baseline spec of what is already implemented. New features and bugs are tracked as GitHub issues. Terms are defined in [`GLOSSARY.md`](../GLOSSARY.md), the reasons behind key decisions in [`docs/adr/`](./adr/), and usage and configuration in [`docs/usage.md`](./usage.md) and [`docs/configuration.md`](./configuration.md).

## Problem Statement

I work with many repositories on GitHub and GitLab. Cloning them one by one, keeping them up to date and cleaning up old branches and directories is repetitive, and it is easy to lose local work along the way.

## Solution

A small terminal tool. In a directory of my choice I pick the repositories that belong there. One action then clones or updates all of them. The tool also deletes merged branches and removes repositories, and it warns me before work is lost.

## User Stories

### Configuration

1. As a user, I want to configure several GitHub and GitLab accounts, including self-hosted servers, so that I can work with all my repositories in one place.
2. As a user, I want to choose ssh or https per provider, so that cloning works in each environment.
3. As a user, I want tokens to be read only from environment variables, so that they are never stored in a file.
4. As a user, I want a local config to replace or add providers for one start directory, so that different directories can show different repositories.
5. As a user, I want an example config on first start, so that I know what to fill in.
6. As a user, I want all config errors reported at once, so that I can fix them in one go.
7. As a user, I want to limit a provider to certain organisations or groups, so that I only see relevant repositories.

### Repo list

8. As a user, I want to see the repositories of all providers in one list, so that I can choose which ones belong to the start directory.
9. As a user, I want the other providers to load when one fails, so that a single outage does not block me.
10. As a user, I want to search and filter the list, so that I can find a repository among many.
11. As a user, I want archived repositories and forks hidden by default but available on demand, so that the list stays short.
12. As a user, I want empty repositories marked, so that I know what to expect when cloning them.
13. As a user, I want to check or uncheck all visible repositories at once, so that I can select a whole group quickly.
14. As a user, I want to enter another directory name when there is a name collision, so that two repositories with the same name can coexist.
15. As a user, I want missing entries kept and marked, so that I decide whether to drop them.
16. As a user, I want to be asked before unsaved changes are discarded, so that I do not lose my selection.
17. As a user, I want the rest of my local config and its comments preserved when the repo list is saved.

### Checking out and updating

18. As a user, I want an overview of every entry's state, branch and local changes before I start a run.
19. As a user, I want to clone missing and update existing repositories with one action, so that I do not handle them one by one.
20. As a user, I want repositories processed in parallel, so that a run finishes quickly.
21. As a user, I want local changes to survive an update without being asked.
22. As a user, I want to switch all repositories to their default branch before updating, so that I start from a common state.
23. As a user, I want to decide per repository what happens to local changes when switching: skip, stash, stash and restore, update only, or abort.
24. As a user, I want to choose between keep and reset after aborting, so that I can return to where I was.
25. As a user, I want to choose whether a conflict from restoring a stash stays in place or is discarded, with the stash kept either way.
26. As a user, I want to be asked before leaving while work is in progress, so that I do not abort by accident.
27. As a user, I want to be told when changes are left in a stash, so that I can find them again.
28. As a user, I want directories that do not belong to an entry left untouched and reported.
29. As a user, I want a result per repository and git's own error text on demand, so that I can fix problems.

### Cleaning up

30. As a user, I want to see how many deletable branches each repository has, so that I know where to clean up.
31. As a user, I want to delete several merged branches of a repository at once.
32. As a user, I want protected and unmerged branches kept, so that I cannot lose work.
33. As a user, I want to remove a repository's directory and its entry in one step.
34. As a user, I want unsecured work listed before I confirm a removal, so that I do not delete it by accident.
35. As a user, I want the entry kept if its directory could not be deleted, so that the list stays correct.

### Operation

36. As a user, I want a consistent layout in the style of Midnight Commander with the valid keys always visible, so that I can use every view without a manual.

## Implementation Decisions

- The tool is a Go program with a Bubble Tea TUI. It uses the local git CLI and the REST APIs of GitHub and GitLab with a personal access token.
- There are four modules: configuration and repo list, git, providers, and TUI. Only the git module starts git.
- Providers return repositories in one common model. Loading follows all result pages, yields no partial results on error, and never sends the token to another server.
- `base_url` is the server's web address. The API address is derived from it.
- A local provider with the same name replaces the root entry completely; fields are not merged.
- A run always covers the whole repo list, with at most 8 repositories at a time. An error in one repository does not stop the others.
- On an abort, git is asked to end and is killed only after a short grace period. The directory of an aborted clone is removed; a directory that existed before the clone is never deleted.
- After a pull that was stopped by an abort, the repository is checked for what this pull left behind (a rebase in progress, an autostash, a detached HEAD, conflicts). That is reported with the git command that helps, and not repaired.
- If a run is left while a question about a conflict from restoring a stash is open that the user may not have seen, the question ends like "report only" and the view stays open on that repository. Quitting prints a note for each such question that is still open.
- The provider's `protocol` decides how new clones are made. Existing clones are updated with the protocol of their `origin`, which is never rewritten.
- The default branch is read locally from `origin/HEAD` and refreshed on every fetch.
- A repository whose remote has no branches stays unchanged in a run. Once the remote has its first commit, the next run updates the empty clone; if its branch does not exist on the remote, it moves to the default branch.
- A current branch without an upstream, or whose upstream branch no longer exists on the remote it follows, has nothing to pull. That is a normal result with a note, not an error. Whether the branch is gone is decided by asking that remote after a failed pull, never by the local remote-tracking ref; if the remote cannot be asked, the pull error stays.
- Quitting waits until a removal that has begun is finished, and prints a note if deleting the directory or removing the entry fails.
- Branches are deleted within one repository only, never across repositories.
- A branch is merged if its work is in `origin/<default branch>`: it contains the branch, or a local patch comparison finds a squash or rebase merge. The branch's upstream plays no role, and in doubt the branch is kept. Deleting branches and the check for unsecured work use the same definition, without network access.
- The fetch of a run removes outdated remote branches, so that they do not count as a place where work is secured.
- All views share the same layout building blocks. Text from external sources is escaped before it is displayed.
- User-facing text, documentation and issues are English.

## Testing Decisions

- Tests check external behaviour: what the user sees and the resulting state of repositories and files.
- The preferred seam is the TUI model. Tests open a view through the real menu, send key presses, and check the screen and the repositories on disk.
- Below that, each module is tested at its public interface: git operations against temporary local repositories, providers against local HTTP test servers, and configuration against temporary files.
- Tests use neither the network nor the user's own git configuration.

## Out of Scope

- Updating only some entries of the repo list
- Pushing, committing or resolving conflicts
- Creating, renaming or force-deleting branches
- Removing several repositories at once

## Further Notes

- The project should stay simple; extra safeguards for exotic edge cases are not a goal.
- The token user name sent to GitLab (`x-access-token`) has not been verified against a real GitLab server.
- Helper processes of git are only terminated on Linux and macOS. On other systems only git itself is stopped.
