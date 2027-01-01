package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// waitDelay limits how long to wait after an abort for the output pipes to be
// closed (in case a child process still keeps them open).
const waitDelay = 2 * time.Second

// forcedEnv makes the execution non-interactive and the output independent of
// the user's locale. These variables are always set last; setting one of them
// in Runner.Env or Command.Env is an error (see the package documentation).
var forcedEnv = []string{
	"GIT_TERMINAL_PROMPT=0",     // never ask for credentials in the terminal
	"GIT_PAGER=cat",             // no pager
	"LC_ALL=C",                  // stable, English output
	"GIT_ASKPASS=",              // empty: no askpass, not even core.askPass/SSH_ASKPASS
	"SSH_ASKPASS_REQUIRE=never", // ssh never uses an askpass program
}

// strippedEnv are variables that are not passed on to git: without them no
// askpass dialog can be opened.
var strippedEnv = []string{"SSH_ASKPASS", "DISPLAY", "WAYLAND_DISPLAY"}

// protectedEnv are the names from forcedEnv and strippedEnv.
var protectedEnv = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range forcedEnv {
		m[envName(e)] = true
	}
	for _, n := range strippedEnv {
		m[n] = true
	}
	return m
}()

// allowProtocolEnv restricts the allowed transport protocols and, according to
// the git documentation, takes precedence over all protocol.*.allow settings.
// Setting the variable explicitly (Runner.Env/Command.Env) is always an error.
// An inherited value stays unchanged for TransportUnknown/TransportSSH and is
// replaced with "https" for TransportHTTPS.
const allowProtocolEnv = "GIT_ALLOW_PROTOCOL"

// networkCommands are the subcommands that can contact a remote and therefore
// start ssh (`remote` because of `remote update` and `remote set-head --auto`).
var networkCommands = map[string]bool{
	"clone": true, "fetch": true, "pull": true, "push": true,
	"ls-remote": true, "remote": true, "submodule": true,
}

// Runner runs git commands. The zero value is usable and calls `git` from the
// PATH.
type Runner struct {
	// Path is the git executable (a name in the PATH or a path). Empty: "git".
	// In tests, set it to a file that does not exist to check "git is missing".
	Path string
	// Env are additional environment variables (`NAME=value`) for every call.
	// Setting protected variables (see the package documentation) is an error
	// (ErrProtectedEnv).
	Env []string
}

// New returns a Runner for `git` from the PATH.
func New() *Runner { return &Runner{Path: "git"} }

// Transport is the transfer protocol of a command with a remote.
type Transport int

const (
	// TransportUnknown is the default: it is not known whether ssh is needed.
	// For commands with a remote, ssh is secured with BatchMode as a precaution
	// (fail closed, see the package documentation).
	TransportUnknown Transport = iota
	// TransportSSH: the command uses ssh. Behaves like TransportUnknown.
	TransportSSH
	// TransportHTTPS: the command uses only https. Ssh is not secured (a
	// GIT_SSH that is set does no harm either); instead, all protocols except
	// https are forbidden for this call, so that `url.<new>.insteadOf`, for
	// example, cannot start ssh: enforced through GIT_ALLOW_PROTOCOL=https
	// (overwrites an inherited value and takes precedence over all
	// protocol.*.allow settings, including those from the user config or
	// GlobalArgs), and additionally through `-c protocol.allow=never -c
	// protocol.https.allow=always`. Http is deliberately ruled out too. Has no
	// effect on subcommands without a remote.
	TransportHTTPS
)

