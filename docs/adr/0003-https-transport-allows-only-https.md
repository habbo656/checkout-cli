# HTTPS transport allows only HTTPS

When git runs with the HTTPS transport, every other protocol is forbidden, including plain `http`. Without this, a `url.<base>.insteadOf` rule in the user's git config could silently start ssh, bypassing the checks from ADR-0001, or send a token in clear text.

## Consequences

- A GitLab server that only offers `http` can be listed, but not cloned with `protocol: https`.
- The transport must match the URL git actually uses. A clone uses the provider's `protocol`. A fetch uses the URL of the existing `origin` after `insteadOf`, and a pull that of the remote the current branch follows (usually also `origin`), so clones made with the other protocol keep working and `origin` is not rewritten. If that URL is neither https nor ssh (for example plain `http`), the provider's `protocol` decides.
