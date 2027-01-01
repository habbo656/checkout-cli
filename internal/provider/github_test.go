package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const ghToken = "ghp_SYNTHETICTOKEN123"

// ghFake records requests and answers through handler.
type ghFake struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []*http.Request
}

func newGHFake(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *ghFake {
	t.Helper()
	f := &ghFake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, r)
		f.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *ghFake) provider(orgs ...string) Provider {
	return newGitHub(Settings{
		Info:   Info{Name: "gh", Label: "gh", Protocol: "https"},
		Type:   "github",
		APIURL: f.URL + "/api/v3", // like GitHub Enterprise Server
		Token:  ghToken,
		Orgs:   orgs,
	})
}

func (f *ghFake) paths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.reqs {
		out = append(out, r.URL.RequestURI())
	}
	return out
}

func ghJSON(names ...string) string {
	var parts []string
	for _, n := range names {
		owner, name, _ := strings.Cut(n, "/")
		parts = append(parts, fmt.Sprintf(`{"name":%q,"owner":{"login":%q},"ssh_url":"git@h:%s.git","clone_url":"https://h/%s.git","html_url":"https://h/%s","default_branch":"main","archived":false,"fork":false,"size":10}`, name, owner, n, n, n))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestGitHubPaginationAndMapping(t *testing.T) {
	var srv *ghFake
	srv = newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			w.Header().Set("Link", fmt.Sprintf(`<%s/api/v3/user/repos?page=2>; rel="next", <%s/api/v3/user/repos?page=3>; rel="last"`, srv.URL, srv.URL))
			fmt.Fprint(w, ghJSON("me/a", "org/b"))
		case "2":
			// a relative link is allowed (same host)
			w.Header().Set("Link", `</api/v3/user/repos?page=3>; rel="next"`)
			fmt.Fprint(w, ghJSON("org/c"))
		case "3":
			w.Header().Set("Link", `<`+srv.URL+`/api/v3/user/repos?page=2>; rel="prev"`)
			fmt.Fprint(w, `[{"name":"empty","owner":{"login":"me"},"default_branch":"main","archived":true,"fork":true,"size":0}]`)
		}
	})
	repos, err := srv.provider().ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range repos {
		names = append(names, r.FullName())
	}
	if strings.Join(names, ",") != "me/a,org/b,org/c,me/empty" {
		t.Fatalf("repos = %v", names)
	}
	a := repos[0]
	if a.Name != "a" || a.Owner != "me" || a.SSHURL != "git@h:me/a.git" || a.HTTPSURL != "https://h/me/a.git" ||
		a.WebURL != "https://h/me/a" || a.DefaultBranch != "main" || a.Archived || a.Fork || a.Empty {
		t.Errorf("mapping = %+v", a)
	}
	l := repos[3]
	if !l.Archived || !l.Fork || !l.Empty {
		t.Errorf("flags = %+v", l)
	}
	got := srv.paths()
	if len(got) != 3 || got[0] != "/api/v3/user/repos?per_page=100&affiliation=owner,collaborator,organization_member" {
		t.Errorf("requests = %v", got)
	}
}

func TestGitHubOrgsAndDuplicates(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/orgs/org-a/repos":
			fmt.Fprint(w, ghJSON("org-a/x", "org-a/shared"))
		case "/api/v3/orgs/org-b/repos":
			fmt.Fprint(w, ghJSON("Org-A/SHARED", "org-b/y"))
		default:
			http.NotFound(w, r)
		}
	})
	repos, err := srv.provider("org-a", "org-b").ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range repos {
		names = append(names, r.FullName())
	}
	if strings.Join(names, ",") != "org-a/x,org-a/shared,org-b/y" {
		t.Errorf("repos = %v", names)
	}
	for _, p := range srv.paths() {
		if !strings.HasSuffix(p, "/repos?per_page=100&type=all") || strings.Contains(p, "/user/") {
			t.Errorf("request = %s", p)
		}
	}
	if len(srv.paths()) != 2 {
		t.Errorf("requests = %v", srv.paths())
	}
}

func TestGitHubHeaders(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "[]") })
	if _, err := srv.provider().ListRepos(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := srv.reqs[0].Header
	want := map[string]string{
		"Authorization":        "Bearer " + ghToken,
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
		"User-Agent":           "checkout-cli",
	}
	for k, v := range want {
		if h.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, h.Get(k), v)
		}
	}
	if srv.reqs[0].URL.RawQuery == "" || strings.Contains(srv.reqs[0].URL.RawQuery, ghToken) {
		t.Errorf("query = %q", srv.reqs[0].URL.RawQuery)
	}
}

