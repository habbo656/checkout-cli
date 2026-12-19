package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const glToken = "glpat-SYNTHETISCHERTOKEN123"

// glProvider baut einen GitLab-Provider gegen den Fake. Die API liegt unter
// einem Unterpfad (https://example.com/gitlab), wie bei einer Installation
// unter einem Pfad.
func (f *ghFake) glProvider(groups ...string) Provider {
	return newGitLab(Settings{
		Info:   Info{Name: "gl", Label: "gl", Protocol: "https"},
		Type:   "gitlab",
		APIURL: f.URL + "/gitlab/api/v4",
		Token:  glToken,
		Groups: groups,
	})
}

func glJSON(paths ...string) string {
	var parts []string
	for _, p := range paths {
		i := strings.LastIndex(p, "/")
		ns, name := p[:i], p[i+1:]
		parts = append(parts, fmt.Sprintf(`{"path":%q,"namespace":{"full_path":%q},"ssh_url_to_repo":"git@h:%s.git","http_url_to_repo":"https://h/%s.git","web_url":"https://h/%s","default_branch":"main","archived":false,"empty_repo":false}`, name, ns, p, p, p))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestGitLabPaginationAndMapping(t *testing.T) {
	var srv *ghFake
	srv = newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			w.Header().Set("Link", fmt.Sprintf(`<%s/gitlab/api/v4/projects?page=2>; rel="next", <%s/gitlab/api/v4/projects?page=3>; rel="last"`, srv.URL, srv.URL))
			fmt.Fprint(w, glJSON("gruppe/a", "gruppe/unter/gruppe/b"))
		case "2":
			w.Header().Set("Link", `</gitlab/api/v4/projects?page=3>; rel="next"`)
			fmt.Fprint(w, glJSON("me/c"))
		case "3":
			fmt.Fprint(w, `[
{"path":"leer","namespace":{"full_path":"me"},"default_branch":null,"archived":true,"empty_repo":true,"forked_from_project":{"id":7}},
{"path":"kein-fork","namespace":{"full_path":"me"},"default_branch":"dev","forked_from_project":null},
{"path":"fork-ohne-upstream","namespace":{"full_path":"me"},"default_branch":"main","mr_default_target_self":false},
{"path":"fork-ziel-self","namespace":{"full_path":"me"},"default_branch":"main","mr_default_target_self":true}]`)
		}
	})
	repos, err := srv.glProvider().ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range repos {
		names = append(names, r.FullName())
	}
	if strings.Join(names, ",") != "gruppe/a,gruppe/unter/gruppe/b,me/c,me/leer,me/kein-fork,me/fork-ohne-upstream,me/fork-ziel-self" {
		t.Fatalf("Repos = %v", names)
	}
	b := repos[1]
	if b.Name != "b" || b.Owner != "gruppe/unter/gruppe" || b.SSHURL != "git@h:gruppe/unter/gruppe/b.git" ||
		b.HTTPSURL != "https://h/gruppe/unter/gruppe/b.git" || b.WebURL != "https://h/gruppe/unter/gruppe/b" ||
		b.DefaultBranch != "main" || b.Archived || b.Fork || b.Empty {
		t.Errorf("Mapping = %+v", b)
	}
	if l := repos[3]; !l.Archived || !l.Fork || !l.Empty || l.DefaultBranch != "" {
		t.Errorf("leeres Fork-Projekt = %+v", l)
	}
	if k := repos[4]; k.Fork || k.DefaultBranch != "dev" {
		t.Errorf("kein Fork = %+v", k)
	}
	// Fork mit nicht einsehbarem Upstream: nur mr_default_target_self vorhanden.
	for _, i := range []int{5, 6} {
		if !repos[i].Fork {
			t.Errorf("%s sollte als Fork gelten", repos[i].FullName())
		}
	}
	got := srv.paths()
	if len(got) != 3 || got[0] != "/gitlab/api/v4/projects?membership=true&per_page=100&simple=false" {
		t.Errorf("Anfragen = %v", got)
	}
}

