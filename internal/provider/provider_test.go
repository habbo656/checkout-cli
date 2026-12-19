package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

func TestRepoFullName(t *testing.T) {
	tests := []struct {
		r    Repo
		want string
	}{
		{Repo{Owner: "org", Name: "repo"}, "org/repo"},
		{Repo{Owner: "gruppe/untergruppe", Name: "app"}, "gruppe/untergruppe/app"},
		{Repo{Name: "solo"}, "solo"},
	}
	for _, tt := range tests {
		if got := tt.r.FullName(); got != tt.want {
			t.Errorf("FullName() = %q, erwartet %q", got, tt.want)
		}
	}
}

func TestCloneSpec(t *testing.T) {
	r := Repo{
		Owner: "org", Name: "repo",
		SSHURL:   "git@github.com:org/repo.git",
		HTTPSURL: "https://github.com/org/repo.git",
	}
	tests := []struct {
		name     string
		protocol string
		repo     Repo
		want     Clone
	}{
		{"ssh scp-Form", "ssh", r, Clone{"git@github.com:org/repo.git", git.TransportSSH}},
		{"https", "https", r, Clone{"https://github.com/org/repo.git", git.TransportHTTPS}},
		{"ssh-URL mit Port", "ssh", Repo{Name: "x", SSHURL: "ssh://git@host.example:2222/g/x.git"}, Clone{"ssh://git@host.example:2222/g/x.git", git.TransportSSH}},
		{"https mit Port und Unterpfad", "https", Repo{Name: "x", HTTPSURL: "https://host.example:8443/gitlab/g/x.git"}, Clone{"https://host.example:8443/gitlab/g/x.git", git.TransportHTTPS}},
		{"scp-Form ohne Benutzer", "ssh", Repo{Name: "x", SSHURL: "host.example:g/x.git"}, Clone{"host.example:g/x.git", git.TransportSSH}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.repo.CloneSpec(tt.protocol)
			if err != nil || got != tt.want {
				t.Errorf("CloneSpec(%q) = %+v, %v; erwartet %+v", tt.protocol, got, err, tt.want)
			}
		})
	}
}

func TestCloneSpecErrors(t *testing.T) {
	const secret = "geheimes-passwort"
	tests := []struct {
		name     string
		protocol string
		repo     Repo
	}{
		{"unbekanntes Protokoll", "ftp", Repo{SSHURL: "git@h:o/r.git", HTTPSURL: "https://h/o/r.git"}},
		{"leeres Protokoll", "", Repo{SSHURL: "git@h:o/r.git"}},
		{"ssh-URL fehlt", "ssh", Repo{HTTPSURL: "https://h/o/r.git"}},
		{"https-URL fehlt", "https", Repo{SSHURL: "git@h:o/r.git"}},
		{"https mit http-Schema", "https", Repo{SSHURL: "git@h:o/r.git", HTTPSURL: "http://h/o/r.git"}},
		{"https mit ssh-Schema", "https", Repo{HTTPSURL: "ssh://git@h/o/r.git"}},
		{"https mit Zugangsdaten", "https", Repo{HTTPSURL: "https://user:" + secret + "@h/o/r.git"}},
		{"https mit Token als Benutzer", "https", Repo{HTTPSURL: "https://" + secret + "@h/o/r.git"}},
		{"https ohne Host", "https", Repo{HTTPSURL: "https:///o/r.git"}},
		{"ssh mit Passwort", "ssh", Repo{SSHURL: "ssh://git:" + secret + "@h/o/r.git"}},
		{"ssh mit https-Schema", "ssh", Repo{SSHURL: "https://h/o/r.git"}},
		{"ssh unbrauchbar", "ssh", Repo{SSHURL: "kein-url-format"}},
		{"Optionsinjektion", "https", Repo{HTTPSURL: "--upload-pack=touch /tmp/x"}},
		{"Optionsinjektion ssh", "ssh", Repo{SSHURL: "-oProxyCommand=x:y"}},
		{"Leerzeichen", "https", Repo{HTTPSURL: "https://h/o/r .git"}},
		{"SCP-Form mit Helper-Syntax", "ssh", Repo{SSHURL: "ext::sh -c 'touch /tmp/x'"}},
		{"SCP-Form mit Helper-Syntax 2", "ssh", Repo{SSHURL: "git@host:ext::foo"}},
		{"https mit Query", "https", Repo{HTTPSURL: "https://h/o/r.git?token=x"}},
		{"https mit Fragment", "https", Repo{HTTPSURL: "https://h/o/r.git#x"}},
		{"Zeilenumbruch", "https", Repo{HTTPSURL: "https://h/o/r.git\n--x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.repo.Owner, tt.repo.Name = "o", "r"
			got, err := tt.repo.CloneSpec(tt.protocol)
			if err == nil {
				t.Fatalf("Fehler erwartet, bekam %+v", got)
			}
			if got != (Clone{}) {
				t.Errorf("bei Fehler muss Clone leer sein: %+v", got)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("Meldung enthält Zugangsdaten: %s", err)
			}
		})
	}
	_, err := Repo{Name: "r", SSHURL: ""}.CloneSpec("ssh")
	if !errors.Is(err, ErrInvalidCloneURL) {
		t.Errorf("erwartet ErrInvalidCloneURL, bekam %v", err)
	}
}

