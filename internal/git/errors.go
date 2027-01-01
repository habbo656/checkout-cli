package git

import (
	"errors"
	"fmt"
	"regexp"
)

// ErrNotFound is the sentinel for "git is not installed or cannot be found".
// Check it with errors.Is; *NotFoundError gives the details.
var ErrNotFound = errors.New("git not found")

// NotFoundError reports that the git executable was not found.
type NotFoundError struct {
	// Path is the name or path that was looked up (Runner.Path).
	Path string
	// Err is the cause from the lookup (e.g. exec.ErrNotFound).
	Err error
}

func (e *NotFoundError) Error() string {
	return "git was not found. Please install git and make sure it is in your PATH."
}

func (e *NotFoundError) Unwrap() error { return e.Err }

// Is makes errors.Is(err, ErrNotFound) match.
func (e *NotFoundError) Is(target error) bool { return target == ErrNotFound }

// ExitError reports a git call that ended with an exit code != 0.
//
// Error() names only the git subcommand and the exit code, e.g. "git fetch
// failed (exit code 128)". Neither arguments nor the environment nor git's
// output are part of the message. Details returns git's error text.
type ExitError struct {
	// Subcommand is the git subcommand, e.g. "fetch" ("" if unknown).
	Subcommand string
	// ExitCode is the exit code; -1 if git was ended by a signal.
	ExitCode int

	stderr string
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("%s failed (exit code %d)", commandName(e.Subcommand), e.ExitCode)
}

// Details returns git's error output (stderr), with URL credentials
// (`https://user:pass@host`) masked.
//
// The text is masked, but not guaranteed to be free of secrets: git can print
// arguments, paths, names or other values that look like a secret, or are one,
// without being part of a URL. It may therefore only be shown when the user
// explicitly asks for it (in the TUI with the key `d`, "error text") and must
// never be logged automatically or built into messages. When shown in the TUI,
// it must go through safeText (control characters).
func (e *ExitError) Details() string { return e.stderr }

func commandName(sub string) string {
	if sub == "" {
		return "git"
	}
	return "git " + sub
}

// userinfoRe finds the userinfo segment of a URL (`scheme://user:pass@`). It
// matches everything up to the last "@" before the first "/", "?", "#" or
// whitespace. That fully covers userinfo as defined in RFC 3986 (unreserved,
// pct-encoded, sub-delims `!$&'()*+,;=` and `:`), including an unescaped "@" in
// the password, and is deliberately generous with invalid characters that
// git/curl accept anyway.
var userinfoRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/?#\s]*@`)

// maskCredentials replaces userinfo in URLs (`https://user:pass@host`) with
// `***`, so that neither the user name nor the password/token stays visible.
func maskCredentials(s string) string {
	return userinfoRe.ReplaceAllString(s, "${1}***@")
}
