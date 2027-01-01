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

const glToken = "glpat-SYNTHETICTOKEN123"

// glProvider builds a GitLab provider against the fake. The API is under a
// subpath (https://example.com/gitlab), as in an installation under a path.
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
			fmt.Fprint(w, glJSON("group/a", "group/sub/group/b"))
		case "2":
			w.Header().Set("Link", `</gitlab/api/v4/projects?page=3>; rel="next"`)
			fmt.Fprint(w, glJSON("me/c"))
		case "3":
			fmt.Fprint(w, `[
{"path":"empty","namespace":{"full_path":"me"},"default_branch":null,"archived":true,"empty_repo":true,"forked_from_project":{"id":7}},
{"path":"not-a-fork","namespace":{"full_path":"me"},"default_branch":"dev","forked_from_project":null},
{"path":"fork-without-upstream","namespace":{"full_path":"me"},"default_branch":"main","mr_default_target_self":false},
{"path":"fork-target-self","namespace":{"full_path":"me"},"default_branch":"main","mr_default_target_self":true}]`)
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
	if strings.Join(names, ",") != "group/a,group/sub/group/b,me/c,me/empty,me/not-a-fork,me/fork-without-upstream,me/fork-target-self" {
		t.Fatalf("repos = %v", names)
	}
	b := repos[1]
	if b.Name != "b" || b.Owner != "group/sub/group" || b.SSHURL != "git@h:group/sub/group/b.git" ||
		b.HTTPSURL != "https://h/group/sub/group/b.git" || b.WebURL != "https://h/group/sub/group/b" ||
		b.DefaultBranch != "main" || b.Archived || b.Fork || b.Empty {
		t.Errorf("mapping = %+v", b)
	}
	if l := repos[3]; !l.Archived || !l.Fork || !l.Empty || l.DefaultBranch != "" {
		t.Errorf("empty fork project = %+v", l)
	}
	if k := repos[4]; k.Fork || k.DefaultBranch != "dev" {
		t.Errorf("not a fork = %+v", k)
	}
	// Fork whose upstream is not visible: only mr_default_target_self is
	// present.
	for _, i := range []int{5, 6} {
		if !repos[i].Fork {
			t.Errorf("%s should count as a fork", repos[i].FullName())
		}
	}
	got := srv.paths()
	if len(got) != 3 || got[0] != "/gitlab/api/v4/projects?membership=true&per_page=100&simple=false" {
		t.Errorf("requests = %v", got)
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
		t.Errorf("repos = %v", names)
	}
	want := []string{
		"/gitlab/api/v4/groups/team-a/projects?include_subgroups=true&with_shared=false&per_page=100",
		"/gitlab/api/v4/groups/org%2Fteam-b/projects?include_subgroups=true&with_shared=false&per_page=100",
	}
	if got := srv.paths(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %v", got)
	}
}

func TestGitLabHeaders(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "[]") })
	if _, err := srv.glProvider().ListRepos(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := srv.reqs[0].Header
	if h.Get("PRIVATE-TOKEN") != glToken || h.Get("User-Agent") != "checkout-cli" || h.Get("Authorization") != "" {
		t.Errorf("headers = %v", h)
	}
	if strings.Contains(srv.reqs[0].URL.String(), glToken) {
		t.Errorf("token in the URL: %s", srv.reqs[0].URL)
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
		"different host":   `<` + foreign.URL + `/projects?page=2>; rel="next"`,
		"different scheme": `<https://` + strings.TrimPrefix(foreign.URL, "http://") + `/x>; rel="next"`,
		"different port":   `<http://127.0.0.1:1/x>; rel="next"`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Link", link)
				fmt.Fprint(w, glJSON("me/a"))
			})
			repos, err := srv.glProvider().ListRepos(context.Background())
			if err == nil || repos != nil || !strings.Contains(err.Error(), "different server") || strings.Contains(err.Error(), foreign.URL) {
				t.Fatalf("want an error without a partial result, got %v, %v", repos, err)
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
			w.Header().Set("Location", target.URL+"/projects?secret=hidden")
			w.WriteHeader(status)
		})
		repos, err := srv.glProvider().ListRepos(context.Background())
		var pe *Error
		if repos != nil || !errors.As(err, &pe) || pe.Kind != KindOther || pe.Status != status {
			t.Fatalf("%d: want KindOther, got %v, %v", status, repos, err)
		}
		if strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), target.URL) {
			t.Errorf("message contains the Location: %v", err)
		}
	}
	if targetHits != 0 || token != "" {
		t.Errorf("the target got %d requests, token %q", targetHits, token)
	}
}

func TestGitLabHTTPErrors(t *testing.T) {
	const body = "SYNTH-BODY-SECRET " + glToken
	tests := []struct {
		name    string
		status  int
		headers map[string]string
		groups  []string
		kind    Kind
		want    string
	}{
		{"401", 401, nil, nil, KindAuth, "token is invalid or has expired"},
		{"403", 403, nil, nil, KindForbidden, "Access denied"},
		{"429", 429, map[string]string{"Retry-After": "10"}, nil, KindRateLimit, "try again in 10s"},
		{"403 rate limit", 403, map[string]string{"Retry-After": "5"}, nil, KindRateLimit, "Rate limit"},
		{"404 group", 404, nil, []string{"no-such-group"}, KindNotFound, "Group #1 in groups"},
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
			repos, err := srv.glProvider(tt.groups...).ListRepos(context.Background())
			var pe *Error
			if repos != nil || !errors.As(err, &pe) || pe.Kind != tt.kind || pe.Status != tt.status {
				t.Fatalf("want *Error %v/%d, got %v, %v", tt.kind, tt.status, repos, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.want) || !strings.Contains(msg, "gl: ") {
				t.Errorf("message = %q, want %q", msg, tt.want)
			}
			for _, leak := range []string{"SYNTH-BODY", glToken, "no-such-group"} {
				if strings.Contains(msg, leak) {
					t.Errorf("message contains %q: %s", leak, msg)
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
		t.Fatalf("expected an error without a partial result, got %v, %v", repos, err)
	}
}

func TestGitLabInvalidJSON(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>"+glToken) })
	_, err := srv.glProvider().ListRepos(context.Background())
	if err == nil || strings.Contains(err.Error(), glToken) || strings.Contains(err.Error(), "html") {
		t.Errorf("message = %v", err)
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
			t.Fatalf("error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListRepos did not return after the cancellation")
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
		t.Fatalf("error = %v", err)
	}
}

func TestGitLabNetworkErrorHasNoURLOrToken(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) {})
	p := srv.glProvider()
	srv.Close()
	_, err := p.ListRepos(context.Background())
	var pe *Error
	if !errors.As(err, &pe) || pe.Kind != KindNetwork || strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), glToken) {
		t.Fatalf("error = %v", err)
	}
}

// The API URL from a base_url with a subpath (https://example.com/gitlab) makes
// it through to the request.
func TestGitLabSubpathInstallationViaFactory(t *testing.T) {
	srv := newGHFake(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, glJSON("me/a")) })
	t.Setenv("CHECKOUT_TEST_TOKEN", glToken)
	p := New(cfgProvider("gitlab", srv.URL+"/gitlab/"), 1)
	repos, err := p.ListRepos(context.Background())
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos = %v, %v", repos, err)
	}
	if got := srv.paths(); got[0] != "/gitlab/api/v4/projects?membership=true&per_page=100&simple=false" {
		t.Errorf("request = %v", got)
	}
}
