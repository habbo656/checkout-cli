package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrSSHSetup meldet, dass der ssh-Aufruf nicht mit BatchMode abgesichert
// werden kann. Der Befehl wird dann nicht gestartet (fail-closed).
var ErrSSHSetup = errors.New("ssh-Aufruf lässt sich nicht mit BatchMode absichern")

const batchModeOpt = "-o BatchMode=yes"

// sshCommand ermittelt den ssh-Aufruf für GIT_SSH_COMMAND, in dem
// `-o BatchMode=yes` direkt hinter dem ssh-Programm steht. Bei OpenSSH gewinnt
// der erste Wert einer Option, deshalb muss unsere Option vor allen
// Nutzeroptionen stehen (auch vor einem `-o BatchMode=no`).
//
// Basis ist, in dieser Reihenfolge, GIT_SSH_COMMAND aus der Umgebung,
// `core.sshCommand` aus der git-Config, sonst `ssh`. Ist nichts davon gesetzt,
// aber GIT_SSH, oder lässt sich die Basis nicht eindeutig auswerten, oder
// scheitert das Lesen von core.sshCommand, ist das ein Fehler (ErrSSHSetup).
// Ein Abbruch des Kontexts während des Lesens wird als Kontextfehler gemeldet.
func sshCommand(ctx context.Context, git, dir string, env []string) (string, error) {
	base := lookupEnv(env, "GIT_SSH_COMMAND")
	if base == "" {
		res, err := execute(ctx, git, dir, "config", []string{"config", "--get", "core.sshCommand"}, env)
		var ee *ExitError
		switch {
		case err == nil:
			base = strings.TrimSpace(res.Stdout)
		case errors.As(err, &ee) && ee.ExitCode == 1:
			// core.sshCommand ist nicht gesetzt.
		case ctx.Err() != nil:
			// Abbruch (Context) ist kein SSH-Fehler.
			return "", ctx.Err()
		default:
			return "", fmt.Errorf("%w: core.sshCommand konnte nicht gelesen werden", ErrSSHSetup)
		}
	}
	if base == "" {
		if lookupEnv(env, "GIT_SSH") != "" {
			return "", fmt.Errorf("%w: GIT_SSH wird nicht unterstützt, bitte stattdessen GIT_SSH_COMMAND verwenden", ErrSSHSetup)
		}
		return "ssh " + batchModeOpt, nil
	}
	cmdline, err := withBatchMode(base)
	if err != nil {
		return "", fmt.Errorf("%w: GIT_SSH_COMMAND bzw. core.sshCommand ist nicht eindeutig auswertbar, bitte ein einfaches Programm mit Optionen angeben (z. B. ssh -i ~/.ssh/schluessel)", ErrSSHSetup)
	}
	return cmdline, nil
}

// wrapperWords sind Wörter, nach denen eine Option nicht an ssh, sondern an
// das Wort selbst gehen würde.
var wrapperWords = map[string]bool{
	"exec": true, "env": true, "command": true, "builtin": true, "time": true,
	"nohup": true, "nice": true, "sudo": true, "if": true, "while": true,
	"until": true, "for": true, "case": true, "function": true, "!": true,
}

// withBatchMode fügt `-o BatchMode=yes` direkt hinter dem ersten Shell-Wort von
// cmdline ein. git führt cmdline per `sh -c` aus; das erste Wort ist das
// Programm. Ist das nicht eindeutig (Anführungszeichen ohne Ende,
// Expansionen im ersten Wort, Variablenzuweisung, Operatoren, Wrapper wie `env` oder `exec`),
// ist das ein Fehler.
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

// checkNoOperators lehnt Shell-Operatoren (`; & | < > ( )`, Zeilenumbruch)
// außerhalb von Anführungszeichen ab, weil sich der Aufruf dann auf mehrere
// Befehle verteilen könnte.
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

var errAmbiguous = errors.New("nicht eindeutig")
