# Error messages never repeat config values or git output

A user may paste a token into the wrong config field, and git may print secrets. Error messages therefore name only the field, line and allowed values, or the git subcommand and exit code. The one exception is a provider name, which must be harmless by validation. Output from git is shown only when the user asks for the details.

## Consequences

Messages are less specific than they could be. Adding the offending value to "improve" a message would break this rule.