func TestTransportFor(t *testing.T) {
	if tr, err := TransportFor("ssh"); err != nil || tr != git.TransportSSH {
		t.Errorf("ssh: %v, %v", tr, err)
	}
	if tr, err := TransportFor("https"); err != nil || tr != git.TransportHTTPS {
		t.Errorf("https: %v, %v", tr, err)
	}
	if tr, err := TransportFor("HTTPS"); err == nil || tr != git.TransportUnknown {
		t.Errorf("HTTPS (Großschreibung): %v, %v", tr, err)
	}
}

func TestGitHubAPIURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://github.com", "https://api.github.com"},
		{"https://github.com/", "https://api.github.com"},
		{"https://GitHub.com", "https://api.github.com"},
		{"https://GITHUB.COM/", "https://api.github.com"},
		{"https://github.com:443", "https://api.github.com"},
		{"https://github.com.", "https://api.github.com"},
		{"http://github.com", "https://api.github.com"},
		{"https://github.example.com", "https://github.example.com/api/v3"},
		{"https://github.example.com/", "https://github.example.com/api/v3"},
		{"https://github.example.com///", "https://github.example.com/api/v3"},
		{"https://github.example.com:8443", "https://github.example.com:8443/api/v3"},
		{"https://github.com:8443", "https://github.com:8443/api/v3"},
		{"https://example.com/github", "https://example.com/github/api/v3"},
		{"https://example.com/github/", "https://example.com/github/api/v3"},
		{"http://ghe.intern", "http://ghe.intern/api/v3"},
		{"https://ghe.example.com?x=1#frag", "https://ghe.example.com/api/v3"},
		{"  https://ghe.example.com  ", "https://ghe.example.com/api/v3"},
		{"https://notgithub.com", "https://notgithub.com/api/v3"},
		{"https://github.com.evil.example", "https://github.com.evil.example/api/v3"},
		// GitHub Enterprise Cloud mit Datenresidenz
		{"https://acme.ghe.com", "https://api.acme.ghe.com"},
		{"https://acme.ghe.com/", "https://api.acme.ghe.com"},
		{"https://ACME.GHE.COM", "https://api.acme.ghe.com"},
		{"https://acme.ghe.com.", "https://api.acme.ghe.com"},
		{"https://acme.ghe.com:443", "https://api.acme.ghe.com"},
		{"http://acme.ghe.com", "https://api.acme.ghe.com"},
		{"https://my-corp1.GHE.com/", "https://api.my-corp1.ghe.com"},
		// kein Treffer: andere Domains
		{"https://acme.ghe.com.evil.example", "https://acme.ghe.com.evil.example/api/v3"},
		{"https://acmeghe.com", "https://acmeghe.com/api/v3"},
		{"https://ghe.com.example", "https://ghe.com.example/api/v3"},
	}
	for _, tt := range tests {
		got, err := GitHubAPIURL(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("GitHubAPIURL(%q) = %q, %v; erwartet %q", tt.in, got, err, tt.want)
		}
	}
}

func TestGitLabAPIURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://gitlab.com", "https://gitlab.com/api/v4"},
		{"https://gitlab.com/", "https://gitlab.com/api/v4"},
		{"https://GitLab.com", "https://GitLab.com/api/v4"},
		{"https://gitlab.example.com", "https://gitlab.example.com/api/v4"},
		{"https://gitlab.example.com:8443/", "https://gitlab.example.com:8443/api/v4"},
		{"https://example.com/gitlab", "https://example.com/gitlab/api/v4"},
		{"https://example.com/gitlab/", "https://example.com/gitlab/api/v4"},
		{"https://example.com/a/b///", "https://example.com/a/b/api/v4"},
		{"http://gitlab.intern", "http://gitlab.intern/api/v4"},
		{"https://gitlab.example.com?x=1#f", "https://gitlab.example.com/api/v4"},
	}
	for _, tt := range tests {
		got, err := GitLabAPIURL(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("GitLabAPIURL(%q) = %q, %v; erwartet %q", tt.in, got, err, tt.want)
		}
	}
}

func TestAPIURLErrors(t *testing.T) {
	const secret = "geheim123"
	bad := []string{
		"", "   ", "github.com", "ftp://github.com", "file:///x", "https://", "https:///pfad",
		"https://user:" + secret + "@github.com", "https://" + secret + "@host.example", "://kaputt", "https://[::1",
	}
	for _, in := range []string{
		"https://ghe.com", "https://ghe.com/", "https://GHE.com.", // ghe.com selbst
		"https://a.b.ghe.com", "https://api.acme.ghe.com", // mehrstufig
		"https://acme.ghe.com/foo", "https://acme.ghe.com/api/v3", "https://acme.ghe.com:8443", // Pfad, Port
	} {
		got, err := GitHubAPIURL(in)
		if err == nil || !strings.Contains(err.Error(), "ghe.com") || strings.Contains(err.Error(), "acme") {
			t.Errorf("GitHubAPIURL(%q) = %q, %v; Fehler mit Hinweis erwartet", in, got, err)
		}
	}
	// GitLab kennt keine Sonderbehandlung von ghe.com.
	if got, err := GitLabAPIURL("https://acme.ghe.com"); err != nil || got != "https://acme.ghe.com/api/v4" {
		t.Errorf("GitLabAPIURL = %q, %v", got, err)
	}
	if got, err := GitHubAPIURL("https://github.com/foo"); err == nil {
		t.Errorf("github.com mit Pfad: Fehler erwartet, bekam %q", got)
	}
	if got, err := GitHubAPIURL("https://github.com/"); err != nil || got != "https://api.github.com" {
		t.Errorf("github.com/ = %q, %v", got, err)
	}
	for _, in := range bad {
		for name, f := range map[string]func(string) (string, error){"GitHub": GitHubAPIURL, "GitLab": GitLabAPIURL} {
			got, err := f(in)
			if err == nil {
				t.Errorf("%s(%q) = %q, Fehler erwartet", name, in, got)
				continue
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), in) && in != "" {
				t.Errorf("%s(%q): Meldung enthält den Wert: %s", name, in, err)
			}
		}
	}
	if _, err := GitHubAPIURL("https://api.github.com"); err == nil || !strings.Contains(err.Error(), "https://github.com") {
		t.Errorf("api.github.com: Hinweis auf github.com erwartet, bekam %v", err)
	}
	if _, err := GitHubAPIURL("https://API.GitHub.com./"); err == nil {
		t.Error("API.GitHub.com.: Fehler erwartet")
	}
}

