# Configuration

The configuration is a YAML file. There are two levels, which are merged.

| Level | Path | Purpose |
|---|---|---|
| Root config | `$XDG_CONFIG_HOME/checkout-cli/config.yaml`, or `~/.config/checkout-cli/config.yaml` if `$XDG_CONFIG_HOME` is not set | Shared settings, e.g. all providers |
| Local config | `.checkout-cli/config.yaml` in the directory the tool is started in | Differences for this directory |

This way different directories can have different configurations.

## First start

If there is neither a root config nor a local config, the tool creates an example config as the root config. It prints the path and exits. Edit the file, set the token environment variables and start the tool again.

## Structure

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

## Fields

| Field | Required | Description |
|---|---|---|
| `providers[].name` | yes | Unique name of the provider, 1–40 characters: letters, digits, `-` and `_` (no token prefix such as `ghp_`). The config rejects other names ("provider #N: name must be 1–40 characters: letters, digits, - and _"). The name appears in messages, in the views and in the repo list. |
| `providers[].type` | yes | `github` or `gitlab`. |
| `providers[].base_url` | yes | Address of the server (web URL), without an API path for both providers: GitHub `https://github.com`, for GitHub Enterprise Cloud with data residency `https://<name>.ghe.com`, or for GitHub Enterprise Server e.g. `https://github.example.com`; GitLab `https://gitlab.com` or your own server. A trailing `/` is removed. |
| `providers[].token_env` | yes | Name of the environment variable that holds the personal access token. |
| `providers[].protocol` | yes | Protocol for new clones: `ssh` or `https`. Existing clones keep the protocol of their `origin`. |
| `providers[].orgs` | no | GitHub only: only repos of these organisations are loaded. |
| `providers[].groups` | no | GitLab only: only projects of these groups are loaded. |

Unknown fields are errors, so that typos are noticed. All errors are reported together. Only YAML syntax errors stop the tool immediately. A file may contain only one YAML document (no `---`), and each `name` may appear only once per file.

All text fields and list entries must be YAML text. Numbers, `true`/`false` and tagged values such as `!!binary` are reported as type errors. Put such values in quotes. A duplicate `name` is reported, and the second entry is still checked completely.

**YAML anchors and aliases:** Aliases for values work (e.g. `base_url: &url https://github.com` and later `base_url: *url`, likewise for lists and whole provider entries). The YAML merge key `<<` is deliberately **not** supported and is rejected with the message "YAML merge key << is not supported". To share values, use aliases for single fields instead.

`orgs` for GitLab providers and `groups` for GitHub providers are an error, even as an empty list (`[]`).

Error messages do not repeat values from the config, so that tokens entered by mistake never show up anywhere. Instead they name the field, the line and the allowed values. This also applies to unknown field names (only the line is given) and to `token_env` (the message does not give the name of the variable). The only exception is the provider name. It must be harmless (at most 40 characters, only letters, digits, `_` and `-`, no token prefix such as `ghp_` or `github_pat_`), otherwise the config rejects it; the message then gives the position of the provider, e.g. `provider #2`. That is why the name can safely appear in messages and in the repo list. `token_env` must be the name of an environment variable (no token prefix), and `base_url` must not contain credentials (`user:password@`).

### `base_url`

`base_url` is the address at which you reach the server in your browser. The tool derives the API address from it. You must **not** give an API path such as `/api/v3` or `/api/v4`, otherwise the configuration is rejected with an error.

| Provider | `base_url` | API address (derived) |
|---|---|---|
| GitHub | `https://github.com` | `https://api.github.com` |
| GitHub Enterprise Cloud with data residency | `https://<name>.ghe.com` | `https://api.<name>.ghe.com` |
| GitHub Enterprise Server | `https://github.example.com` | `https://github.example.com/api/v3` |
| GitLab | `https://gitlab.com` or your own server | `<base_url>/api/v4` |

**Always use an `https://` address for real tokens.** With `http://` the tool sends the token unencrypted over the network. The tool also does not follow HTTP redirects of the API (a redirect is reported as an error), so that the token never goes to another server; an `http://` server that redirects to `https://` must therefore be configured with `https://` directly.

`https://api.github.com` is not allowed as `base_url` (not for other providers either); use `https://github.com`. A trailing `/` is removed. Paths without an `api` segment, e.g. GitLab at `https://example.com/gitlab`, are allowed, but not for `https://github.com` and `https://<name>.ghe.com`.

For GitHub Enterprise Cloud with data residency, `base_url` has the form `https://<name>.ghe.com`, with exactly one subdomain. The tool rejects:

- `https://ghe.com` itself and addresses with more than one subdomain, including the API address `https://api.<name>.ghe.com`
- an address with a path
- an address with a port other than 443

## Start directory

The repos live in the directory the tool is started in (also with `--config`). The field `target_dir` no longer exists. If it is still in a config, the tool reports "target_dir is no longer supported; repos live in the start directory". In that case remove it from the file.

## Merging the root config and the local config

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

## Repo list (`repos:`)

Which repos belong to a start directory is stored in the `repos:` section of the local config (`<start directory>/.checkout-cli/config.yaml`). The tool normally maintains this section ("Manage repo list"); you do not have to write it by hand. When saving, the tool replaces only this section; the rest of the file and its comments are preserved. If the file or directory is missing, it is created. If the local config is a symlink, e.g. into a dotfiles repo, the link is kept and the file it points to is updated. If that file does not exist, saving reports an error and creates nothing.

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

## `--config`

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
