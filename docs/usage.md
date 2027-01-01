# Usage

What each view of checkout-cli does, and its keys. For a first overview, see the [README](../README.md); for the config file, [Configuration](configuration.md).

`checkout --version` prints the version and exits.

After starting, the tool shows the main menu in the style of Midnight Commander (blue double frame with a title, a table *No.* / *Menu item* with a coloured selection bar, the start directory in the status area below the table, a key bar at the bottom; it fills the terminal from 80×24):

1. Manage repo list
2. Check out / update
3. Manage branches
4. Remove repository
5. Quit

| Key | Effect |
|---|---|
| `↑` / `↓`, `k` / `j` | Move the selection |
| `Enter` | Open the selected item |
| `1` – `5` | Choose an item directly |
| `q`, `Esc` | In the main menu: quit |
| `Esc` | In a view: back to the main menu |
| `Ctrl+C` | Everywhere: quit |

Inside the views `q` does not quit the tool, because text input (e.g. a filter) is possible there.

## Manage repo list

The view loads the repos of all configured providers (showing "Loading repos from the providers…"). If a provider fails, its error message appears in the status area below the table, and the other providers are still shown. Repos that are already in the repo list (`repos:` in the local config, see [Repo list](configuration.md#repo-list-repos)) are checked. Saved repos that the provider no longer offers (or whose provider is no longer in the config) stay checked and are marked `not found`; you can uncheck them. If the provider itself failed, it is unknown whether the repo still exists, so the mark is missing in that case. Other notes: `archived`, `fork`, `empty` (no commits; cloning is allowed).

**Layout:** The view uses the Midnight Commander layout (see main menu): a table with the columns *Select* (`[x]` / `[ ]`), *Repo*, *Provider* and *Note* (the notes above, several separated by commas); the row under the cursor is a coloured bar. Below the table is the status area: the counter ("Checked: X of Y"), the search or filter with the state of `A` and `F` (`Archived (A): off · Forks (F): off`), the question for another directory name, messages and the errors of the providers. The key bar at the bottom shows the keys that are currently valid; because of the width of 80 columns it leaves out `j`/`k` (same as `↑`/`↓`) as well as `A` and `F` (shown in the status area).

| Key | Effect |
|---|---|
| `↑` / `↓`, `k` / `j` | Move the cursor (the list scrolls) |
| `Space` | Check or uncheck the repo |
| `a` / `n` | Check / uncheck all **visible** (filtered) repos |
| `/` | Open the search: type text (matches part of the provider, path and name, ignoring case), `Enter` applies the filter, `Esc` clears the search and closes it |
| `A` / `F` | Show or hide archived repos / forks (default: hidden) |
| `s` | Save (the view stays open) |
| `Esc` | Back. If there are unsaved changes, the tool asks: `s` save, `v` discard, `Esc` cancel |

Counter: "Checked: X of Y" (Y is all known repos, including hidden ones). Saving writes the list to the local config, sorted by provider and path; the directory name (`dir`) is the repo name. **Name collision:** When you check a repo, the tool checks the directory name. It is taken if another checked repo has the same name (ignoring case), or if `<start directory>/<dir>` already exists and is not a clone of this repo (not its own git repo, or `origin` matches neither the SSH nor the HTTPS URL; case, a trailing `/` and `.git` do not matter). The tool then asks for another directory name in the status area: type it, and `Enter` checks the name again (if it is rejected, the reason is shown and the question stays open) and checks the repo with the new name, which is saved as `dir`. `Esc` cancels, and the repo stays unchecked. An existing clone of this repo is allowed as a name. With `a` (check all visible) the tool does not ask; repos with a name collision stay unchecked and are counted, check them singly with `Space`. Leaving the view aborts loading that is still running. If the saved repo list is invalid, the view shows the errors and only `Esc` works.

## Check out / update

The view always processes the whole repo list (`repos:`, see [Repo list](configuration.md#repo-list-repos)). Before that it shows an overview: for each entry, whether the directory `<start directory>/<dir>` is checked out, the current branch and whether there are local changes. A directory without a git repo is shown as "directory without git repo".

| Key | Effect |
|---|---|
| `w` | Turn the option "Switch to the default branch before updating" on or off (default off; only before the start) |
| `Enter` | Check out or update all entries (only once each time the view is opened) |
| `↑` / `↓`, `k` / `j` | Move the cursor (the list scrolls) |
| `d` | Details of the entry under the cursor: the text from git (only for errors, only on request). `Esc` or `d` closes them |
| `Esc` | Back. If repos are being processed, the tool asks: `1` or `Esc` continues, `2` aborts and leaves the view. If a question about a conflict waits behind the one shown, the view stays open and shows that conflict; the next `Esc` leaves |

**Aborting while work is in progress:** After you confirm, running clones and fetches stop (git gets up to 2 seconds to clean up), and waiting repos are not started. The directory of an aborted clone is removed, so the next run clones the repo again; a directory that existed before the clone is never deleted. If an update has already begun (stash, branch switch, pull), it is finished (a pull is stopped after 10 seconds); only then does the view close. If something is left behind in a repo (changes in the stash, a conflict, a rebase in progress, local changes that are only in git's autostash, no branch checked out, a partial clone that could not be removed), the view stays open and shows it. This includes conflicts whose question is still open: it ends like "Report only" (the conflict and the stash stay), and the cursor is on such a repo. Conflicts you have already answered do not keep the view open, unless discarding one fails during the abort. The next `Esc` leaves the view. If a stopped pull left something behind, the message says where the local changes are and which git command helps (`git rebase --continue` or `--abort`; `git rebase --quit` or `git merge --quit` move the changes to the stash; `git checkout <branch>` goes back to the branch); the tool repairs nothing itself and does not switch the branch back. If the repo cannot be checked after a stopped pull, it is shown as an error. `Ctrl+C` quits without asking; the program then also waits for updates that have begun and prints such notes in the terminal, one for each conflict question that is still open.

For each entry:

- **Directory missing:** `git clone` (clone URL and transport according to the provider's `protocol`).
- **Directory exists:** `git fetch --prune --no-prune-tags origin` (including `git remote set-head origin --auto`), then `git pull --rebase --autostash`. Both use the protocol of the existing `origin` (the pull: of the remote the current branch follows), even if the provider's `protocol` has changed since the clone; `origin` is not rewritten. The fetch also removes outdated remote branches: if a branch was deleted on the remote, its `origin/<branch>` is removed, even if it was the last reference to commits that no local branch has. This pruning does not touch tags. Local changes are preserved (`--autostash`) without asking; the repo stays on its branch. If the option is on, a repo that is on another branch or detached first switches to the default branch (read locally from `origin/HEAD`, refreshed after the fetch); this counts as "updated". If the default branch cannot be determined, that is an error. If the remote is still empty (no branches), there is nothing to pull and the result is "unchanged". A clone that is still empty gets the first commits on the next run; if its branch does not exist on the remote, it moves to the default branch, even if the option is off.
- **Nothing to pull on the current branch:** This is not an error, and the branch, its upstream setting and the local changes stay as they are. The status says why:
  - `unchanged · branch has no upstream`: the branch follows no remote branch, for example because it was never pushed. The tool does not call `git pull`. If the repo already has unresolved files, the result is `Conflict`.
  - `unchanged · upstream branch is gone`: the remote no longer has the branch this one follows, for example because it was deleted after its pull request was merged. If the pull fails, the tool asks the remote the branch follows (not always `origin`), with the same protocol and token. If the remote gives no answer (network, login, unknown remote), the result stays `Error`.

  If the tool switched to the default branch first, this applies to the default branch, and the status is for example `updated · branch has no upstream`. Stashed changes are treated as after a successful pull. The summary counts these repos as "unchanged" or "updated". With a detached HEAD and the option off, the pull still ends with `Error`.
- **Option on, the repo has to switch and has uncommitted changes** (tracked files only): The tool asks for each repo (the questions come one after the other, the other repos keep running; answer with the keys `1`–`5`; `Esc` leaves the view, but if a question about a conflict waits behind the one shown, all open questions are dropped and the view stays open with the cursor on that conflict, until the next `Esc`):
  1. **Skip:** The repo stays unchanged and is not updated (the fetch has already run). Result: "skipped".
  2. **Stash:** `git stash`, switch to the default branch, update. The stash stays in place.
  3. **Stash + restore:** like Stash, followed by `git stash pop` on the default branch. If there is a conflict, the tool asks for this repo (keys `1`/`2`, `Esc` as above): `1` **Report only** – the conflict stays in the repo; `2` **Discard + report** – the conflict is discarded (`git reset --hard HEAD`, the repo is clean on the default branch). In both cases the stash is kept and the repo is shown with the result "Conflict" (message below the list, text from git with `d`). If you abort the run after that, a conflict question that is still open ends like "Report only". A repo in a conflict cannot be switched back by a reset after an abort (error for this repo, nothing is forced); after "Discard + report" it works.
  4. **Update only:** do not switch, update the current branch with `git pull --rebase --autostash`.
  5. **Abort run:** No more repos are started, and open questions are dropped. Repos that are already running are finished. The rows of repos that were not processed show "aborted". The tool then asks (as soon as nothing is running any more):
     - `1` **Keep:** The repos stay in their current state, and the summary ("Aborted: …") appears. `Esc` works like Keep and leaves the view.
     - `2` **Reset:** In all repos in which the tool did something, branch switches and stashes are undone: restored changes go back into the stash, the repo switches to its original branch (with a detached HEAD, to the original commit), and the stash is restored there. Clones and updates (pulls) that were already made stay. The row shows "reset"; if resetting a repo fails (e.g. because the original branch no longer exists), it shows "reset failed" with the error message (text from git with `d`), the stash is then kept, and the other repos are still reset. The summary counts the repos that were reset and the errors.

  **Errors after stashing:** If the switch fails, or with "Stash + restore" the pull, the tool restores the branch and the changes. If that is not possible (e.g. a conflict during the pull, or a pull stopped in the middle of a rebase) or "Stash" was chosen, the error message says that the changes are still in the stash. The tool only touches its own stash. Git does not stash changes in submodules; they stay in the working directory.

  The tool remembers for each repo what it did (stash created, branch switched, stash restored).
- **Directory without a git repo, with a different `origin` than the entry (SSH or HTTPS URL), or with an unknown provider:** error, the directory stays unchanged.

The entries are processed in parallel, at most 8 at a time; the others show "waiting". An error does not stop the others. At the end each row shows its result (`cloned`, `updated`, `unchanged`, `Error`, `Conflict`), and the status area shows the summary. "updated" means that the commit of the branch has changed or the tool switched to the default branch; `unchanged` and `updated` can carry a note if there was nothing to pull (see above). If there is a conflict (rebase or restoring the local changes), the tool does not abort anything: the conflict stays in the repo, resolve it there by hand. The status area shows the short error message of the entry under the cursor (only the subcommand and the exit code); the text from git is only shown with `d`. If the repo list is empty or invalid, the view shows a note and only `Esc` works.

**Layout:** The view uses the Midnight Commander layout (see main menu): a table with the columns *Repo*, *Provider* and *Status* (the local state before the start, then the progress or the result); the row under the cursor is a coloured bar. Below the table is the status area: the summary, the option "Switch to the default branch before updating" (`[x]` / `[ ]`) and below it the question with its answers or the error message of the entry under the cursor. The key bar at the bottom shows the keys that are currently valid (overview: `↑↓/jk move`, `w default branch`, `Enter update all`, `Esc back`; for a question `1-5 choose an answer`, for the conflict and abort questions `1`/`2` individually). The details (`d`) fill the frame.

## Manage branches

First version: delete merged local branches of **one** repo in a single action. Deleting never spans several repos.

1. **Choose a repo:** The view lists the entries of the repo list (`repos:`) whose directory `<start directory>/<dir>` is checked out (has its own `.git`). Entries that are not checked out are left out. Next to each repo is the number of its local branches without the protected ones (default branch, current branch). The numbers are loaded in the background when the view opens (`…` until then), and you can already choose a repo; if a number cannot be determined (e.g. `origin/HEAD` is missing), it shows `Count unknown: …`. If no repo is checked out, a note is shown and only `Esc` works. If the repo list is invalid, the view shows the errors and only `Esc` works.
2. **Select branches:** After `Enter` the view shows the local branches of the repo (no remote branches). The **default branch** (read locally from `origin/HEAD`) and the **current branch** are visible but protected (`[-]`, with the reason) and cannot be selected. If the repo is not on a branch (detached HEAD), only the default branch is protected. If the default branch cannot be determined (`origin/HEAD` is missing), the view shows an error and deletes nothing; in that case update the repo first with "Check out / update".
3. **Confirm:** `Enter` asks for confirmation (only with at least one selected branch): `1` deletes, `2` or `Esc` cancels (the selection stays).
4. **Result:** Branches are deleted one after the other, but only if they are merged (see below). For each branch the view shows `deleted`, `not deleted: not merged` or `Error: …`; an error does not stop the others. Unmerged branches are kept, and so is a branch whose check fails.

**What "merged" means:** A branch is merged if its work is in the default branch on the remote. The tool compares it with the local state of `origin/<default branch>`, without network access, so run "Check out / update" first if that is outdated. At least one of these must hold:

- **Merge:** `origin/<default branch>` contains the last commit of the branch.
- **Squash merge:** The complete change of the branch is the same patch as one commit in `origin/<default branch>` since the branch began.
- **Rebase merge:** The branch has no merge commits, and each of its commits is the same patch as a commit in `origin/<default branch>` since the branch began.

"The same patch" ignores line numbers and nothing else: whitespace, file modes and binary content count. In every other case the branch is kept, for example if the merge was adjusted or split into several commits, or if the branch got a new commit after the merge. A branch that is only pushed is not merged, and neither is one that is merged only into another branch. There is no option to force the deletion; use `git branch -D` yourself.

| Key | Effect |
|---|---|
| `↑` / `↓`, `k` / `j` | Move the cursor (the list scrolls) |
| `Enter` | Choose the repo / ask to confirm the selected branches |
| `Space` | Check or uncheck the branch (not protected branches) |
| `1` / `2` | In the question: delete / cancel |
| `Esc` | One step back: result or branch list → repo selection → main menu |

**Layout:** The view uses the Midnight Commander layout (see main menu): blue colours, a double frame with a title, and tables whose vertical column separators join the frame and the separator lines (repo selection: *Repo* / *Branches*, branch list: *Select* / *Branch* / *Note*, result: *Branch* / *Result*). Below the table, set off by a separator line, is the status area (repo, counter, question). The row under the cursor is a coloured bar across the full width. The key bar is a separate line below the frame, with its fields packed from the left (key in bright text on a dark background, label on cyan). The view fills the terminal (from 80×24) and adapts when the size changes.

## Remove repository

Removes **one** repo at a time: the directory `<start directory>/<dir>` is deleted and the entry is removed from `repos:`.

1. **Choose a repo:** The view lists all entries of the repo list; entries whose directory is missing have the status `not checked out`. If the repo list is empty or invalid, the view shows a note or the errors, and only `Esc` works.
2. **Check:** After `Enter` the tool looks for unsecured work (without network access, based on the local state of the remote branches): uncommitted changes (including untracked files) and local branches with unpushed commits (no upstream and commits that are not in any remote branch, or commits ahead of the upstream) that are not merged, and with a detached HEAD also commits that are not in any branch. "Merged" has the same meaning as in "Manage branches"; if the default branch cannot be determined, this is not checked and the branch is listed. Stashes and ignored files do not count. `Esc` aborts the check. If the check is not possible (e.g. a directory without its own git repo), the view shows the reason and removes nothing.
3. **Confirm:** The tool always asks: `1` removes, `2` or `Esc` cancels. If there is unsecured work, a warning on a red background is shown above the question in the status area and lists it (changes, branches with the number of commits); if there are more branches than fit in the status area, the list is shortened ("… and N more branches with unpushed commits") and the question stays visible. If the directory is missing, only the entry is removed from the list.
4. **Result:** First the directory is deleted, then the entry is removed from `.checkout-cli/config.yaml`. On success the view returns directly to the updated repo selection (the cursor is on the neighbouring entry) and briefly shows `<repo> removed` in the status area; the message disappears with the next key. If deleting the directory or writing the list fails, the entry stays in the list; in both cases the view shows the error, and `Esc` leads to the repo selection.

**Quitting during a removal:** A removal that has begun cannot be aborted. `Ctrl+C` quits without asking, but the program first waits until the directory is deleted and the entry is removed. If one of these steps fails, it prints a note in the terminal that names the repo and the failed step; on success it prints nothing.

| Key | Effect |
|---|---|
| `↑` / `↓`, `k` / `j` | Move the cursor (the list scrolls) |
| `Enter` | Choose the repo |
| `1` / `2` | In the question: remove / cancel |
| `Esc` | One step back: question or error result → repo selection → main menu |

**Layout:** The view uses the Midnight Commander layout (see main menu): a table with the columns *Repo*, *Provider* and *Status* (`checked out` / `not checked out`); the row under the cursor is a coloured bar. The table stays visible in all steps, and the cursor is on the chosen repo. Below the table is the status area: the prompt to choose a repo, the check, the warning and question or the error result, and the success message after removing. The key bar at the bottom shows the keys that are currently valid (selection: `↑↓/jk move`, `Enter remove repo`, `Esc back`; question: `1 Remove`, `2 Cancel`, `Esc Cancel`).