func TestNewHTTPError(t *testing.T) {
	h := func(kv ...string) http.Header {
		hd := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			hd.Set(kv[i], kv[i+1])
		}
		return hd
	}
	tests := []struct {
		name   string
		status int
		header http.Header
		kind   Kind
		retry  time.Duration
		want   string
	}{
		{"401", 401, nil, KindAuth, 0, "Authentifizierung fehlgeschlagen (HTTP 401)"},
		{"403", 403, nil, KindForbidden, 0, "Zugriff verweigert (HTTP 403)"},
		{"403 mit Rate-Limit", 403, h("X-RateLimit-Remaining", "0"), KindRateLimit, 0, "Rate-Limit erreicht (HTTP 403)"},
		{"403 mit Retry-After", 403, h("Retry-After", "30"), KindRateLimit, 30 * time.Second, "erneut versuchen in 30s"},
		{"403 mit Rest-Kontingent", 403, h("X-RateLimit-Remaining", "12"), KindForbidden, 0, "Zugriff verweigert"},
		{"404", 404, nil, KindNotFound, 0, "Nicht gefunden (HTTP 404)"},
		{"429", 429, h("Retry-After", "60"), KindRateLimit, time.Minute, "Rate-Limit erreicht (HTTP 429)"},
		{"429 ohne Header", 429, nil, KindRateLimit, 0, "später erneut versuchen"},
		{"429 Retry-After kaputt", 429, h("Retry-After", "Mon, 01 Jan"), KindRateLimit, 0, "später erneut versuchen"},
		{"500", 500, nil, KindServer, 0, "Serverfehler (HTTP 500)"},
		{"503", 503, nil, KindServer, 0, "Serverfehler (HTTP 503)"},
		{"418", 418, nil, KindOther, 0, "Unerwartete Antwort (HTTP 418)"},
		{"302", 302, nil, KindOther, 0, "Unerwartete Antwort (HTTP 302)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := NewHTTPError("github", tt.status, tt.header)
			if e.Kind != tt.kind || e.Status != tt.status || e.RetryAfter != tt.retry || e.Provider != "github" {
				t.Errorf("Fehler = %+v", e)
			}
			if !strings.HasPrefix(e.Error(), "github: ") || !strings.Contains(e.Error(), tt.want) {
				t.Errorf("Error() = %q, erwartet %q", e.Error(), tt.want)
			}
			var asErr *Error
			if !errors.As(fmt.Errorf("umhüllt: %w", e), &asErr) {
				t.Error("errors.As soll *Error finden")
			}
		})
	}
}

func TestNetworkError(t *testing.T) {
	const secret = "synth-token-in-url"
	cause := fmt.Errorf(`Get "https://api.example.com/repos?access_token=%s": dial tcp: connection refused`, secret)
	err := NewNetworkError("gitlab", cause)
	var pe *Error
	if !errors.As(err, &pe) || pe.Kind != KindNetwork || pe.Status != 0 {
		t.Fatalf("erwartet KindNetwork, bekam %v", err)
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "dial") || strings.Contains(err.Error(), "api.example.com") {
		t.Errorf("Meldung enthält Text der Ursache: %s", err)
	}
	if !errors.Is(err, cause) {
		t.Error("Ursache soll per errors.Is erreichbar bleiben")
	}
	// Kontextfehler bleiben per errors.Is erkennbar, aber ohne Originaltext.
	for _, target := range []error{context.Canceled, context.DeadlineExceeded} {
		orig := fmt.Errorf(`Get "https://api.example.com/?access_token=%s": %w`, secret, target)
		got := NewNetworkError("gitlab", orig)
		if !errors.Is(got, target) {
			t.Errorf("errors.Is(%v) fehlt: %v", target, got)
		}
		if strings.Contains(got.Error(), secret) || strings.Contains(got.Error(), "example.com") || !strings.HasPrefix(got.Error(), "gitlab: ") {
			t.Errorf("Meldung = %q", got)
		}
	}
}

