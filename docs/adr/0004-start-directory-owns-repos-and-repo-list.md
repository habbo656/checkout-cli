# The start directory owns the repositories and the repo list

Repositories always live directly in the directory the tool is started in, and the repo list is stored in that directory's local config, even when `--config` is used. This replaced a configurable `target_dir` in order to keep the tool simple. Each entry stores both clone URLs, so that checking out and updating works without calling a provider's API.

## Consequences

- `target_dir` is rejected with an explanation instead of being ignored.
- `repos:` is an error in the root config and in a `--config` file.
- Stored URLs can become outdated; they are refreshed when the repo list is saved.
