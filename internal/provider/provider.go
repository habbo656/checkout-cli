package provider

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"checkout-cli/internal/config"
)

// Info beschreibt einen konfigurierten Provider.
type Info struct {
	// Name ist der Name aus der Config; er steht in Repo.Provider.
	Name string
	// Label ist die Bezeichnung für Meldungen: der Name, wenn er harmlos ist,
	// sonst die Position ("#N"), siehe config.Provider.Label.
	Label string
	// Protocol ist das konfigurierte Klon-Protokoll ("ssh" oder "https").
	Protocol string
}

// Provider liefert die Repositories eines Dienstes.
type Provider interface {
	Info() Info
	// ListRepos lädt alle Repos (vollständige Pagination). Bei einem Fehler
	// gibt es keine Teilergebnisse. ctx bricht die Anfragen ab.
	ListRepos(ctx context.Context) ([]Repo, error)
}

// Settings sind die Angaben, aus denen eine Implementierung entsteht.
type Settings struct {
	Info
	// Type ist "github" oder "gitlab".
	Type string
	// APIURL ist die aus base_url abgeleitete API-Adresse ohne "/" am Ende.
	APIURL string
	// Token ist der Personal Access Token aus der Umgebung. Nur für den
	// Authorization-Header verwenden, nie ausgeben.
	Token string
	// Orgs (GitHub) bzw. Groups (GitLab) schränken optional ein.
	Orgs, Groups []string
	// HTTPClient ist optional (Tests); nil bedeutet ein Standard-Client.
	HTTPClient *http.Client
}

// String, GoString und LogValue geben den Token nie aus.
func (s Settings) String() string {
	return fmt.Sprintf("Settings{%s %s api=%s token=%s}", s.Label, s.Type, s.APIURL, redacted(s.Token))
}

func (s Settings) GoString() string { return s.String() }

func (s Settings) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("provider", s.Label),
		slog.String("type", s.Type),
		slog.String("api", s.APIURL),
		slog.String("token", redacted(s.Token)),
	)
}

func redacted(token string) string {
	if token == "" {
		return "(nicht gesetzt)"
	}
	return "***"
}

// FromConfig erzeugt zu jedem Provider der Config einen Provider (gleiche
// Reihenfolge).
func FromConfig(cfg *config.Config) []Provider {
	out := make([]Provider, len(cfg.Providers))
	for i, p := range cfg.Providers {
		out[i] = New(p, i+1)
	}
	return out
}

// New erzeugt den Provider zu einem Config-Eintrag; pos ist seine Position
// (1-basiert) für die Bezeichnung in Meldungen. Es wird nie nil geliefert: Kann
// der Provider nicht aufgebaut werden (fehlender Token, unbrauchbare
// base_url), liefert sein ListRepos diesen Fehler, damit er wie jeder andere
// Ladefehler je Provider gemeldet wird. Die Meldungen nennen weder Werte aus
// der Config noch den Namen der Token-Variable.
func New(p config.Provider, pos int) Provider {
	info := Info{Name: p.Name, Label: p.Label(pos), Protocol: p.Protocol}

	var apiURL string
	var err error
	switch p.Type {
	case "github":
		apiURL, err = GitHubAPIURL(p.BaseURL)
	case "gitlab":
		apiURL, err = GitLabAPIURL(p.BaseURL)
	default:
		return failed{info, fmt.Errorf("%s: unbekannter Provider-Typ", info.Label)}
	}
	if err != nil {
		return failed{info, fmt.Errorf("%s: %w", info.Label, err)}
	}
	token := p.Token()
	if token == "" {
		return failed{info, fmt.Errorf("%s: %w", info.Label, ErrNoToken)}
	}

	s := Settings{Info: info, Type: p.Type, APIURL: apiURL, Token: token, Orgs: p.Orgs, Groups: p.Groups}
	if p.Type == "github" {
		return newGitHub(s)
	}
	return newGitLab(s)
}

// failed ist ein Provider, der nicht aufgebaut werden konnte.
type failed struct {
	info Info
	err  error
}

func (f failed) Info() Info                                { return f.info }
func (f failed) ListRepos(context.Context) ([]Repo, error) { return nil, f.err }

// notImplemented ist der Platzhalter, bis die Anbindung umgesetzt ist.
type notImplemented struct{ info Info }

func (n notImplemented) Info() Info { return n.info }
func (n notImplemented) ListRepos(context.Context) ([]Repo, error) {
	return nil, fmt.Errorf("%s: %w", n.info.Label, ErrNotImplemented)
}