func TestSettingsNeverPrintToken(t *testing.T) {
	const token = "ghp_SYNTHETISCHERTOKEN"
	s := Settings{Info: Info{Name: "gh", Label: "gh"}, Type: "github", APIURL: "https://api.github.com", Token: token}
	var b strings.Builder
	logger := slog.New(slog.NewTextHandler(&b, nil))
	logger.Info("test", "settings", s)
	outs := []string{
		fmt.Sprint(s), fmt.Sprintf("%v", s), fmt.Sprintf("%+v", s), fmt.Sprintf("%#v", s),
		fmt.Sprintf("%v", &s), fmt.Sprintf("%+v", []Settings{s}), b.String(),
	}
	for _, out := range outs {
		if strings.Contains(out, token) {
			t.Errorf("Token in Ausgabe: %s", out)
		}
		if !strings.Contains(out, "***") {
			t.Errorf("Maskierung fehlt: %s", out)
		}
	}
}

func cfgProvider(typ, base string) config.Provider {
	return config.Provider{Name: "p", Type: typ, BaseURL: base, TokenEnv: "CHECKOUT_TEST_TOKEN", Protocol: "https"}
}

func TestNewBuildsProviders(t *testing.T) {
	t.Setenv("CHECKOUT_TEST_TOKEN", "synth")
	for _, typ := range []string{"github", "gitlab"} {
		p := New(cfgProvider(typ, "https://example.com"), 1)
		info := p.Info()
		if info.Name != "p" || info.Label != "p" || info.Protocol != "https" {
			t.Errorf("%s: Info = %+v", typ, info)
		}
	}
}

func TestNewFailuresAreReportedPerProvider(t *testing.T) {
	const secret = "ghp_GEHEIMEBASEURL"
	tests := []struct {
		name string
		p    config.Provider
		env  string
		want string
	}{
		{"Token fehlt", cfgProvider("github", "https://github.com"), "", "Token nicht gesetzt"},
		{"base_url unbrauchbar", cfgProvider("gitlab", "https://user:"+secret+"@gitlab.com"), "x", "base_url ist keine verwendbare Server-Adresse"},
		{"unbekannter Typ", cfgProvider("bitbucket", "https://example.com"), "x", "unbekannter Provider-Typ"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CHECKOUT_TEST_TOKEN", tt.env)
			p := New(tt.p, 3)
			repos, err := p.ListRepos(context.Background())
			if err == nil || repos != nil {
				t.Fatalf("Fehler erwartet, bekam %v, %v", repos, err)
			}
			if !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "p: ") {
				t.Errorf("Meldung = %q, erwartet %q", err, tt.want)
			}
			for _, leak := range []string{secret, "CHECKOUT_TEST_TOKEN", "gitlab.com"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("Meldung enthält %q: %s", leak, err)
				}
			}
		})
	}
}

func TestNewUsesSafeLabel(t *testing.T) {
	t.Setenv("CHECKOUT_TEST_TOKEN", "")
	cp := cfgProvider("github", "https://github.com")
	cp.Name = "ghp_AbCdEf0123456789" // sieht wie ein Token aus
	p := New(cp, 2)
	if p.Info().Label != "#2" || p.Info().Name != cp.Name {
		t.Errorf("Info = %+v", p.Info())
	}
	_, err := p.ListRepos(context.Background())
	if err == nil || strings.Contains(err.Error(), cp.Name) || !strings.HasPrefix(err.Error(), "#2: ") {
		t.Errorf("Meldung = %v", err)
	}
}

