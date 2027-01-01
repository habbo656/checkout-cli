# checkout-cli

**A terminal tool that keeps all your GitHub and GitLab repositories checked out and up to date: choose them once, then clone or update them all with one key.**

```text
╔═════╤══════════════════════════ checkout-cli ════════════════════════════════╗
║ No. │ Menu item                                                              ║
╟─────┼────────────────────────────────────────────────────────────────────────╢
║ 1   │ Manage repo list                                                       ║
║ 2   │ Check out / update                                                     ║
║ 3   │ Manage branches                                                        ║
║ 4   │ Remove repository                                                      ║
║ 5   │ Quit                                                                   ║
╟─────┴────────────────────────────────────────────────────────────────────────╢
║ Start directory: /Users/me/projects                                          ║
╚══════════════════════════════════════════════════════════════════════════════╝
 ↑↓/jk move  Enter open  1–5 choose directly  q/Esc quit
```

## Who it is for

checkout-cli is for people who work with many repositories, perhaps spread over several GitHub and GitLab accounts or servers, and do not want to clone, update and clean them up one by one.

It does not commit, push or open pull requests. For the work inside a repository, keep using `git` or your usual tool.

> **Status:** in development. Until version 1.0.0, a new minor version may change how the tool or its config works.

## Features

- **All your repositories in one list.** Repositories from GitHub, GitHub Enterprise Cloud with data residency (`ghe.com`), GitHub Enterprise Server, gitlab.com and your own GitLab servers appear together. Search and filter them, and check the ones you want in this directory.
- **Clone and update in one go.** Missing repositories are cloned, existing ones updated, up to 8 at a time. An error in one does not stop the others, and each shows its result.
- **Keeps your local changes.** Uncommitted changes survive an update. If you let the tool switch to the default branch first, it asks for each repository with changes: skip, stash, stash and restore, or update only.
- **Clears out old branches.** Delete the merged local branches of a repository together. A branch is merged if its work is in the default branch on the remote, also through a squash or rebase merge. The default branch, the current branch and unmerged branches are kept, even if they are pushed.
- **Warns before work is lost.** Before it removes a repository from your disk, the tool lists uncommitted changes and unpushed commits that are not merged, and asks. It does not look for stashes or ignored files.
- **A set per directory.** Each directory has its own list of repositories and, if you like, its own settings.

## Installation

**You need** macOS or Linux and `git`.

### With Homebrew

```sh
brew install habbo656/tap/checkout-cli
```

The command is called `checkout`; `checkout --version` prints the version.

### Without Homebrew

Download the archive for your system from the [Releases page](https://github.com/habbo656/checkout-cli/releases), unpack it and move `checkout` to a directory in your `PATH`. The binaries are not notarized by Apple, so macOS may block one you downloaded with a browser; Homebrew avoids that.

### Updating

```sh
brew update
brew upgrade checkout-cli
```

The tool does not look for new versions itself. To hear about them, choose **Watch › Custom › Releases** on the [project page](https://github.com/habbo656/checkout-cli), or subscribe to the [release feed](https://github.com/habbo656/checkout-cli/releases.atom).

### Uninstalling

Run `brew uninstall checkout-cli`, or delete the `checkout` file if you installed it by hand. Your repositories stay. Delete what the tool stored if you no longer need it:

| Location | What it is |
|---|---|
| `~/.config/checkout-cli`, or `$XDG_CONFIG_HOME/checkout-cli` if that variable is set | Your providers |
| `.checkout-cli` in each directory you used the tool in | The list of repositories and settings for that directory |

## First steps

1. Run `checkout` in the directory your repositories belong in. The first time, it creates an example config, prints its path and exits.
2. Edit that file so that it contains only the providers you use:

   ```yaml
   providers:
     - name: github
       type: github                  # github | gitlab
       base_url: https://github.com
       token_env: GITHUB_TOKEN       # the variable that holds the token
       protocol: ssh                 # ssh | https, for cloning
   ```

3. Create a [token with read access](docs/configuration.md#required-permissions) and put it in that variable, for example in your shell profile:

   ```sh
   export GITHUB_TOKEN=github_pat_...
   ```

4. With `protocol: ssh`, your key must be loaded and the server's host key confirmed, because the tool cannot ask for either. See [SSH requirements](docs/configuration.md#ssh-requirements-protocol-ssh-or-existing-ssh-clones).
5. Run `checkout` again. Choose **Manage repo list**, check repositories with `Space` and save with `s`. Then go back with `Esc`, choose **Check out / update** and press `Enter`.

From then on, only the last part of step 5 is needed to bring everything up to date. The bottom line always shows the keys you can use.

## Documentation

- [Usage](docs/usage.md): every view, its keys, and what happens to your changes, conflicts and aborted runs.
- [Configuration](docs/configuration.md): all fields, settings per directory, SSH and HTTPS, and the permissions of the tokens.

## Security and privacy

- **Tokens stay out of files.** The config contains only the name of an environment variable. With HTTPS, `git` gets the token for the call and only for the provider's server; it is not written to `.git/config`.
- **Read access is enough.** The tool never pushes and never changes anything on GitHub or GitLab.
- **No account, no analytics.** The tool contacts only the servers of your providers and the remotes of your repositories.
- **Error messages do not repeat values from your config**, in case a token ended up there by mistake. Git's own error text, which might contain secrets, is shown only when you ask for it.

## Building from source

You need Go 1.27 or newer.

```sh
go build ./cmd/checkout
./checkout
```

More for developers: [AGENTS.md](AGENTS.md).

## Feedback

Found a bug or missing something? [Open an issue](https://github.com/habbo656/checkout-cli/issues). Pull requests from outside are not accepted, see [CONTRIBUTING.md](CONTRIBUTING.md). Report vulnerabilities [privately](SECURITY.md), not in an issue.

## License

checkout-cli is source-available under the [PolyForm Internal Use License 1.0.0](LICENSE.md), with an additional permission for personal use. In short (the license text is what counts):

- **Allowed:** using the tool for free, privately and at work, reading the source code, and changing it for your own or your company's internal use.
- **Not allowed:** passing on or selling the tool or its source code, changed or not. To share checkout-cli, link to this page.
