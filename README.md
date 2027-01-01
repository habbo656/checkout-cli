# checkout-cli

Terminal tool for checking out and updating local Git repositories from GitHub and GitLab.

> Status: in development. Implemented so far: loading the configuration, the main menu, "Manage repo list", "Check out / update", "Manage branches" (first version: deleting branches) and "Remove repository". The repos live in the directory the tool is started in (start directory).

## Installation

With [Homebrew](https://brew.sh) on macOS or Linux:

```sh
brew install habbo656/tap/checkout-cli
```

The tool needs `git` in the `PATH`.

## Starting

The command is `checkout`. Run it in the directory your repos belong to:

```sh
checkout
```

`checkout --version` prints the version.

To build it from source, you need Go 1.27 or newer:

```sh
go build ./cmd/checkout
./checkout
```

## Usage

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

### Manage repo list

The view loads the repos of all configured providers (showing "Loading repos from the providers…"). If a provider fails, its error message appears in the status area below the table, and the other providers are still shown. Repos that are already in the repo list (`repos:` in the local config, see below) are checked. Saved repos that the provider no longer offers (or whose provider is no longer in the config) stay checked and are marked `not found`; you can uncheck them. If the provider itself failed, it is unknown whether the repo still exists, so the mark is missing in that case. Other notes: `archived`, `fork`, `empty` (no commits; cloning is allowed).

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

### Check out / update

The view always processes the whole repo list (`repos:`, see below). Before that it shows an overview: for each entry, whether the directory `<start directory>/<dir>` is checked out, the current branch and whether there are local changes. A directory without a git repo is shown as "directory without git repo".

| Key | Effect |
|---|---|
| `w` | Turn the option "Switch to the default branch before updating" on or off (default off; only before the start) |
| `Enter` | Check out or update all entries (only once each time the view is opened) |
| `↑` / `↓`, `k` / `j` | Move the cursor (the list scrolls) |
| `d` | Details of the entry under the cursor: the text from git (only for errors, only on request). `Esc` or `d` closes them |
| `Esc` | Back. If repos are being processed, the tool asks: `1` or `Esc` continues, `2` aborts and leaves the view |

**Aborting while work is in progress:** After you confirm, running clones and fetches stop (git gets up to 2 seconds to clean up), and waiting repos are not started. The directory of an aborted clone is removed, so the next run clones the repo again; a directory that existed before the clone is never deleted. If an update has already begun (stash, branch switch, pull), it is finished (a pull is stopped after 10 seconds); only then does the view close. If something is left behind in a repo (changes in the stash, a conflict, a partial clone that could not be removed), the view stays open and shows it. `Ctrl+C` quits without asking; the program then also waits for updates that have begun and prints such notes in the terminal.

For each entry:

- **Directory missing:** `git clone` (clone URL and transport according to the provider's `protocol`).
- **Directory exists:** `git fetch origin` (including `git remote set-head origin --auto`), then `git pull --rebase --autostash`. Both use the protocol of the existing `origin` (the pull: of the remote the current branch follows), even if the provider's `protocol` has changed since the clone; `origin` is not rewritten. Local changes are preserved (`--autostash`) without asking; the repo stays on its branch. If the option is on, a repo that is on another branch or detached first switches to the default branch (read locally from `origin/HEAD`, refreshed after the fetch); this counts as "updated". If the default branch cannot be determined, that is an error. If the remote is still empty (no branches), there is nothing to pull and the result is "unchanged". A clone that is still empty gets the first commits on the next run; if its branch does not exist on the remote, it moves to the default branch, even if the option is off.
- **Option on, the repo has to switch and has uncommitted changes** (tracked files only): The tool asks for each repo (the questions come one after the other, the other repos keep running; answer with the keys `1`–`5`, `Esc` leaves the view):
  1. **Skip:** The repo stays unchanged and is not updated (the fetch has already run). Result: "skipped".
  2. **Stash:** `git stash`, switch to the default branch, update. The stash stays in place.
  3. **Stash + restore:** like Stash, followed by `git stash pop` on the default branch. If there is a conflict, the tool asks for this repo (keys `1`/`2`, `Esc` leaves the view): `1` **Report only** – the conflict stays in the repo; `2` **Discard + report** – the conflict is discarded (`git reset --hard HEAD`, the repo is clean on the default branch). In both cases the stash is kept and the repo is shown with the result "Conflict" (message below the list, text from git with `d`). If you abort the run after that, a conflict question that is still open ends like "Report only". A repo in a conflict cannot be switched back by a reset after an abort (error for this repo, nothing is forced); after "Discard + report" it works.
  4. **Update only:** do not switch, update the current branch with `git pull --rebase --autostash`.
  5. **Abort run:** No more repos are started, and open questions are dropped. Repos that are already running are finished. The rows of repos that were not processed show "aborted". The tool then asks (as soon as nothing is running any more):
     - `1` **Keep:** The repos stay in their current state, and the summary ("Aborted: …") appears. `Esc` works like Keep and leaves the view.
     - `2` **Reset:** In all repos in which the tool did something, branch switches and stashes are undone: restored changes go back into the stash, the repo switches to its original branch (with a detached HEAD, to the original commit), and the stash is restored there. Clones and updates (pulls) that were already made stay. The row shows "reset"; if resetting a repo fails (e.g. because the original branch no longer exists), it shows "reset failed" with the error message (text from git with `d`), the stash is then kept, and the other repos are still reset. The summary counts the repos that were reset and the errors.

  **Errors after stashing:** If the switch fails, or with "Stash + restore" the pull, the tool restores the branch and the changes. If that is not possible (e.g. a conflict during the pull) or "Stash" was chosen, the error message says that the changes are still in the stash. The tool only touches its own stash. Git does not stash changes in submodules; they stay in the working directory.

  The tool remembers for each repo what it did (stash created, branch switched, stash restored).
- **Directory without a git repo, with a different `origin` than the entry (SSH or HTTPS URL), or with an unknown provider:** error, the directory stays unchanged.

The entries are processed in parallel, at most 8 at a time; the others show "waiting". An error does not stop the others. At the end each row shows its result (`cloned`, `updated`, `unchanged`, `Error`, `Conflict`), and the status area shows the summary. "updated" means that the commit of the branch has changed. If there is a conflict (rebase or restoring the local changes), the tool does not abort anything: the conflict stays in the repo, resolve it there by hand. The status area shows the short error message of the entry under the cursor (only the subcommand and the exit code); the text from git is only shown with `d`. If the repo list is empty or invalid, the view shows a note and only `Esc` works.

**Layout:** The view uses the Midnight Commander layout (see main menu): a table with the columns *Repo*, *Provider* and *Status* (the local state before the start, then the progress or the result); the row under the cursor is a coloured bar. Below the table is the status area: the summary, the option "Switch to the default branch before updating" (`[x]` / `[ ]`) and below it the question with its answers or the error message of the entry under the cursor. The key bar at the bottom shows the keys that are currently valid (overview: `↑↓/jk move`, `w default branch`, `Enter update all`, `Esc back`; for a question `1-5 choose an answer`, for the conflict and abort questions `1`/`2` individually). The details (`d`) fill the frame.

### Manage branches

First version: delete merged local branches of **one** repo in a single action. Deleting never spans several repos.

1. **Choose a repo:** The view lists the entries of the repo list (`repos:`) whose directory `<start directory>/<dir>` is checked out (has its own `.git`). Entries that are not checked out are left out. Next to each repo is the number of its local branches without the protected ones (default branch, current branch). The numbers are loaded in the background when the view opens (`…` until then), and you can already choose a repo; if a number cannot be determined (e.g. `origin/HEAD` is missing), it shows `Count unknown: …`. If no repo is checked out, a note is shown and only `Esc` works. If the repo list is invalid, the view shows the errors and only `Esc` works.
2. **Select branches:** After `Enter` the view shows the local branches of the repo (no remote branches). The **default branch** (read locally from `origin/HEAD`) and the **current branch** are visible but protected (`[-]`, with the reason) and cannot be selected. If the repo is not on a branch (detached HEAD), only the default branch is protected. If the default branch cannot be determined (`origin/HEAD` is missing), the view shows an error and deletes nothing; in that case update the repo first with "Check out / update".
3. **Confirm:** `Enter` asks for confirmation (only with at least one selected branch): `1` deletes, `2` or `Esc` cancels (the selection stays).
4. **Result:** Branches are deleted one after the other with `git branch -d`, so only merged branches are deleted. For each branch the view shows `deleted`, `not deleted: not merged` or `Error: …`; an error does not stop the others. Unmerged branches are kept.

| Key | Effect |
|---|---|
| `↑` / `↓`, `k` / `j` | Move the cursor (the list scrolls) |
| `Enter` | Choose the repo / ask to confirm the selected branches |
| `Space` | Check or uncheck the branch (not protected branches) |
| `1` / `2` | In the question: delete / cancel |
| `Esc` | One step back: result or branch list → repo selection → main menu |

**Layout:** The view uses the Midnight Commander layout (see main menu): blue colours, a double frame with a title, and tables whose vertical column separators join the frame and the separator lines (repo selection: *Repo* / *Branches*, branch list: *Select* / *Branch* / *Note*, result: *Branch* / *Result*). Below the table, set off by a separator line, is the status area (repo, counter, question). The row under the cursor is a coloured bar across the full width. The key bar is a separate line below the frame, with its fields packed from the left (key in bright text on a dark background, label on cyan). The view fills the terminal (from 80×24) and adapts when the size changes.

### Remove repository

Removes **one** repo at a time: the directory `<start directory>/<dir>` is deleted and the entry is removed from `repos:`.

1. **Choose a repo:** The view lists all entries of the repo list; entries whose directory is missing have the status `not checked out`. If the repo list is empty or invalid, the view shows a note or the errors, and only `Esc` works.
2. **Check:** After `Enter` the tool looks for unsecured work (without network access, based on the local state of the remote branches): uncommitted changes (including untracked files) and local branches with unpushed commits (no upstream and commits that are not in any remote branch, or commits ahead of the upstream), and with a detached HEAD also commits that are not in any branch. Stashes and ignored files do not count. `Esc` aborts the check. If the check is not possible (e.g. a directory without its own git repo), the view shows the reason and removes nothing.
3. **Confirm:** The tool always asks: `1` removes, `2` or `Esc` cancels. If there is unsecured work, a warning on a red background is shown above the question in the status area and lists it (changes, branches with the number of commits); if there are more branches than fit in the status area, the list is shortened ("… and N more branches with unpushed commits") and the question stays visible. If the directory is missing, only the entry is removed from the list.
4. **Result:** First the directory is deleted, then the entry is removed from `.checkout-cli/config.yaml`. On success the view returns directly to the updated repo selection (the cursor is on the neighbouring entry) and briefly shows `<repo> removed` in the status area; the message disappears with the next key. If deleting the directory or writing the list fails, the entry stays in the list; in both cases the view shows the error, and `Esc` leads to the repo selection.

| Key | Effect |
|---|---|
| `↑` / `↓`, `k` / `j` | Move the cursor (the list scrolls) |
| `Enter` | Choose the repo |
| `1` / `2` | In the question: remove / cancel |
| `Esc` | One step back: question or error result → repo selection → main menu |

**Layout:** The view uses the Midnight Commander layout (see main menu): a table with the columns *Repo*, *Provider* and *Status* (`checked out` / `not checked out`); the row under the cursor is a coloured bar. The table stays visible in all steps, and the cursor is on the chosen repo. Below the table is the status area: the prompt to choose a repo, the check, the warning and question or the error result, and the success message after removing. The key bar at the bottom shows the keys that are currently valid (selection: `↑↓/jk move`, `Enter remove repo`, `Esc back`; question: `1 Remove`, `2 Cancel`, `Esc Cancel`).

## Configuration

The configuration is a YAML file. There are two levels, which are merged.

| Level | Path | Purpose |
|---|---|---|
| Root config | `$XDG_CONFIG_HOME/checkout-cli/config.yaml`, or `~/.config/checkout-cli/config.yaml` if `$XDG_CONFIG_HOME` is not set | Shared settings, e.g. all providers |
| Local config | `.checkout-cli/config.yaml` in the directory the tool is started in | Differences for this directory |

This way different directories can have different configurations.

### First start

If there is neither a root config nor a local config, the tool creates an example config as the root config. It prints the path and exits. Edit the file, set the token environment variables and start the tool again.

### Structure

```yaml
providers:
  - name: github                  # unique name, shown in messages (see below)
    type: github                  # github | gitlab
    base_url: https://github.com  # server address, without API path
    token_env: GITHUB_TOKEN       # name of the environment variable with the token
    protocol: ssh                 # ssh | https
    orgs: [my-org]                # optional, only for github

  - name: sample-gitlab
    type: gitlab
    base_url: https://gitlab.example.com
    token_env: GITLAB_TOKEN
    protocol: https
    groups: [team-a]              # optional, only for gitlab
```

### Fields

| Field | Required | Description |
|---|---|---|
| `providers[].name` | yes | Unique name of the provider, 1–40 characters: letters, digits, `-` and `_` (no token prefix such as `ghp_`). The config rejects other names ("provider #N: name must be 1–40 characters: letters, digits, - and _"). The name appears in messages, in the views and in the repo list. |
| `providers[].type` | yes | `github` or `gitlab`. |
| `providers[].base_url` | yes | Address of the server (web URL), without an API path for both providers: GitHub `https://github.com`, or for GitHub Enterprise Server e.g. `https://github.example.com`; GitLab `https://gitlab.com` or your own server. A trailing `/` is removed. |
| `providers[].token_env` | yes | Name of the environment variable that holds the personal access token. |
| `providers[].protocol` | yes | Protocol for new clones: `ssh` or `https`. Existing clones keep the protocol of their `origin`. |
| `providers[].orgs` | no | GitHub only: only repos of these organisations are loaded. |
| `providers[].groups` | no | GitLab only: only projects of these groups are loaded. |

Unknown fields are errors, so that typos are noticed. All errors are reported together. Only YAML syntax errors stop the tool immediately. A file may contain only one YAML document (no `---`), and each `name` may appear only once per file.

All text fields and list entries must be YAML text. Numbers, `true`/`false` and tagged values such as `!!binary` are reported as type errors. Put such values in quotes. A duplicate `name` is reported, and the second entry is still checked completely.

**YAML anchors and aliases:** Aliases for values work (e.g. `base_url: &url https://github.com` and later `base_url: *url`, likewise for lists and whole provider entries). The YAML merge key `<<` is deliberately **not** supported and is rejected with the message "YAML merge key << is not supported". To share values, use aliases for single fields instead.

`orgs` for GitLab providers and `groups` for GitHub providers are an error, even as an empty list (`[]`).

Error messages do not repeat values from the config, so that tokens entered by mistake never show up anywhere. Instead they name the field, the line and the allowed values. This also applies to unknown field names (only the line is given) and to `token_env` (the message does not give the name of the variable). The only exception is the provider name. It must be harmless (at most 40 characters, only letters, digits, `_` and `-`, no token prefix such as `ghp_` or `github_pat_`), otherwise the config rejects it; the message then gives the position of the provider, e.g. `provider #2`. That is why the name can safely appear in messages and in the repo list. `token_env` must be the name of an environment variable (no token prefix), and `base_url` must not contain credentials (`user:password@`).

#### `base_url`

`base_url` is the address at which you reach the server in your browser. The tool derives the API address from it. You must **not** give an API path such as `/api/v3` or `/api/v4`, otherwise the configuration is rejected with an error.

| Provider | `base_url` | API address (derived) |
|---|---|---|
| GitHub | `https://github.com` | `https://api.github.com` |
| GitHub Enterprise Server | `https://github.example.com` | `https://github.example.com/api/v3` |
| GitLab | `https://gitlab.com` or your own server | `<base_url>/api/v4` |

**Always use an `https://` address for real tokens.** With `http://` the tool sends the token unencrypted over the network. The tool also does not follow HTTP redirects of the API (a redirect is reported as an error), so that the token never goes to another server; an `http://` server that redirects to `https://` must therefore be configured with `https://` directly.

`https://api.github.com` is not allowed as `base_url` (not for other providers either); use `https://github.com`. A trailing `/` is removed. Paths without an `api` segment, e.g. GitLab at `https://example.com/gitlab`, are allowed.

### Start directory

The repos live in the directory the tool is started in (also with `--config`). The field `target_dir` no longer exists. If it is still in a config, the tool reports "target_dir is no longer supported; repos live in the start directory". In that case remove it from the file.

### Merging the root config and the local config

- A local provider with the same `name` replaces the root entry completely. Individual fields are not carried over.
- Local providers with a new `name` are added.

Example: The root config contains the providers `github` and `sample-gitlab`. In one project directory, only the projects of the group `team-b` should appear for GitLab:

```yaml
# <project directory>/.checkout-cli/config.yaml
providers:
  - name: sample-gitlab
    type: gitlab
    base_url: https://gitlab.example.com
    token_env: GITLAB_TOKEN
    protocol: https
    groups: [team-b]
```

### Repo list (`repos:`)

Which repos belong to a start directory is stored in the `repos:` section of the local config (`<start directory>/.checkout-cli/config.yaml`). The tool normally maintains this section ("Manage repo list"); you do not have to write it by hand. When saving, the tool replaces only this section; the rest of the file and its comments are preserved. If the file or directory is missing, it is created.

```yaml
repos:
  - provider: github                       # name of the provider from the config
    path: sample/foo                       # full path, for GitLab also group/subgroup/foo
    dir: foo                               # directory name in the start directory
    ssh_url: git@github.com:sample/foo.git
    https_url: https://github.com/sample/foo.git
```

All five fields are required. `dir` must be unique (ignoring case; Σ, σ and ς count as equal, I and ı do not) and a simple directory name: not empty, not `.` or `..`, without `/`, `\` and control characters. The URLs must not contain credentials (`user:password@`, for https not `token@` either), a query (`?`) or a fragment (`#`); `git@host:path` is allowed for `ssh_url`. In the list, `https_url` may also start with `http://` (self-hosted GitLab), but with `protocol: https` the tool only clones over `https://`. The tool reports invalid entries by their position (`repos #2`), without repeating the values. An entry whose `provider` is not (or no longer) in the config is not an error; it is kept and marked in the view.

`repos:` is only allowed in the local config. If it is in the root config or in a file given with `--config`, the tool reports an error. The tool also rejects a `--config` that points to `.checkout-cli/config.yaml` of the start directory ("--config must not point to .checkout-cli/config.yaml; start without --config"). When saving, the tool checks that the new file can be read again; otherwise the old one stays unchanged.

### `--config`

```sh
checkout --config /path/to/config.yaml
```

With `--config` only the given file is used. The root config and the local config are ignored, and no example config is created. The repo list still belongs to the start directory: with `--config` it is also read from and written to the local config `<start directory>/.checkout-cli/config.yaml`, not the given file.

## Git access

The tool calls the local `git` CLI and turns off its interactive prompts. There should be no password, passphrase or host key prompts; if something required is missing, the command usually ends with an error. This is not a guarantee, because the behaviour also depends on `git`, `ssh` and your configuration. For every call:

- No askpass programs are used (`GIT_ASKPASS`, `core.askPass` and `SSH_ASKPASS` are turned off, `DISPLAY` and `WAYLAND_DISPLAY` are not passed on) and `GIT_TERMINAL_PROMPT=0` is set. If you already set these variables in your environment, the tool overrides them for `git`.
- **Credential helpers of the system are not used.** The tool clears the helper list (`credential.helper`) from the system, user and repo config, e.g. the macOS keychain (`osxkeychain`) or the Git Credential Manager. With https the token comes only from the environment variable named in `token_env`. For cloning, `fetch` and `pull` the tool passes it through its own credential helper, only for the host from `base_url`, and does not store it in `.git/config`.
- For commands that contact a remote, the tool sets `GIT_SSH_COMMAND` so that `-o BatchMode=yes` comes directly after the `ssh` program and before your own options. OpenSSH uses the first value of an option, so a `-o BatchMode=no` of yours has no effect. Your `~/.ssh/config` stays in effect. The basis is your `GIT_SSH_COMMAND`, otherwise `core.sshCommand`, otherwise `ssh`.
- With https the tool starts `git` with https as the only allowed protocol. For this it sets `GIT_ALLOW_PROTOCOL=https` (according to the git documentation it takes precedence over all `protocol.*.allow` settings, including `protocol.ssh.allow=always` in your config, and it overrides a value you set yourself) as well as `protocol.allow=never` and `protocol.https.allow=always`. With `ssh`, a `GIT_ALLOW_PROTOCOL` you set stays unchanged. With https the SSH checks below do not apply, and a `GIT_SSH` that is set does no harm either. In return, a `url.<new>.insteadOf` rewrite in your git config, for example, cannot start ssh unnoticed while cloning, and plain-text `http` is ruled out. (For cloning the transport is derived from the provider's `protocol`. For `fetch` it is derived from the URL git uses for `origin`, for `pull` from that of the remote the current branch follows, including `insteadOf` rewrites; if that is neither https nor ssh, from `protocol`.)
- **With SSH (or an unknown protocol) the tool stops instead of starting without BatchMode** if it cannot safely adapt the `ssh` call (error "the ssh call cannot be secured with BatchMode"):
  - Only `GIT_SSH` is set. This is not supported; use `GIT_SSH_COMMAND` (e.g. `GIT_SSH_COMMAND="/path/to/ssh -i ~/.ssh/key"`).
  - `core.sshCommand` cannot be read (e.g. a broken git config).
  - `GIT_SSH_COMMAND` or `core.sshCommand` cannot be parsed unambiguously. Allowed is one program (in quotes or with `~/` if needed), followed by options. Not allowed are, for example, variable assignments (`FOO=bar ssh`), wrappers (`env`, `exec`, `sudo`), expansions in the program name (`$VAR`, backticks) and shell operators (`;`, `|`, `&&`, `>`). The program must understand `-o` options like OpenSSH.

### SSH requirements (`protocol: ssh` or existing SSH clones)

1. **Key loaded:** Your key must be loaded in the `ssh-agent`, or on macOS in the keychain, because the tool cannot ask for a passphrase. Example for macOS: `ssh-add --apple-use-keychain ~/.ssh/id_ed25519`; in `~/.ssh/config`, `AddKeysToAgent yes` and `UseKeychain yes` help. On Linux: `ssh-add ~/.ssh/id_ed25519`.
2. **Confirm the host key beforehand:** Connect once outside the tool, e.g. `ssh -T git@github.com`, and confirm the host key. Compare the fingerprint shown with a trusted source, such as the fingerprints published by the provider or, for your own servers, the information from your server administrator. Do **not** turn off host key checking (`StrictHostKeyChecking no`), otherwise the connection is not protected against man-in-the-middle attacks.

Typical messages when something is missing:

| Message from git/ssh | Cause |
|---|---|
| `Host key verification failed.` | Host key not confirmed yet (or changed). See item 2. |
| `Permission denied (publickey).` | No matching key loaded in the agent, or the key is not registered with the provider. See item 1. |
| `fatal: Could not read from remote repository.` | Result of the two errors above, or missing permissions for the repo. |
| `fatal: could not read Username` / `terminal prompts disabled` | With HTTPS the token is missing (environment variable not set or token without permissions). |

The tool's error message gives only the git subcommand and the exit code, e.g. `git fetch failed (exit code 128)`. The tool shows the text from git only on explicit request (details), because even with credentials in URLs masked it is not guaranteed to be free of secrets.

## Tokens

Tokens are never in the config, only in environment variables. In `token_env` the config contains only the name of the variable:

```sh
export GITHUB_TOKEN=ghp_...
export GITLAB_TOKEN=glpat-...
```

For every provider whose variable is not set, the tool reports an error on startup.

### Required permissions

The tool reads the list of available repos through the API. With `protocol: https` it also uses the token for cloning, with `protocol: ssh` your SSH key. Updating uses the token for clones with an HTTPS `origin` and your SSH key for clones with an SSH `origin`. If you only use SSH, the token is only needed for the API.

#### GitHub

**Fine-grained personal access token** (recommended):

| Setting | Value |
|---|---|
| Resource owner | Your account or the organisation whose repos should be loaded. Each organisation needs its own token, and the organisation must allow fine-grained tokens. |
| Repository access | "All repositories" or the repos you want |
| Repository permissions → Metadata | Read-only (set automatically) |
| Repository permissions → Contents | Read-only, **only with `protocol: https` or existing HTTPS clones** |

**Classic personal access token**:

| Scope | When |
|---|---|
| `repo` | For private repositories (listing, and cloning over HTTPS). For public repos only, `public_repo` is enough. |
| `read:org` | If `orgs` is set or repos of organisations should be loaded. |

If an organisation uses SAML SSO, the token must also be authorised for this organisation ("Configure SSO" next to the token).

If the tool reports "Not found" (HTTP 404) for an organisation from `orgs`, it does not exist or the token has no access to it (GitHub also answers with 404 when access is missing). "Access denied" (HTTP 403) means that permissions or the SSO authorisation are missing.

#### GitLab

Personal access token (the same for gitlab.com and your own servers):

| Scope | When |
|---|---|
| `read_api` | Always, for the list of projects and groups |
| `read_repository` | Only with `protocol: https` or existing HTTPS clones, for cloning and updating |

Write permissions (`api`, `write_repository`) are not needed.

Without `groups` the tool loads all projects you are a member of (`membership=true`). With `groups` it loads the projects of the groups including their subgroups (not projects that are only shared with the group); give nested groups with their path, e.g. `groups: [company/team-a]`. If the tool reports "Not found" (HTTP 404) for a group, it does not exist or you have no access. "Authentication failed" (HTTP 401) means that the token is invalid or has expired, "Access denied" (HTTP 403) that it lacks permissions.

## License

[PolyForm Internal Use License 1.0.0](LICENSE.md) with an additional permission for personal use. In short:

- You may use checkout-cli for free, privately and within your company.
- You may modify it for your own use.
- You may not distribute it, neither the original nor a modified version, whether paid or free of charge.

Only the text in [LICENSE.md](LICENSE.md) is binding. This is a source-available project, not open source.