// httpsOnlyArgs forbid all protocols except https.
var httpsOnlyArgs = []string{"-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}

// Command describes a single git call: `git [GlobalArgs] Subcommand Args`.
type Command struct {
	// Dir is the working directory; empty means that of the program.
	Dir string
	// GlobalArgs are global git options before the subcommand, e.g. {"-c",
	// "key=value"}. They are prefixed with `-c credential.helper=` (see the
	// package documentation); the caller's own `-c credential.helper=...`
	// entries apply after it. Values that could be secrets do not belong here
	// but in Env.
	GlobalArgs []string
	// Subcommand is the git subcommand (required), e.g. "fetch". It must match
	// the pattern `^[a-z][a-z-]*$`. Only this field appears in error messages
	// and decides whether the command contacts a remote (and ssh is secured
	// with BatchMode).
	Subcommand string
	// Args are the arguments of the subcommand, e.g. {"--prune"}.
	Args []string
	// Stdin is the standard input; empty means none.
	Stdin string
	// Transport is the protocol for commands with a remote (optional, default
	// TransportUnknown). Callers that know the command uses https set
	// TransportHTTPS; when cloning (provider.CloneRepo), the value is derived
	// from the provider's configured `protocol`, when updating (FetchRepo,
	// PullRepo), from the URL of the remote that is contacted.
	Transport Transport
	// Env are additional environment variables (`NAME=value`) for this call
	// only, e.g. the token for our own credential helper for HTTPS. They
	// override the program's environment and Runner.Env and never appear in
	// error messages. Setting protected variables (see the package
	// documentation) is an error (ErrProtectedEnv).
	Env []string
}

// Result is the output of a finished git call.
type Result struct {
	// Stdout is the unchanged standard output.
	Stdout string
	// Stderr is the error output with URL credentials removed
	// (`https://user:pass@host` becomes `https://***@host`). Masked, but not
	// guaranteed to be free of secrets; see ExitError.Details.
	Stderr string
	// ExitCode is the exit code (0 on success, -1 without a regular exit, e.g.
	// after an abort or a signal).
	ExitCode int
}

// ErrProtectedEnv reports that Runner.Env or Command.Env sets a protected
// variable. The message gives the name of the variable, never its value.
// Inherited values of protected variables from the program's environment, by
// contrast, are silently removed or overwritten.
var ErrProtectedEnv = errors.New("protected environment variable must not be set")

// ErrInvalidCommand reports a missing or invalid subcommand.
var ErrInvalidCommand = errors.New("invalid git subcommand")

var subcommandRe = regexp.MustCompile(`^[a-z][a-z-]*$`)

// Run runs git with the context ctx and waits for it to end. If ctx is
// cancelled, git and its helper processes are ended; once git has ended,
// remaining helper processes are ended as well (see runProcess).
//
// Errors:
//   - ErrInvalidCommand: Subcommand is missing or has an invalid form.
//   - ErrProtectedEnv: Runner.Env/Command.Env sets a protected variable.
//   - *NotFoundError (errors.Is(err, ErrNotFound)): git cannot be found.
//   - ErrSSHSetup: for commands with a remote, ssh cannot be secured with
//     BatchMode (see the package documentation).
//   - *ExitError: git ended with an exit code != 0. Result is filled in then.
//   - Abort: the error wraps ctx.Err(), so errors.Is(err, context.Canceled) or
//     context.DeadlineExceeded.
//   - Other start errors (e.g. the working directory is missing) wrap the
//     cause.
//
// Error messages name at most the subcommand and the exit code.
func (r *Runner) Run(ctx context.Context, c Command) (Result, error) {
	if !subcommandRe.MatchString(c.Subcommand) {
		return Result{ExitCode: -1}, ErrInvalidCommand
	}
	if c.Transport < TransportUnknown || c.Transport > TransportHTTPS {
		return Result{ExitCode: -1}, ErrInvalidCommand
	}
	for _, src := range [][]string{r.Env, c.Env} {
		for _, e := range src {
			if name := envName(e); protectedEnv[name] || name == allowProtocolEnv {
				return Result{ExitCode: -1}, fmt.Errorf("%w: %s", ErrProtectedEnv, name)
			}
		}
	}

	path := r.Path
	if path == "" {
		path = "git"
	}
	resolved, err := exec.LookPath(path)
	if err != nil {
		return Result{ExitCode: -1}, &NotFoundError{Path: path, Err: err}
	}

	env := append(mergeEnv(inheritedEnv(), r.Env, c.Env), forcedEnv...)
	httpsOnly := false
	if networkCommands[c.Subcommand] {
		if c.Transport == TransportHTTPS {
			httpsOnly = true
		} else {
			ssh, err := sshCommand(ctx, resolved, c.Dir, env)
			if ctxErr := ctx.Err(); ctxErr != nil && err != nil {
				// An abort is not an SSH error and is reported unchanged.
				return Result{ExitCode: -1}, fmt.Errorf("%s aborted: %w", commandName(c.Subcommand), ctxErr)
			}
			if err != nil {
				return Result{ExitCode: -1}, fmt.Errorf("%s: %w", commandName(c.Subcommand), err)
			}
			env = append(env, "GIT_SSH_COMMAND="+ssh)
		}
	}

	// The empty entry comes before all of the caller's arguments, so that the
	// caller's own helpers apply after it.
	args := append([]string{"-c", "credential.helper="}, c.GlobalArgs...)
	if httpsOnly {
		// After GlobalArgs, so that they cannot be weakened.
		args = append(args, httpsOnlyArgs...)
		// This is what enforces it: GIT_ALLOW_PROTOCOL beats every
		// protocol.*.allow config (including those from the user config or
		// GlobalArgs) and an inherited value.
		env = append(env, allowProtocolEnv+"=https")
	}
	args = append(args, c.Subcommand)
	args = append(args, c.Args...)
	return execute(ctx, resolved, c.Dir, c.Subcommand, c.Stdin, args, env)
}

// execute starts git with the final arguments and the final environment. sub is
// the subcommand for error messages.
func execute(ctx context.Context, path, dir, sub, stdin string, args, env []string) (Result, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = waitDelay

	err := runProcess(ctx, cmd)
	res := Result{Stdout: stdout.String(), Stderr: maskCredentials(stderr.String())}
	if err == nil {
		return res, nil
	}
	res.ExitCode = -1

	if ctxErr := ctx.Err(); ctxErr != nil {
		return res, fmt.Errorf("%s aborted: %w", commandName(sub), ctxErr)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, &ExitError{Subcommand: sub, ExitCode: res.ExitCode, stderr: res.Stderr}
	}
	return res, fmt.Errorf("%s could not be run: %w", commandName(sub), err)
}

// repoEnv are variables that make git use a repo other than the one in the
// working directory (e.g. set when the tool is started from a git hook).
var repoEnv = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_COMMON_DIR": true,
	"GIT_INDEX_FILE": true, "GIT_OBJECT_DIRECTORY": true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_NAMESPACE": true, "GIT_PREFIX": true,
}

// inheritedEnv is the program's environment without repoEnv: Command.Dir alone
// determines which repo is meant.
func inheritedEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(e string) bool { return repoEnv[envName(e)] })
}

// mergeEnv puts the environment together; entries named later win (for
// duplicate names os/exec uses the last one). Protected variables are removed
// from all sources.
func mergeEnv(sources ...[]string) []string {
	var env []string
	for _, src := range sources {
		for _, e := range src {
			if !protectedEnv[envName(e)] {
				env = append(env, e)
			}
		}
	}
	return env
}

func envName(entry string) string {
	name, _, _ := strings.Cut(entry, "=")
	return name
}

// lookupEnv returns the value of name (the last entry wins) or "".
func lookupEnv(env []string, name string) string {
	val := ""
	for _, e := range env {
		if n, v, ok := strings.Cut(e, "="); ok && n == name {
			val = v
		}
	}
	return val
}