func TestFromConfig(t *testing.T) {
	t.Setenv("CHECKOUT_TEST_TOKEN", "x")
	cfg := &config.Config{Providers: []config.Provider{
		{Name: "a", Type: "github", BaseURL: "https://github.com", TokenEnv: "CHECKOUT_TEST_TOKEN", Protocol: "ssh"},
		{Name: "b", Type: "gitlab", BaseURL: "https://gitlab.com", TokenEnv: "CHECKOUT_TEST_TOKEN", Protocol: "https"},
	}}
	ps := FromConfig(cfg)
	if len(ps) != 2 || ps[0].Info().Name != "a" || ps[1].Info().Name != "b" || ps[0].Info().Protocol != "ssh" {
		t.Errorf("Provider = %+v", ps)
	}
}

// fake ist ein Provider für die Tests von LoadAll.
type fake struct {
	info Info
	list func(ctx context.Context) ([]Repo, error)
}

func (f fake) Info() Info                                    { return f.info }
func (f fake) ListRepos(ctx context.Context) ([]Repo, error) { return f.list(ctx) }
func named(name string, list func(context.Context) ([]Repo, error)) fake {
	return fake{Info{Name: name, Label: name, Protocol: "https"}, list}
}

func TestLoadAllRunsInParallelAndKeepsOrder(t *testing.T) {
	var started sync.WaitGroup
	started.Add(3)
	release := make(chan struct{})
	mk := func(name string) fake {
		return named(name, func(ctx context.Context) ([]Repo, error) {
			started.Done()
			select { // alle drei müssen gleichzeitig laufen, sonst hängt der Test
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []Repo{{Name: name + "-1", Provider: "falsch"}, {Name: name + "-2"}}, nil
		})
	}
	go func() { started.Wait(); close(release) }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results := LoadAll(ctx, []Provider{mk("a"), mk("b"), mk("c")})
	if len(results) != 3 {
		t.Fatalf("Ergebnisse = %d", len(results))
	}
	for i, name := range []string{"a", "b", "c"} {
		r := results[i]
		if r.Err != nil || r.Info.Name != name || len(r.Repos) != 2 {
			t.Fatalf("Ergebnis %d = %+v", i, r)
		}
		for _, repo := range r.Repos {
			if repo.Provider != name {
				t.Errorf("Repo.Provider = %q, erwartet %q", repo.Provider, name)
			}
		}
	}
}

func TestLoadAllPartialFailure(t *testing.T) {
	boom := errors.New("kaputt")
	results := LoadAll(context.Background(), []Provider{
		named("ok1", func(context.Context) ([]Repo, error) { return []Repo{{Name: "r"}}, nil }),
		named("fehler", func(context.Context) ([]Repo, error) { return []Repo{{Name: "teil"}}, boom }),
		named("ok2", func(context.Context) ([]Repo, error) { return nil, nil }),
		named("panik", func(context.Context) ([]Repo, error) { panic("synth-token-im-panic") }),
	})
	if results[0].Err != nil || len(results[0].Repos) != 1 {
		t.Errorf("ok1 = %+v", results[0])
	}
	if !errors.Is(results[1].Err, boom) || results[1].Repos != nil {
		t.Errorf("fehler: Fehler ohne Teilergebnis erwartet: %+v", results[1])
	}
	if results[2].Err != nil || len(results[2].Repos) != 0 {
		t.Errorf("ok2 = %+v", results[2])
	}
	if results[3].Err == nil || strings.Contains(results[3].Err.Error(), "synth-token") || results[3].Repos != nil {
		t.Errorf("panik = %+v", results[3])
	}
}

// Info() wird je Provider genau einmal aufgerufen, auch beim Abbruch; ein
// Panic darin ist ein Fehler dieses Providers.
func TestLoadAllInfoOnceAndPanicSafe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls int
	var mu sync.Mutex
	counted := countingInfo{named("a", func(ctx context.Context) ([]Repo, error) {
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}), &calls, &mu}
	results := LoadAll(ctx, []Provider{counted, panicInfo{}})
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("Info() %d-mal aufgerufen, erwartet 1", calls)
	}
	if results[0].Err == nil || results[0].Info.Name != "a" {
		t.Errorf("a = %+v", results[0])
	}
	if results[1].Err == nil || results[1].Info.Label != "#2" {
		t.Errorf("panicInfo = %+v", results[1])
	}
}

