package provider

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"checkout-cli/internal/config"
)

// Info describes a configured provider.
type Info struct {
	// Name is the name from the config; it is used in Repo.Provider.
	Name string
	// Label is what messages call the provider: the name if it is harmless,
	// otherwise the position ("#N"), see config.Provider.Label.
	Label string
	// Protocol is the configured clone protocol ("ssh" or "https").
	Protocol string
}

// Provider returns the repositories of a configured account.
type Provider interface {
	Info() Info
	// ListRepos loads all repos (full pagination). On an error there are no
	// partial results. ctx cancels the requests.
	ListRepos(ctx context.Context) ([]Repo, error)
}

// Settings are the details an implementation is created from.
type Settings struct {
	Info
	// Type is "github" or "gitlab".
	Type string
	// APIURL is the API address derived from base_url, without a "/" at the
	// end.
	APIURL string
	// Token is the personal access token from the environment. Use it only for
	// the authentication header (Authorization for GitHub, PRIVATE-TOKEN for
	// GitLab), never print it.
	Token string
	// Orgs (GitHub) and Groups (GitLab) optionally limit the repos.
	Orgs, Groups []string
	// HTTPClient is optional (tests); nil means a default client.
	HTTPClient *http.Client
}

// String, GoString and LogValue never print the token.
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
		return "(not set)"
	}
	return "***"
}

// FromConfig creates a Provider for each provider in the config (in the same
// order).
func FromConfig(cfg *config.Config) []Provider {
	out := make([]Provider, len(cfg.Providers))
	for i, p := range cfg.Providers {
		out[i] = New(p, i+1)
	}
	return out
}

// New creates the provider for a config entry; pos is its position (1-based)
// for the label in messages. It never returns nil: if the provider cannot be
// set up (missing token, unusable base_url), its ListRepos returns that error,
// so that it is reported per provider like any other loading error. The
// messages contain neither values from the config nor the name of the token
// variable.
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
		return failed{info, fmt.Errorf("%s: unknown provider type", info.Label)}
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

// failed is a provider that could not be set up.
type failed struct {
	info Info
	err  error
}

func (f failed) Info() Info                                { return f.info }
func (f failed) ListRepos(context.Context) ([]Repo, error) { return nil, f.err }
