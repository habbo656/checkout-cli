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

// waitDelay begrenzt, wie lange nach einem Abbruch auf das Schließen der
// Ausgabe-Pipes gewartet wird (falls ein Kindprozess sie weiter offen hält).
const waitDelay = 2 * time.Second

// forcedEnv macht die Ausführung nicht-interaktiv und die Ausgabe unabhängig
// von der Nutzer-Locale. Diese Variablen werden immer zuletzt gesetzt; Werte
// aus Runner.Env und Command.Env werden verworfen (siehe Package-Doku).
var forcedEnv = []string{
	"GIT_TERMINAL_PROMPT=0",     // nie im Terminal nach Zugangsdaten fragen
	"GIT_PAGER=cat",             // kein Pager
	"LC_ALL=C",                  // stabile, englische Ausgabe
	"GIT_ASKPASS=",              // leer: kein Askpass, auch nicht core.askPass/SSH_ASKPASS
	"SSH_ASKPASS_REQUIRE=never", // ssh nutzt nie ein Askpass-Programm
}

// strippedEnv sind Variablen, die nicht an git weitergegeben werden: Ohne sie
// kann kein Askpass-Dialog geöffnet werden.
var strippedEnv = []string{"SSH_ASKPASS", "DISPLAY", "WAYLAND_DISPLAY"}

// protectedEnv sind die Namen aus forcedEnv und strippedEnv.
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

// allowProtocolEnv beschränkt die erlaubten Transportprotokolle und hat laut
// git-Doku Vorrang vor allen protocol.*.allow-Einstellungen. Ausdrücklich
// gesetzt (Runner.Env/Command.Env) ist die Variable immer ein Fehler. Ein
// geerbter Wert bleibt bei TransportUnknown/TransportSSH unverändert und wird
// bei TransportHTTPS durch "https" ersetzt.
const allowProtocolEnv = "GIT_ALLOW_PROTOCOL"

// networkCommands sind die Unterkommandos, die ein Remote ansprechen können
// und daher ssh starten (`remote` wegen `remote update` und
// `remote set-head --auto`).
var networkCommands = map[string]bool{
	"clone": true, "fetch": true, "pull": true, "push": true,
	"ls-remote": true, "remote": true, "submodule": true,
}

// Runner führt git-Befehle aus. Der Nullwert ist benutzbar und ruft `git` aus
// dem PATH auf.
type Runner struct {
	// Path ist die git-Programmdatei (Name im PATH oder Pfad). Leer: "git".
	// In Tests auf eine nicht vorhandene Datei setzen, um "git fehlt" zu prüfen.
	Path string
	// Env sind zusätzliche Umgebungsvariablen (`NAME=wert`) für jeden Aufruf.
	// Geschützte Variablen (siehe Package-Doku) werden verworfen.
	Env []string
}

// New liefert einen Runner für `git` aus dem PATH.
func New() *Runner { return &Runner{Path: "git"} }

// Transport bezeichnet das Übertragungsprotokoll eines Befehls mit Remote.
type Transport int

const (
	// TransportUnknown ist der Standard: Es ist nicht bekannt, ob ssh gebraucht
	// wird. Bei Befehlen mit Remote wird ssh vorsorglich mit BatchMode
	// abgesichert (fail-closed, siehe Package-Doku).
	TransportUnknown Transport = iota
	// TransportSSH: Der Befehl nutzt ssh. Verhalten wie TransportUnknown.
	TransportSSH
	// TransportHTTPS: Der Befehl nutzt ausschließlich https. Die
	// SSH-Absicherung entfällt (auch ein gesetztes GIT_SSH stört nicht);
	// stattdessen sind alle Protokolle außer https für diesen Aufruf
	// verboten, damit z. B. `url.<neu>.insteadOf` kein ssh starten kann:
	// verbindlich über GIT_ALLOW_PROTOCOL=https (überschreibt einen geerbten
	// Wert und hat Vorrang vor allen protocol.*.allow-Einstellungen, auch aus
	// Nutzer-Config oder GlobalArgs), zusätzlich über `-c protocol.allow=never
	// -c protocol.https.allow=always`. Auch http ist bewusst ausgeschlossen.
	// Ohne Wirkung bei Unterkommandos ohne Remote.
	TransportHTTPS
)

