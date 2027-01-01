package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrSSHSetup reports that the ssh call cannot be secured with BatchMode. The
// command is then not started (fail closed).
var ErrSSHSetup = errors.New("the ssh call cannot be secured with BatchMode")

const batchModeOpt = "-o BatchMode=yes"

// sshCommand determines the ssh call for GIT_SSH_COMMAND, in which `-o
// BatchMode=yes` comes directly after the ssh program. In OpenSSH the first
// value of an option wins, so our option must come before all user options
// (including a `-o BatchMode=no`).
//
// The base is, in this order, GIT_SSH_COMMAND from the environment,
// `core.sshCommand` from the git config, otherwise `ssh`. If none of these is
// set but GIT_SSH is, or if the base cannot be parsed unambiguously, or if
// reading core.sshCommand fails, that is an error (ErrSSHSetup). If the context
// is cancelled while reading, that is reported as a context error.
func sshCommand(ctx context.Context, git, dir string, env []string) (string, error) {
	base := lookupEnv(env, "GIT_SSH_COMMAND")
	if base == "" {
		res, err := execute(ctx, git, dir, "config", "", []string{"config", "--get", "core.sshCommand"}, env)
		var ee *ExitError
		switch {
		case err == nil:
			base = strings.TrimSpace(res.Stdout)
		case errors.As(err, &ee) && ee.ExitCode == 1:
			// core.sshCommand is not set.
		case ctx.Err() != nil:
			// An abort (context) is not an SSH error.
			return "", ctx.Err()
		default:
			return "", fmt.Errorf("%w: core.sshCommand could not be read", ErrSSHSetup)
		}
	}
	if base == "" {
		if lookupEnv(env, "GIT_SSH") != "" {
			return "", fmt.Errorf("%w: GIT_SSH is not supported, please use GIT_SSH_COMMAND instead", ErrSSHSetup)
		}
		return "ssh " + batchModeOpt, nil
	}
	cmdline, err := withBatchMode(base)
	if err != nil {
		return "", fmt.Errorf("%w: GIT_SSH_COMMAND or core.sshCommand cannot be parsed unambiguously, please use a plain program with options (e.g. ssh -i ~/.ssh/key)", ErrSSHSetup)
	}
	return cmdline, nil
}

// wrapperWords are words after which an option would go to the word itself
// instead of ssh.
var wrapperWords = map[string]bool{
	"exec": true, "env": true, "command": true, "builtin": true, "time": true,
	"nohup": true, "nice": true, "sudo": true, "if": true, "while": true,
	"until": true, "for": true, "case": true, "function": true, "!": true,
}

// withBatchMode inserts `-o BatchMode=yes` directly after the first shell word
// of cmdline. git runs cmdline through `sh -c`; the first word is the program.
// If that is ambiguous (quotes without an end, expansions in the first word, a
// variable assignment, operators, wrappers such as `env` or `exec`), that is an
// error.
func withBatchMode(cmdline string) (string, error) {
	i := 0
	for i < len(cmdline) && (cmdline[i] == ' ' || cmdline[i] == '\t') {
		i++
	}
	start := i
	var literal strings.Builder
loop:
	for i < len(cmdline) {
		c := cmdline[i]
		switch c {
		case ' ', '\t':
			break loop
		case '\'':
			j := strings.IndexByte(cmdline[i+1:], '\'')
			if j < 0 {
				return "", errAmbiguous
			}
			literal.WriteString(cmdline[i+1 : i+1+j])
			i += j + 2
		case '"':
			j := i + 1
			for j < len(cmdline) && cmdline[j] != '"' {
				if strings.IndexByte("\\$`", cmdline[j]) >= 0 {
					return "", errAmbiguous
				}
				j++
			}
			if j >= len(cmdline) {
				return "", errAmbiguous
			}
			literal.WriteString(cmdline[i+1 : j])
			i = j + 1
		case '~':
			if i != start {
				return "", errAmbiguous
			}
			literal.WriteByte(c)
			i++
		default:
			if strings.IndexByte("\\$`;&|<>(){}*?[]!#=\n\r", c) >= 0 {
				return "", errAmbiguous
			}
			literal.WriteByte(c)
			i++
		}
	}
	if literal.Len() == 0 || wrapperWords[literal.String()] {
		return "", errAmbiguous
	}
	if err := checkNoOperators(cmdline[i:]); err != nil {
		return "", err
	}
	return cmdline[:i] + " " + batchModeOpt + cmdline[i:], nil
}

// checkNoOperators rejects shell operators (`; & | < > ( )`, line break)
// outside of quotes, because the call could then be split into several
// commands.
func checkNoOperators(s string) error {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			i++
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return errAmbiguous
			}
			i += j + 1
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
			if i >= len(s) {
				return errAmbiguous
			}
		case ';', '&', '|', '<', '>', '(', ')', '\n', '\r':
			return errAmbiguous
		}
	}
	return nil
}

var errAmbiguous = errors.New("ambiguous")