func TestGitHubForeignNextLinkIsRejected(t *testing.T) {
	var foreignHits int
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreignHits++
		fmt.Fprint(w, "[]")
	}))
	defer foreign.Close()

	for name, link := range map[string]string{
		"different host":   `<` + foreign.URL + `/repos?page=2>; rel="next"`,
		"different scheme": `<https://` + strings.TrimPrefix(foreign.URL, "http://") + `/x>; rel="next"`,
		"different port":   `<http://127.0.0.1:1/x>; rel="next"`,
		"scheme-relative":  `<//` + strings.TrimPrefix(foreign.URL, "http://") + `/x>; rel="next"`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Link", link)
				fmt.Fprint(w, ghJSON("me/a"))
			})
			repos, err := srv.provider().ListRepos(context.Background())
			if err == nil || repos != nil {
				t.Fatalf("expected an error without a partial result, got %v, %v", repos, err)
			}
			if !strings.Contains(err.Error(), "different server") || strings.Contains(err.Error(), foreign.URL) {
				t.Errorf("message = %v", err)
			}
			if len(srv.paths()) != 1 {
				t.Errorf("requests = %v", srv.paths())
			}
		})
	}
	if foreignHits != 0 {
		t.Errorf("the other server got %d requests", foreignHits)
	}
}

func TestGitHubHTTPErrors(t *testing.T) {
	const body = "SYNTH-BODY-SECRET " + ghToken
	tests := []struct {
		name    string
		status  int
		headers map[string]string
		orgs    []string
		kind    Kind
		want    string
	}{
		{"401", 401, nil, nil, KindAuth, "token is invalid or has expired"},
		{"403 permissions", 403, nil, nil, KindForbidden, "SSO"},
		{"403 rate limit", 403, map[string]string{"X-RateLimit-Remaining": "0"}, nil, KindRateLimit, "Rate limit"},
		{"429", 429, map[string]string{"Retry-After": "10"}, nil, KindRateLimit, "try again in 10s"},
		{"404 org", 404, nil, []string{"no-such-org"}, KindNotFound, "Organisation #1 in orgs"},
		{"500", 500, nil, nil, KindServer, "Server error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tt.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
				fmt.Fprint(w, body)
			})
			repos, err := srv.provider(tt.orgs...).ListRepos(context.Background())
			var pe *Error
			if repos != nil || !errors.As(err, &pe) || pe.Kind != tt.kind || pe.Status != tt.status {
				t.Fatalf("want *Error %v/%d without repos, got %v, %v", tt.kind, tt.status, repos, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.want) || !strings.Contains(msg, "gh: ") {
				t.Errorf("message = %q, want %q", msg, tt.want)
			}
			for _, leak := range []string{"SYNTH-BODY", ghToken, "no-such-org"} {
				if strings.Contains(msg, leak) {
					t.Errorf("message contains %q: %s", leak, msg)
				}
			}
		})
	}
}