func TestGitLabGroupsAndDuplicates(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/gitlab/api/v4/groups/team-a/projects":
			fmt.Fprint(w, glJSON("team-a/x", "team-a/shared"))
		case "/gitlab/api/v4/groups/org%2Fteam-b/projects":
			fmt.Fprint(w, glJSON("Team-A/SHARED", "org/team-b/y"))
		default:
			http.NotFound(w, r)
		}
	})
	repos, err := srv.glProvider("team-a", "org/team-b").ListRepos(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range repos {
		names = append(names, r.FullName())
	}
	if strings.Join(names, ",") != "team-a/x,team-a/shared,org/team-b/y" {
		t.Errorf("Repos = %v", names)
	}
	want := []string{
		"/gitlab/api/v4/groups/team-a/projects?include_subgroups=true&with_shared=false&per_page=100",
		"/gitlab/api/v4/groups/org%2Fteam-b/projects?include_subgroups=true&with_shared=false&per_page=100",
	}
	if got := srv.paths(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Anfragen = %v", got)
	}
}

func TestGitLabHeaders(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "[]") })
	if _, err := srv.glProvider().ListRepos(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := srv.reqs[0].Header
	if h.Get("PRIVATE-TOKEN") != glToken || h.Get("User-Agent") != "checkout-cli" || h.Get("Authorization") != "" {
		t.Errorf("Header = %v", h)
	}
	if strings.Contains(srv.reqs[0].URL.String(), glToken) {
		t.Errorf("Token in der URL: %s", srv.reqs[0].URL)
	}
}

func TestGitLabForeignNextLinkIsRejected(t *testing.T) {
	var foreignHits int
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreignHits++
		fmt.Fprint(w, "[]")
	}))
	defer foreign.Close()
	for name, link := range map[string]string{
		"anderer Host":   `<` + foreign.URL + `/projects?page=2>; rel="next"`,
		"anderes Schema": `<https://` + strings.TrimPrefix(foreign.URL, "http://") + `/x>; rel="next"`,
		"anderer Port":   `<http://127.0.0.1:1/x>; rel="next"`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Link", link)
				fmt.Fprint(w, glJSON("me/a"))
			})
			repos, err := srv.glProvider().ListRepos(context.Background())
			if err == nil || repos != nil || !strings.Contains(err.Error(), "anderen Server") || strings.Contains(err.Error(), foreign.URL) {
				t.Fatalf("erwartet Fehler ohne Teilergebnis, bekam %v, %v", repos, err)
			}
			if len(srv.paths()) != 1 {
				t.Errorf("Anfragen = %v", srv.paths())
			}
		})
	}
	if foreignHits != 0 {
		t.Errorf("fremder Server bekam %d Anfragen", foreignHits)
	}
}

func TestGitLabRedirectsAreNotFollowed(t *testing.T) {
	var targetHits int
	var token string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		token = r.Header.Get("PRIVATE-TOKEN")
		fmt.Fprint(w, "[]")
	}))
	defer target.Close()
	for _, status := range []int{301, 302, 307, 308} {
		srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", target.URL+"/projects?secret=geheim")
			w.WriteHeader(status)
		})
		repos, err := srv.glProvider().ListRepos(context.Background())
		var pe *Error
		if repos != nil || !errors.As(err, &pe) || pe.Kind != KindOther || pe.Status != status {
			t.Fatalf("%d: erwartet KindOther, bekam %v, %v", status, repos, err)
		}
		if strings.Contains(err.Error(), "geheim") || strings.Contains(err.Error(), target.URL) {
			t.Errorf("Meldung enthält Location: %v", err)
		}
	}
	if targetHits != 0 || token != "" {
		t.Errorf("Ziel bekam %d Anfragen, Token %q", targetHits, token)
	}
}