// httpsOnlyArgs verbieten alle Protokolle außer https.
var httpsOnlyArgs = []string{"-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}

// Command beschreibt einen einzelnen git-Aufruf: `git [GlobalArgs] Subcommand Args`.
type Command struct {
	// Dir ist das Arbeitsverzeichnis; leer bedeutet das des Programms.
	Dir string
	// GlobalArgs sind globale git-Optionen vor dem Unterkommando, z. B.
	// {"-c", "key=wert"}. Ihnen wird `-c credential.helper=` vorangestellt
	// (siehe Package-Doku); eigene `-c credential.helper=...`-Einträge gelten
	// danach. Werte, die Geheimnisse sein könnten, gehören nicht hierher,
	// sondern in Env.
	GlobalArgs []string
	// Subcommand ist das git-Unterkommando (Pflicht), z. B. "fetch". Es muss
	// dem Muster `^[a-z][a-z-]*$` entsprechen. Nur dieses Feld erscheint in
	// Fehlermeldungen und entscheidet, ob der Befehl ein Remote anspricht (und
	// ssh mit BatchMode abgesichert wird).
	Subcommand string
	// Args sind die Argumente des Unterkommandos, z. B. {"--prune"}.
	Args []string
	// Transport ist das Protokoll bei Befehlen mit Remote (optional, Standard
	// TransportUnknown). Wer weiß, dass der Befehl https nutzt, setzt
	// TransportHTTPS; beim Klonen (provider.CloneRepo) leitet sich der Wert aus
	// dem konfigurierten `protocol` des Providers ab, beim Aktualisieren
	// (FetchRepo, PullRepo) aus der URL des angesprochenen Remotes.
	Transport Transport
	// Env sind zusätzliche Umgebungsvariablen (`NAME=wert`) nur für diesen
	// Aufruf, z. B. der Token für einen eigenen Credential-Helper bei HTTPS.
	// Sie überschreiben die Programmumgebung und Runner.Env und erscheinen nie
	// in Fehlermeldungen. Geschützte Variablen (siehe Package-Doku) zu setzen
	// ist ein Fehler (ErrProtectedEnv).
	Env []string
}

// Result ist die Ausgabe eines beendeten git-Aufrufs.
type Result struct {
	// Stdout ist die unveränderte Standardausgabe.
	Stdout string
	// Stderr ist die Fehlerausgabe, bereinigt von URL-Zugangsdaten
	// (`https://user:pass@host` wird zu `https://***@host`). Maskiert, aber
	// nicht garantiert geheimnisfrei; siehe ExitError.Details.
	Stderr string
	// ExitCode ist der Exit-Code (0 bei Erfolg, -1 ohne regulären Exit,
	// z. B. bei Abbruch oder Signal).
	ExitCode int
}

// ErrProtectedEnv meldet, dass Runner.Env oder Command.Env eine geschützte
// Variable setzt. Die Meldung nennt den Namen der Variable, nie ihren Wert.
// Geerbte Werte geschützter Variablen aus der Programmumgebung werden dagegen
// still entfernt bzw. überschrieben.
var ErrProtectedEnv = errors.New("protected environment variable must not be set")

// ErrInvalidCommand meldet ein fehlendes oder ungültiges Unterkommando.
var ErrInvalidCommand = errors.New("invalid git subcommand")

var subcommandRe = regexp.MustCompile(`^[a-z][a-z-]*$`)

// Run führt git mit dem Kontext ctx aus und wartet auf das Ende. Wird ctx
// abgebrochen, werden git und seine Hilfsprozesse beendet; nach dem Ende von
// git werden übrig gebliebene Hilfsprozesse ebenfalls beendet (siehe
// runProcess).
//
// Fehler:
//   - ErrInvalidCommand: Subcommand fehlt oder hat eine ungültige Form.
//   - ErrProtectedEnv: Runner.Env/Command.Env setzt eine geschützte Variable.
//   - *NotFoundError (errors.Is(err, ErrNotFound)): git ist nicht auffindbar.
//   - ErrSSHSetup: bei Befehlen mit Remote lässt sich ssh nicht mit
//     BatchMode absichern (siehe Package-Doku).
//   - *ExitError: git endete mit Exit-Code != 0. Result ist dann gefüllt.
//   - Abbruch: der Fehler umhüllt ctx.Err(), also errors.Is(err,
//     context.Canceled) bzw. context.DeadlineExceeded.
//   - sonstige Startfehler (z. B. Arbeitsverzeichnis fehlt) umhüllen die Ursache.
//
// Fehlermeldungen nennen höchstens das Unterkommando und den Exit-Code.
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
				// Abbruch ist kein SSH-Fehler und wird unverändert gemeldet.
				return Result{ExitCode: -1}, fmt.Errorf("%s aborted: %w", commandName(c.Subcommand), ctxErr)
			}
			if err != nil {
				return Result{ExitCode: -1}, fmt.Errorf("%s: %w", commandName(c.Subcommand), err)
			}
			env = append(env, "GIT_SSH_COMMAND="+ssh)
		}
	}

	// Der leere Eintrag steht vor allen Aufrufer-Argumenten, damit deren
	// eigene Helper danach gelten.
	args := append([]string{"-c", "credential.helper="}, c.GlobalArgs...)
	if httpsOnly {
		// Nach GlobalArgs, damit sie nicht aufgeweicht werden können.
		args = append(args, httpsOnlyArgs...)
		// Verbindlich: GIT_ALLOW_PROTOCOL schlägt jede protocol.*.allow-Config
		// (auch aus Nutzer-Config oder GlobalArgs) und einen geerbten Wert.
		env = append(env, allowProtocolEnv+"=https")
	}
	args = append(args, c.Subcommand)
	args = append(args, c.Args...)
	return execute(ctx, resolved, c.Dir, c.Subcommand, args, env)
}

// execute startet git mit den fertigen Argumenten und der fertigen Umgebung.
// sub ist das Unterkommando für Fehlermeldungen.
func execute(ctx context.Context, path, dir, sub string, args, env []string) (Result, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.Env = env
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

// repoEnv sind Variablen, mit denen git ein anderes Repo benutzt als das im
// Arbeitsverzeichnis (z. B. gesetzt, wenn das Tool aus einem git-Hook startet).
var repoEnv = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_COMMON_DIR": true,
	"GIT_INDEX_FILE": true, "GIT_OBJECT_DIRECTORY": true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_NAMESPACE": true, "GIT_PREFIX": true,
}

// inheritedEnv ist die Programmumgebung ohne repoEnv: Welches Repo gemeint ist,
// bestimmt allein Command.Dir.
func inheritedEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(e string) bool { return repoEnv[envName(e)] })
}

// mergeEnv setzt die Umgebung zusammen; später genannte Einträge gewinnen
// (os/exec übernimmt bei doppelten Namen den letzten). Geschützte Variablen
// werden aus allen Quellen entfernt.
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

// lookupEnv liefert den Wert von name (der letzte Eintrag gewinnt) oder "".
func lookupEnv(env []string, name string) string {
	val := ""
	for _, e := range env {
		if n, v, ok := strings.Cut(e, "="); ok && n == name {
			val = v
		}
	}
	return val
}