func TestGitHubErrorOnLaterPageDiscardsPartialResult(t *testing.T) {
	var srv *ghFake
	srv = newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<`+srv.URL+`/api/v3/user/repos?page=2>; rel="next"`)
			fmt.Fprint(w, ghJSON("me/a"))
			return
		}
		w.WriteHeader(401)
	})
	repos, err := srv.provider().ListRepos(context.Background())
	if repos != nil || err == nil {
		t.Fatalf("expected an error without a partial result, got %v, %v", repos, err)
	}
}

func TestGitHubInvalidJSON(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>"+ghToken) })
	_, err := srv.provider().ListRepos(context.Background())
	if err == nil || strings.Contains(err.Error(), ghToken) || strings.Contains(err.Error(), "html") {
		t.Errorf("message = %v", err)
	}
}

func TestGitHubContextCancel(t *testing.T) {
	started := make(chan struct{})
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	done := make(chan error, 1)
	go func() { _, err := srv.provider().ListRepos(ctx); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want context.Canceled, got %v", err)
		}
		if strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), ghToken) {
			t.Errorf("message = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListRepos did not return after the cancellation")
	}
}

func TestGitHubNetworkErrorHasNoURLOrToken(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {})
	p := srv.provider()
	srv.Close() // no longer reachable
	_, err := p.ListRepos(context.Background())
	var pe *Error
	if !errors.As(err, &pe) || pe.Kind != KindNetwork {
		t.Fatalf("want KindNetwork, got %v", err)
	}
	if strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), ghToken) {
		t.Errorf("message = %v", err)
	}
}

func TestGitHubDefaultClientHasTimeout(t *testing.T) {
	g := newGitHub(Settings{APIURL: "https://api.github.com"}).(github)
	if g.client.Timeout != httpTimeout || httpTimeout <= 0 {
		t.Errorf("timeout = %v", g.client.Timeout)
	}
}

func TestGitHubRedirectsAreNotFollowed(t *testing.T) {
	var targetHits int
	var auth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		auth = r.Header.Get("Authorization")
		fmt.Fprint(w, "[]")
	}))
	defer target.Close()

	custom := &http.Client{Timeout: 5 * time.Second}
	for _, status := range []int{301, 302, 307, 308} {
		for _, name := range []string{"default client", "client passed in"} {
			t.Run(fmt.Sprintf("%d/%s", status, name), func(t *testing.T) {
				srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
					// different port, different scheme and same host/different
					// path
					w.Header().Set("Location", target.URL+"/repos?secret=hidden")
					w.WriteHeader(status)
				})
				p := srv.provider()
				if name != "default client" {
					p = newGitHub(Settings{Info: Info{Label: "gh"}, APIURL: srv.URL + "/api/v3", Token: ghToken, HTTPClient: custom})
				}
				repos, err := p.ListRepos(context.Background())
				var pe *Error
				if repos != nil || !errors.As(err, &pe) || pe.Kind != KindOther || pe.Status != status {
					t.Fatalf("want KindOther/%d, got %v, %v", status, repos, err)
				}
				if strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), target.URL) {
					t.Errorf("message contains the Location: %v", err)
				}
			})
		}
	}
	if targetHits != 0 || auth != "" {
		t.Errorf("the target got %d requests, Authorization %q", targetHits, auth)
	}
	if custom.CheckRedirect != nil {
		t.Error("the client passed in must not be changed")
	}
}

// bodyRT returns the headers immediately; reading the body fails with readErr
// (if nil, only after the context is cancelled).
type bodyRT struct {
	reading chan struct{}
	readErr error
}

type failingBody struct {
	ctx context.Context
	rt  *bodyRT
}

func (b failingBody) Read([]byte) (int, error) {
	if b.rt.readErr != nil {
		return 0, b.rt.readErr
	}
	close(b.rt.reading)
	<-b.ctx.Done()
	return 0, fmt.Errorf("read https://api.example.com/?token=%s: %w", ghToken, b.ctx.Err())
}
func (failingBody) Close() error { return nil }

func (rt *bodyRT) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Request: req, Body: failingBody{req.Context(), rt}}, nil
}

func TestGitHubBodyReadErrors(t *testing.T) {
	t.Run("abort while reading", func(t *testing.T) {
		rt := &bodyRT{reading: make(chan struct{})}
		p := newGitHub(Settings{Info: Info{Label: "gh"}, APIURL: "https://api.example.com", Token: ghToken, HTTPClient: &http.Client{Transport: rt}})
		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-rt.reading; cancel() }()
		_, err := p.ListRepos(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want context.Canceled, got %v", err)
		}
		if strings.Contains(err.Error(), ghToken) || strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), "JSON") {
			t.Errorf("message = %v", err)
		}
	})
	t.Run("other read error", func(t *testing.T) {
		rt := &bodyRT{readErr: io.ErrUnexpectedEOF}
		p := newGitHub(Settings{Info: Info{Label: "gh"}, APIURL: "https://api.example.com", Token: ghToken, HTTPClient: &http.Client{Transport: rt}})
		_, err := p.ListRepos(context.Background())
		var pe *Error
		if !errors.As(err, &pe) || pe.Kind != KindNetwork || strings.Contains(err.Error(), "JSON") {
			t.Fatalf("want KindNetwork, got %v", err)
		}
	})
}

func TestGitHubLinkHeaderVariants(t *testing.T) {
	cur, _ := url.Parse("https://api.example.com/user/repos?per_page=100")
	api, _ := url.Parse("https://api.example.com")
	tests := []struct {
		name    string
		headers []string
		want    string
		wantErr bool
	}{
		{"no header", nil, "", false},
		{"only last", []string{`<https://api.example.com/x?page=9>; rel="last"`}, "", false},
		{"prev is not next", []string{`<https://api.example.com/x?page=1>; rel="prev"`}, "", false},
		{"several fields", []string{`<https://api.example.com/x?page=1>; rel="prev"`, `<https://api.example.com/x?page=3>; rel="next"`}, "https://api.example.com/x?page=3", false},
		{"relation value with several words", []string{`<https://api.example.com/x?page=4>; rel="foo next"`}, "https://api.example.com/x?page=4", false},
		{"without quotes", []string{`<https://api.example.com/x?page=5>; rel=next`}, "https://api.example.com/x?page=5", false},
		{"parameter before rel", []string{`<https://api.example.com/x?page=6>; title="a, b"; rel="next"`}, "https://api.example.com/x?page=6", false},
		{"upper case", []string{`<https://api.example.com/x?page=7>; REL="NEXT"`}, "https://api.example.com/x?page=7", false},
		{"nextpage is not next", []string{`<https://api.example.com/x?page=8>; rel="nextpage"`}, "", false},
		{"other host", []string{`<https://evil.example/x>; rel="next"`}, "", true},
		{"foreign field after the first", []string{`<https://api.example.com/x?page=1>; rel="prev"`, `<https://evil.example/x>; rel="next"`}, "", true},
	}
	for _, tt := range tests {
		got, err := nextLink(tt.headers, cur, api)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("%s: nextLink = %q, %v; want %q (error %v)", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestGitHubPaginationWithSeparateLinkFields(t *testing.T) {
	var srv *ghFake
	srv = newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			w.Header().Add("Link", `<`+srv.URL+`/api/v3/user/repos?page=9>; rel="last"`)
			w.Header().Add("Link", `<`+srv.URL+`/api/v3/user/repos?page=2>; rel="next"`)
			fmt.Fprint(w, ghJSON("me/a"))
			return
		}
		fmt.Fprint(w, ghJSON("me/b"))
	})
	repos, err := srv.provider().ListRepos(context.Background())
	if err != nil || len(repos) != 2 {
		t.Fatalf("repos = %v, %v", repos, err)
	}
}
