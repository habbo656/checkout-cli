# Pass the token per call and ignore system credential helpers

Tokens come only from environment variables. For HTTPS, the token is handed to git for a single call through our own credential helper, limited to the host in the provider's `base_url`. It never appears in arguments, in the config or in `.git/config`. The system's credential helpers are cleared for every call, so the tool does not use stored credentials the user has not configured for it.

## Consequences

HTTPS access that works in the user's shell through a keychain does not work here without a token in the environment.
