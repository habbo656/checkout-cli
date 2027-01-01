# Update with rebase and autostash, and leave conflicts to the user

Repositories are updated with `git pull --rebase --autostash` and without asking, so that local changes survive an update of the whole repo list. The tool asks only when a default branch switch would move local changes. If a rebase conflicts, the tool leaves the conflict in place instead of aborting the rebase, and reports the repository.