type countingInfo struct {
	fake
	calls *int
	mu    *sync.Mutex
}

func (c countingInfo) Info() Info {
	c.mu.Lock()
	*c.calls++
	c.mu.Unlock()
	return c.fake.Info()
}

type panicInfo struct{}

func (panicInfo) Info() Info                                { panic("kaputt") }
func (panicInfo) ListRepos(context.Context) ([]Repo, error) { return nil, nil }

func TestLoadAllEmpty(t *testing.T) {
	if got := LoadAll(context.Background(), nil); len(got) != 0 {
		t.Errorf("Ergebnis = %v", got)
	}
}

func TestLoadAllCancelWithCooperativeProvider(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var started sync.WaitGroup
	started.Add(2)
	blocked := func(ctx context.Context) ([]Repo, error) {
		started.Done()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	go func() { started.Wait(); cancel() }()

	results := LoadAll(ctx, []Provider{named("a", blocked), named("b", blocked)})
	for i, r := range results {
		if !errors.Is(r.Err, context.Canceled) || r.Repos != nil {
			t.Errorf("Ergebnis %d = %+v", i, r)
		}
	}
}

// Ein Provider, der ctx ignoriert, darf LoadAll nicht aufhalten; bereits
// fertige Ergebnisse bleiben erhalten.
func TestLoadAllCancelWithStuckProvider(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stuck := make(chan struct{})
	defer close(stuck)
	doneCh := make(chan struct{})

	fast := named("fertig", func(context.Context) ([]Repo, error) {
		defer close(doneCh)
		return []Repo{{Name: "r"}}, nil
	})
	hang := named("haengt", func(context.Context) ([]Repo, error) {
		<-stuck
		return []Repo{{Name: "zu-spaet"}}, nil
	})
	go func() { <-doneCh; time.Sleep(50 * time.Millisecond); cancel() }()

	finished := make(chan []Result, 1)
	go func() { finished <- LoadAll(ctx, []Provider{hang, fast}) }()
	select {
	case results := <-finished:
		if results[0].Err == nil || !errors.Is(results[0].Err, context.Canceled) || results[0].Repos != nil {
			t.Errorf("haengt = %+v", results[0])
		}
		if !strings.HasPrefix(results[0].Err.Error(), "haengt: ") {
			t.Errorf("Meldung = %q", results[0].Err)
		}
		if results[1].Err != nil || len(results[1].Repos) != 1 {
			t.Errorf("fertig = %+v", results[1])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LoadAll kehrte nach Abbruch nicht zurück")
	}
}

func TestLoadAllAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := LoadAll(ctx, []Provider{named("a", func(ctx context.Context) ([]Repo, error) { return nil, ctx.Err() })})
	if !errors.Is(results[0].Err, context.Canceled) {
		t.Errorf("Ergebnis = %+v", results[0])
	}
}

// Ein Repo mit http-Alternative (selbst gehosteter GitLab) lässt sich per ssh
// klonen und in der Repo-Liste speichern; der https-Klon verlangt https.
func TestCloneSpecHTTPAlternative(t *testing.T) {
	r := Repo{Owner: "g", Name: "x", SSHURL: "git@intern:g/x.git", HTTPSURL: "http://intern/g/x.git"}
	if reason := config.CheckHTTPURL(r.HTTPSURL); reason != "" {
		t.Errorf("Repo-Liste: http sollte erlaubt sein: %s", reason)
	}
	if c, err := r.CloneSpec("ssh"); err != nil || c.Transport != git.TransportSSH {
		t.Errorf("CloneSpec(ssh) = %+v, %v", c, err)
	}
	if _, err := r.CloneSpec("https"); !errors.Is(err, ErrInvalidCloneURL) {
		t.Errorf("CloneSpec(https) muss http ablehnen, bekam %v", err)
	}
}
