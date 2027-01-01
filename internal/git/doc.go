// Package git wraps calls to the local git CLI.
//
// # Non-interactive execution
//
// Runner.Run starts git so that it never asks for input and its output is
// stable. This follows fixed rules that callers cannot change:
//
//   - Environment: GIT_TERMINAL_PROMPT=0, GIT_PAGER=cat, LC_ALL=C, GIT_ASKPASS=
//     (empty, which also turns off core.askPass and the fallback to
//     SSH_ASKPASS) and SSH_ASKPASS_REQUIRE=never. SSH_ASKPASS, DISPLAY and
//     WAYLAND_DISPLAY are removed from the environment of the child process.
//     These names are "protected variables". Values inherited from the
//     program's environment are silently removed or overwritten. If Runner.Env
//     or Command.Env sets a protected variable explicitly, that is an error
//     (ErrProtectedEnv, which gives only the name); all other names are passed
//     on.
//   - Repo: Inherited variables that point git to another repo (GIT_DIR,
//     GIT_WORK_TREE, GIT_INDEX_FILE etc.) are removed. Command.Dir is what
//     counts.
//   - Credential helpers: Every call is prefixed with `-c credential.helper=`.
//     This clears the list of helpers from the system, user and repo config
//     (e.g. osxkeychain, Git Credential Manager), so no credentials stored on
//     the system are used.
//   - SSH: If Command.Subcommand is clone, fetch, pull, push, ls-remote, remote
//     or submodule, GIT_SSH_COMMAND is set so that `-o BatchMode=yes` comes
//     directly after the ssh program and before all user options. In OpenSSH
//     the first value of an option wins, so a `-o BatchMode=no` from the user
//     has no effect. The base is, in this order, GIT_SSH_COMMAND from the
//     environment (Runner.Env/Command.Env or the program's environment),
//     `core.sshCommand` from the git config, otherwise `ssh`; ~/.ssh/config
//     stays in effect. Callers that need their own ssh call set it through
//     GIT_SSH_COMMAND in Command.Env or Runner.Env (not through `-c
//     core.sshCommand=`, which could not override GIT_SSH_COMMAND). For error
//     cases see "SSH: fail closed".
//   - Transport: Command.Transport can be TransportHTTPS. Then ssh is not
//     secured (a GIT_SSH that is set does no harm either), and all protocols
//     except https are forbidden for the call. What enforces this is
//     GIT_ALLOW_PROTOCOL=https: according to the git documentation, the
//     variable takes precedence over all protocol.*.allow settings (including
//     `protocol.ssh.allow=always` in the user config or in GlobalArgs), and it
//     overwrites an inherited value. In addition, `-c protocol.allow=never -c
//     protocol.https.allow=always` follows GlobalArgs. This way
//     `url.<new>.insteadOf`, for example, cannot start ssh, and plain-text http
//     is ruled out too. GIT_ALLOW_PROTOCOL is a protected variable: setting it
//     explicitly in Runner.Env/Command.Env is always an error
//     (ErrProtectedEnv). An inherited value stays unchanged for
//     TransportUnknown, TransportSSH and subcommands without a remote. With
//     TransportUnknown (the default) and TransportSSH, ssh is secured,
//     including "SSH: fail closed". When cloning (provider.CloneRepo), the
//     transport comes from the provider's configured `protocol` (`https` or
//     `ssh`); when updating (FetchRepo, PullRepo), it comes from the URL git
//     uses for the remote: `origin` for a fetch, the remote of the current
//     branch for a pull.
//   - Process: git runs in its own session without a controlling terminal. On
//     an abort the process group gets SIGTERM and, after a short grace period,
//     SIGKILL; once git has ended, remaining helper processes are killed. The
//     group is only signalled as long as git has not been reaped (see
//     runProcess), so that a reused group ID of an unrelated process is never
//     hit.
//
// # SSH: fail closed
//
// If BatchMode cannot be set reliably, the command is not started and Run
// returns ErrSSHSetup (only for subcommands with a remote and not for
// TransportHTTPS). If the context is cancelled in the meantime, the error
// remains a context error (errors.Is(err, context.Canceled) or
// DeadlineExceeded):
//
//   - Only GIT_SSH is set (neither GIT_SSH_COMMAND nor core.sshCommand).
//     GIT_SSH is not supported; use GIT_SSH_COMMAND instead.
//   - core.sshCommand cannot be read (an error other than "not set").
//   - The first shell word of the base cannot be determined unambiguously:
//     quotes without an end, expansions such as `$VAR` or backticks, a variable
//     assignment such as `FOO=bar ssh`, wrappers such as `env`, `exec`, `sudo`,
//     or shell operators such as `;`, `|`, `&&`, `>`. Valid is a program
//     (possibly quoted or with `~/`) followed by options. It must understand
//     `-o` options the way OpenSSH does.
//
// # Commands
//
// A call consists of `git [GlobalArgs] Subcommand Args` (Command). The
// subcommand is given explicitly in Command.Subcommand and must match the
// pattern `^[a-z][a-z-]*$`. It is not guessed from the arguments. Only this
// field appears in error messages and decides whether ssh is secured. Global
// options with a value (`--git-dir <value>`, `-C <path>`, `-c k=v`) belong in
// GlobalArgs and never show up in messages.
//
// # Token for HTTPS
//
// Runner.Clone, Runner.Fetch and Runner.Pull pass on the token for HTTPS
// without storing it and without writing it into arguments (Credential). To do
// so, they append their own helper after the cleared helper entry and supply
// the token through a freely named variable in Command.Env. The helper applies
// only to the scheme and host of the provider's `base_url`
// (`credential.<scheme>://<host>.helper`). The principle:
//
//	Command{
//		GlobalArgs: []string{
//			"-c", `credential.helper=!f() { echo username=x-access-token; echo "password=$CHECKOUT_CLI_TOKEN"; }; f`,
//		},
//		Subcommand: "fetch",
//		Env:        []string{"CHECKOUT_CLI_TOKEN=" + token},
//	}
//
// Git evaluates `-c` entries in the order of the arguments. The empty entry at
// the front therefore applies first and our own helper after it. GIT_ASKPASS is
// not available for this: it is protected and stays empty.
//
// # Error messages
//
// Errors name at most the subcommand and the exit code, never arguments, the
// environment or git's output (see ExitError.Details).
package git
