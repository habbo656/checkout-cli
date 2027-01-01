package tui

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

// useSSH replaces the fixture's insteadOf with an ssh program that runs the
// command for the server locally in the directory of the remotes.
func (f *checkoutFixture) useSSH(t *testing.T) {
	t.Helper()
	ssh := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\nfor last; do :; done\ncd '" + f.remotes + "' && eval \"git ${last#git-}\"\n"
	if err := os.WriteFile(ssh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.g = &git.Runner{Path: "git", Env: append([]string{"GIT_SSH_COMMAND=" + ssh}, gitTestEnv...)}
}

// serveHTTPS serves the remotes over https, but only with the token. withToken
// counts the requests that contained credentials.
func (f *checkoutFixture) serveHTTPS(t *testing.T, token string) (url string, withToken *atomic.Int32) {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(out)), "git-http-backend"),
		Env:  append([]string{"GIT_PROJECT_ROOT=" + f.remotes, "GIT_HTTP_EXPORT_ALL=1"}, gitTestEnv...),
	}
	withToken = new(atomic.Int32)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, password, ok := r.BasicAuth()
		if ok {
			withToken.Add(1)
		}
		if password != token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.g = &git.Runner{Path: "git", Env: append([]string{"GIT_SSL_NO_VERIFY=true"}, gitTestEnv...)}
	return srv.URL, withToken
}

// commitRemote creates another commit with b.txt in the remote dir.
func commitRemote(t *testing.T, dir string) {
	t.Helper()
	writeTestFile(t, dir, "b.txt", "b\n")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-m", "b")
}

func originOf(t *testing.T, clone string) string {
	t.Helper()
	return strings.TrimSpace(gitIn(t, clone, "config", "--get-all", "remote.origin.url"))
}

func TestCheckoutUpdatesSSHCloneWithProtocolHTTPS(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	clone := f.clone(t, "r")
	commitRemote(t, remote)
	f.useSSH(t)
	f.cfg.Providers[0].Protocol = "https"

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
	if got := originOf(t, clone); got != "git@example.com:grp/r.git" {
		t.Errorf("origin changed: %q", got)
	}
}

// httpsClone prepares a clone with an https origin whose remote has a new
// commit. The provider is set to ssh.
func httpsClone(t *testing.T, f *checkoutFixture, serverURL string) (clone, origin string) {
	t.Helper()
	remote := f.remote(t, "r")
	clone = f.clone(t, "r")
	commitRemote(t, remote)
	e := f.entry("r")
	e.HTTPSURL = serverURL + "/grp/r.git"
	gitIn(t, clone, "remote", "set-url", "origin", e.HTTPSURL)
	if err := config.SaveRepos(f.cfg.WorkDir, []config.Repo{e}); err != nil {
		t.Fatal(err)
	}
	return clone, e.HTTPSURL
}

func TestCheckoutUpdatesHTTPSCloneWithProtocolSSH(t *testing.T) {
	t.Setenv("CHECKOUT_CLI_TEST_TOKEN", "synth")
	f := newCheckoutFixture(t)
	url, _ := f.serveHTTPS(t, "synth")
	f.cfg.Providers[0].BaseURL = url
	clone, origin := httpsClone(t, f, url)

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
	if got := originOf(t, clone); got != origin {
		t.Errorf("origin changed: %q", got)
	}
	if cfg := readTestFile(t, filepath.Join(clone, ".git"), "config"); strings.Contains(cfg, "synth") {
		t.Errorf("the token must not be stored:\n%s", cfg)
	}
}

func TestCheckoutTokenOnlyForProviderHost(t *testing.T) {
	t.Setenv("CHECKOUT_CLI_TEST_TOKEN", "synth")
	f := newCheckoutFixture(t)
	url, withToken := f.serveHTTPS(t, "synth") // base_url stays https://example.com
	httpsClone(t, f, url)

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateFailed {
		t.Errorf("state=%v out=%v; want an error without the token", it.state, it.out)
	}
	if n := withToken.Load(); n != 0 {
		t.Errorf("the other host got %d requests with credentials", n)
	}
}

// What counts is the URL git uses: an https origin that insteadOf rewrites to
// ssh is updated with ssh.
func TestCheckoutTransportFollowsInsteadOf(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	clone := f.clone(t, "r")
	commitRemote(t, remote)
	gitIn(t, clone, "remote", "set-url", "origin", f.entry("r").HTTPSURL)
	f.useSSH(t)
	f.g.Env = append(f.g.Env, "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=url.git@example.com:.insteadOf", "GIT_CONFIG_VALUE_0=https://example.com/")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
}

// `git pull` contacts the remote of the current branch. If that branch follows
// an ssh remote while origin uses https, the pull needs ssh.
func TestCheckoutPullUsesTransportOfBranchRemote(t *testing.T) {
	t.Setenv("CHECKOUT_CLI_TEST_TOKEN", "synth")
	f := newCheckoutFixture(t)
	url, _ := f.serveHTTPS(t, "synth")
	f.cfg.Providers[0].BaseURL = url
	clone, _ := httpsClone(t, f, url)
	branch := strings.TrimSpace(gitIn(t, clone, "symbolic-ref", "--short", "HEAD"))
	gitIn(t, clone, "remote", "add", "fork", "git@example.com:grp/r.git")
	gitIn(t, clone, "config", "branch."+branch+".remote", "fork")
	f.useSSH(t)
	f.g.Env = append(f.g.Env, "GIT_SSL_NO_VERIFY=true")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
}
