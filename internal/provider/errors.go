package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// ErrNotImplemented meldet einen Provider, dessen Anbindung noch fehlt.
var ErrNotImplemented = errors.New("noch nicht umgesetzt")

// ErrNoToken meldet, dass die Token-Umgebungsvariable nicht gesetzt oder leer
// ist. Der Name der Variable steht nie in der Meldung.
var ErrNoToken = errors.New("Token nicht gesetzt (Umgebungsvariable prüfen)")

// Kind ist die Kategorie eines Provider-Fehlers.
type Kind int

const (
	KindOther     Kind = iota // unerwartete Antwort
	KindAuth                  // 401: Token ungültig oder abgelaufen
	KindForbidden             // 403: fehlende Rechte
	KindNotFound              // 404: Org/Gruppe oder Adresse nicht gefunden
	KindRateLimit             // 429 bzw. 403 mit Rate-Limit-Hinweis
	KindServer                // 5xx
	KindNetwork               // Server nicht erreichbar
)

// Error ist der gemeinsame Fehlertyp der Provider. Error() enthält nur Provider,
// Kategorie und HTTP-Status: weder URL noch Response-Body noch Token noch den
// Text des zugrunde liegenden Fehlers. Der Provider ist die Anzeige-Bezeichnung
// (Info.Label).
type Error struct {
	Provider string
	Kind     Kind
	// Status ist der HTTP-Status, 0 bei Netzwerkfehlern.
	Status int
	// RetryAfter ist die vom Server genannte Wartezeit (nur bei KindRateLimit,
	// 0 wenn unbekannt).
	RetryAfter time.Duration
	// Cause ist die Ursache bei Netzwerkfehlern. Sie ist per errors.Is/As
	// erreichbar, ihr Text steht aber nie in Error().
	Cause error
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindAuth:
		return fmt.Sprintf("%s: Authentifizierung fehlgeschlagen (HTTP %d). Token ungültig oder abgelaufen.", e.Provider, e.Status)
	case KindForbidden:
		return fmt.Sprintf("%s: Zugriff verweigert (HTTP %d). Dem Token fehlen Rechte, oder die Organisation verlangt eine SSO-Autorisierung des Tokens.", e.Provider, e.Status)
	case KindNotFound:
		return fmt.Sprintf("%s: Nicht gefunden (HTTP %d). Org/Gruppe nicht vorhanden, kein Zugriff oder Server-Adresse falsch.", e.Provider, e.Status)
	case KindRateLimit:
		msg := fmt.Sprintf("%s: Rate-Limit erreicht (HTTP %d)", e.Provider, e.Status)
		if e.RetryAfter > 0 {
			msg += fmt.Sprintf(", erneut versuchen in %s", e.RetryAfter.Round(time.Second))
		} else {
			msg += ", später erneut versuchen"
		}
		return msg + "."
	case KindServer:
		return fmt.Sprintf("%s: Serverfehler (HTTP %d).", e.Provider, e.Status)
	case KindNetwork:
		return fmt.Sprintf("%s: Server nicht erreichbar.", e.Provider)
	}
	return fmt.Sprintf("%s: Unerwartete Antwort (HTTP %d).", e.Provider, e.Status)
}

func (e *Error) Unwrap() error { return e.Cause }

// NewHTTPError bildet den Fehler zu einer nicht erfolgreichen Antwort aus
// Status und Headern. Der Response-Body wird nicht gelesen und nie ausgegeben.
// Rate-Limit: 429, oder 403 mit `X-RateLimit-Remaining: 0` bzw. `Retry-After`.
func NewHTTPError(label string, status int, header http.Header) *Error {
	e := &Error{Provider: label, Status: status}
	switch {
	case status == http.StatusTooManyRequests,
		status == http.StatusForbidden && (header.Get("X-RateLimit-Remaining") == "0" || header.Get("Retry-After") != ""):
		e.Kind = KindRateLimit
		if secs, err := strconv.Atoi(header.Get("Retry-After")); err == nil && secs > 0 {
			e.RetryAfter = time.Duration(secs) * time.Second
		}
	case status == http.StatusUnauthorized:
		e.Kind = KindAuth
	case status == http.StatusForbidden:
		e.Kind = KindForbidden
	case status == http.StatusNotFound:
		e.Kind = KindNotFound
	case status >= 500:
		e.Kind = KindServer
	}
	return e
}

// NewNetworkError bildet den Fehler zu einem Transportfehler (z. B. von
// http.Client.Do). Kontextfehler (Abbruch, Zeitüberschreitung) bleiben per
// errors.Is(err, context.Canceled) bzw. context.DeadlineExceeded erkennbar;
// alle anderen werden zu KindNetwork. Der Originaltext (er kann die URL
// enthalten) steht nie in der Meldung.
func NewNetworkError(label string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: abgebrochen: %w", label, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: Zeitüberschreitung: %w", label, context.DeadlineExceeded)
	}
	return &Error{Provider: label, Kind: KindNetwork, Cause: err}
}
