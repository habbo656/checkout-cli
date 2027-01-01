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

// useSSH ersetzt das insteadOf der Fixture durch ein ssh-Programm, das den
// Befehl für den Server lokal im Ordner der Remotes ausführt.
func (f *checkoutFixture) useSSH(t *testing.T) {
	t.Helper()
	ssh := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\nfor last; do :; done\ncd '" + f.remotes + "' && eval \"git ${last#git-}\"\n"
	if err := os.WriteFile(ssh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.g = &git.Runner{Path: "git", Env: append([]string{"GIT_SSH_COMMAND=" + ssh}, gitTestEnv...)}
}

// serveHTTPS liefert die Remotes über https aus, aber nur mit dem Token.
// withToken zählt die Anfragen, die Zugangsdaten enthielten.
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

// commitRemote legt im Remote dir einen weiteren Commit mit b.txt an.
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
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
	if got := originOf(t, clone); got != "git@example.com:grp/r.git" {
		t.Errorf("origin geändert: %q", got)
	}
}

// httpsClone bereitet einen Klon mit https-origin vor, dessen Remote einen
// neuen Commit hat. Der Provider steht auf ssh.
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
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
	if got := originOf(t, clone); got != origin {
		t.Errorf("origin geändert: %q", got)
	}
	if cfg := readTestFile(t, filepath.Join(clone, ".git"), "config"); strings.Contains(cfg, "synth") {
		t.Errorf("Token darf nicht gespeichert werden:\n%s", cfg)
	}
}

func TestCheckoutTokenOnlyForProviderHost(t *testing.T) {
	t.Setenv("CHECKOUT_CLI_TEST_TOKEN", "synth")
	f := newCheckoutFixture(t)
	url, withToken := f.serveHTTPS(t, "synth") // base_url bleibt https://example.com
	httpsClone(t, f, url)

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateFailed {
		t.Errorf("state=%v out=%v; erwartet Fehler ohne Token", it.state, it.out)
	}
	if n := withToken.Load(); n != 0 {
		t.Errorf("fremder Host bekam %d Anfragen mit Zugangsdaten", n)
	}
}

// Maßgeblich ist die URL, die git benutzt: Ein https-origin, den insteadOf auf
// ssh umschreibt, wird mit ssh aktualisiert.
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
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
}

// `git pull` spricht das Remote des aktuellen Branches an. Folgt er einem
// ssh-Remote, während origin https nutzt, braucht der Pull ssh.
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
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
}