func TestGitLabHTTPErrors(t *testing.T) {
	const body = "SYNTH-BODY-GEHEIM " + glToken
	tests := []struct {
		name    string
		status  int
		headers map[string]string
		groups  []string
		kind    Kind
		want    string
	}{
		{"401", 401, nil, nil, KindAuth, "Token ungültig oder abgelaufen"},
		{"403", 403, nil, nil, KindForbidden, "Zugriff verweigert"},
		{"429", 429, map[string]string{"Retry-After": "10"}, nil, KindRateLimit, "erneut versuchen in 10s"},
		{"403 Rate-Limit", 403, map[string]string{"Retry-After": "5"}, nil, KindRateLimit, "Rate-Limit"},
		{"404 Gruppe", 404, nil, []string{"gibts-nicht-gruppe"}, KindNotFound, "Gruppe #1 in groups"},
		{"500", 500, nil, nil, KindServer, "Serverfehler"},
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
			repos, err := srv.glProvider(tt.groups...).ListRepos(context.Background())
			var pe *Error
			if repos != nil || !errors.As(err, &pe) || pe.Kind != tt.kind || pe.Status != tt.status {
				t.Fatalf("erwartet *Error %v/%d, bekam %v, %v", tt.kind, tt.status, repos, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.want) || !strings.Contains(msg, "gl: ") {
				t.Errorf("Meldung = %q, erwartet %q", msg, tt.want)
			}
			for _, leak := range []string{"SYNTH-BODY", glToken, "gibts-nicht-gruppe"} {
				if strings.Contains(msg, leak) {
					t.Errorf("Meldung enthält %q: %s", leak, msg)
				}
			}
		})
	}
}

func TestGitLabErrorOnLaterPageDiscardsPartialResult(t *testing.T) {
	var srv *ghFake
	srv = newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", `<`+srv.URL+`/gitlab/api/v4/projects?page=2>; rel="next"`)
			fmt.Fprint(w, glJSON("me/a"))
			return
		}
		w.WriteHeader(401)
	})
	repos, err := srv.glProvider().ListRepos(context.Background())
	if repos != nil || err == nil {
		t.Fatalf("Fehler ohne Teilergebnis erwartet, bekam %v, %v", repos, err)
	}
}

func TestGitLabInvalidJSON(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>"+glToken) })
	_, err := srv.glProvider().ListRepos(context.Background())
	if err == nil || strings.Contains(err.Error(), glToken) || strings.Contains(err.Error(), "html") {
		t.Errorf("Meldung = %v", err)
	}
}

func TestGitLabContextCancel(t *testing.T) {
	started := make(chan struct{})
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	done := make(chan error, 1)
	go func() { _, err := srv.glProvider().ListRepos(ctx); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), glToken) {
			t.Fatalf("Fehler = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListRepos kehrte nach Abbruch nicht zurück")
	}
}

func TestGitLabBodyReadAbort(t *testing.T) {
	rt := &bodyRT{reading: make(chan struct{})}
	p := newGitLab(Settings{Info: Info{Label: "gl"}, APIURL: "https://example.com/gitlab/api/v4", Token: glToken, HTTPClient: nil})
	p.(gitlab).client.Transport = rt
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-rt.reading; cancel() }()
	_, err := p.ListRepos(ctx)
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), glToken) || strings.Contains(err.Error(), "JSON") {
		t.Fatalf("Fehler = %v", err)
	}
}

func TestGitLabNetworkErrorHasNoURLOrToken(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {})
	p := srv.glProvider()
	srv.Close()
	_, err := p.ListRepos(context.Background())
	var pe *Error
	if !errors.As(err, &pe) || pe.Kind != KindNetwork || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), glToken) {
		t.Fatalf("Fehler = %v", err)
	}
}

// Die API-URL aus base_url mit Unterpfad (https://example.com/gitlab) kommt
// bis zur Anfrage durch.
func TestGitLabSubpathInstallationViaFactory(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, glJSON("me/a")) })
	t.Setenv("CHECKOUT_TEST_TOKEN", glToken)
	p := New(cfgProvider("gitlab", srv.URL+"/gitlab/"), 1)
	repos, err := p.ListRepos(context.Background())
	if err != nil || len(repos) != 1 {
		t.Fatalf("Repos = %v, %v", repos, err)
	}
	if got := srv.paths(); got[0] != "/gitlab/api/v4/projects?membership=true&per_page=100&simple=false" {
		t.Errorf("Anfrage = %v", got)
	}
}
