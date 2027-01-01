package git

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// authServer always demands basic authentication and records the Authorization
// headers of the requests.
type authServer struct {
	*httptest.Server
	mu      sync.Mutex
	headers []string
}

func newAuthServer(t *testing.T) *authServer {
	t.Helper()
	s := &authServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		s.mu.Lock()
		s.headers = append(s.headers, req.Header.Get("Authorization"))
		s.mu.Unlock()
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *authServer) authHeaders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, h := range s.headers {
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// Inherited askpass programs and credential helpers must never be called. A
// control call without protection shows that the scenario would otherwise
// really trigger the prompt.
func TestInheritedPromptsAreNotUsed(t *testing.T) {
	srv := newAuthServer(t)
	url := srv.URL + "/repo.git"

	cases := []struct {
		name string
		// setup sets up the mechanism: environment variables (env) and contents
		// of the global config (cfg); script is the marker script.
		setup func(script string) (env []string, cfg string)
	}{
		{"GIT_ASKPASS", func(s string) ([]string, string) { return []string{"GIT_ASKPASS=" + s}, "" }},
		{"SSH_ASKPASS", func(s string) ([]string, string) { return []string{"SSH_ASKPASS=" + s}, "" }},
		{"core.askPass", func(s string) ([]string, string) { return nil, "[core]\n\taskPass = " + s + "\n" }},
		{"credential.helper", func(s string) ([]string, string) {
			return nil, "[credential]\n\thelper = !" + s + "\n"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "marker")
			script := writeScript(t, dir, "prompt.sh", "touch '"+marker+"'\necho x")
			env, cfg := tc.setup(script)
			cfgPath := filepath.Join(dir, "gitconfig")
			if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
				t.Fatal(err)
			}
			base := append([]string{"GIT_CONFIG_GLOBAL=" + cfgPath, "GIT_CONFIG_NOSYSTEM=1", "DISPLAY=:0"}, env...)

			// Control: without protection the mechanism is used.
			ctl := exec.Command("git", "ls-remote", url)
			ctl.Env = append(os.Environ(), base...)
			ctl.Env = append(ctl.Env, "GIT_TERMINAL_PROMPT=0")
			_ = ctl.Run()
			if !exists(marker) {
				t.Skipf("control call does not trigger %s (different git version?)", tc.name)
			}
			_ = os.Remove(marker)

			r := &Runner{Path: "git"}
			// Everything is inherited from the program's environment.
			for _, e := range base {
				k, v, _ := strings.Cut(e, "=")
				t.Setenv(k, v)
			}
			if _, err := r.Run(context.Background(), Command{Subcommand: "ls-remote", Args: []string{url}}); err == nil {
				t.Fatal("expected an error (the server requires a login)")
			}
			if exists(marker) {
				t.Errorf("%s was called", tc.name)
			}
		})
	}
}

// The documented token mechanism: our own helper through the arguments, the
// token through a freely named variable in Env. An inherited helper stays
// unused.
func TestTokenViaCredentialHelper(t *testing.T) {
	srv := newAuthServer(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "system-helper")
	script := writeScript(t, dir, "system.sh", "touch '"+marker+"'")
	cfgPath := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(cfgPath, []byte("[credential]\n\thelper = !"+script+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Path: "git", Env: []string{"GIT_CONFIG_GLOBAL=" + cfgPath, "GIT_CONFIG_NOSYSTEM=1"}}

	const token = "synth-token-123"
	_, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", `credential.helper=!f() { echo username=ci-user; echo "password=$CHECKOUT_CLI_TOKEN"; }; f`},
		Subcommand: "ls-remote",
		Args:       []string{srv.URL + "/repo.git"},
		Env:        []string{"CHECKOUT_CLI_TOKEN=" + token},
	})
	if err == nil {
		t.Fatal("expected an error (the server always answers 401)")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("error contains the token: %s", err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("ci-user:"+token))
	got := srv.authHeaders()
	if len(got) == 0 || got[0] != want {
		t.Errorf("Authorization headers = %v, want %q", got, want)
	}
	if exists(marker) {
		t.Error("inherited credential helper was called")
	}
}

func TestCredentialHelperResetIsFirstArgument(t *testing.T) {
	r := fakeGit(t, `printf '%s|%s|%s|%s|%s' "$1" "$2" "$3" "$4" "$5"`)
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", "credential.helper=!custom"},
		Subcommand: "show",
		Args:       []string{"x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "-c|credential.helper=|-c|credential.helper=!custom|show" {
		t.Errorf("arguments = %q", res.Stdout)
	}
}
