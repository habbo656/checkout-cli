package git

import (
	"errors"
	"fmt"
	"regexp"
)

// ErrNotFound ist das Sentinel für "git ist nicht installiert bzw. nicht
// auffindbar". Prüfbar mit errors.Is; Details liefert *NotFoundError.
var ErrNotFound = errors.New("git nicht gefunden")

// NotFoundError meldet, dass die git-Programmdatei nicht gefunden wurde.
type NotFoundError struct {
	// Path ist der gesuchte Name bzw. Pfad (Runner.Path).
	Path string
	// Err ist die Ursache der Suche (z. B. exec.ErrNotFound).
	Err error
}

func (e *NotFoundError) Error() string {
	return "git wurde nicht gefunden. Bitte git installieren und sicherstellen, dass es im PATH liegt."
}

func (e *NotFoundError) Unwrap() error { return e.Err }

// Is lässt errors.Is(err, ErrNotFound) zutreffen.
func (e *NotFoundError) Is(target error) bool { return target == ErrNotFound }

// ExitError meldet einen git-Aufruf, der mit Exit-Code != 0 endete.
//
// Error() nennt nur das git-Unterkommando und den Exit-Code, z. B.
// "git fetch fehlgeschlagen (Exit-Code 128)". Weder Argumente noch Umgebung
// noch die Ausgabe von git sind Teil der Meldung. Den Fehlertext von git
// liefert Details.
type ExitError struct {
	// Subcommand ist das git-Unterkommando, z. B. "fetch" ("" wenn unbekannt).
	Subcommand string
	// ExitCode ist der Exit-Code; -1, wenn git durch ein Signal endete.
	ExitCode int

	stderr string
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("%s fehlgeschlagen (Exit-Code %d)", commandName(e.Subcommand), e.ExitCode)
}

// Details liefert die Fehlerausgabe (stderr) von git, in der URL-Zugangsdaten
// (`https://user:pass@host`) maskiert sind.
//
// Der Text ist maskiert, aber nicht garantiert frei von Geheimnissen: git kann
// Argumente, Pfade, Namen oder andere Werte ausgeben, die wie ein Secret
// aussehen oder eines sind, ohne in einer URL zu stehen. Er darf deshalb nur
// auf ausdrücklichen Wunsch des Nutzers angezeigt werden (z. B. "Details
// anzeigen") und nie automatisch protokolliert oder in Meldungen eingebaut
// werden. Bei der Anzeige in der TUI muss er durch safeText laufen
// (Steuerzeichen).
func (e *ExitError) Details() string { return e.stderr }

func commandName(sub string) string {
	if sub == "" {
		return "git"
	}
	return "git " + sub
}

// userinfoRe findet das Userinfo-Segment einer URL (`schema://user:pass@`).
// Erfasst wird alles bis zum letzten "@" vor dem ersten "/", "?", "#" oder
// Leerraum. Das deckt Userinfo nach RFC 3986 vollständig ab (unreserved,
// pct-encoded, sub-delims `!$&'()*+,;=` und `:`), auch ein unmaskiertes "@" im
// Passwort, und ist bewusst großzügig bei ungültigen Zeichen, die git/curl
// trotzdem akzeptieren.
var userinfoRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/?#\s]*@`)

// maskCredentials ersetzt Userinfo in URLs (`https://user:pass@host`) durch
// `***`, sodass weder Benutzername noch Passwort/Token sichtbar bleiben.
func maskCredentials(s string) string {
	return userinfoRe.ReplaceAllString(s, "${1}***@")
}
