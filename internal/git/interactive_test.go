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

// authServer fordert immer Basic-Authentifizierung an und merkt sich die
// Authorization-Header der Anfragen.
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

// Geerbte Askpass-Programme und Credential-Helper dürfen nie aufgerufen
// werden. Ein Kontrollaufruf ohne Schutz zeigt, dass das Szenario die Abfrage
// sonst tatsächlich auslöst.
func TestInheritedPromptsAreNotUsed(t *testing.T) {
	srv := newAuthServer(t)
	url := srv.URL + "/repo.git"

	cases := []struct {
		name string
		// setup richtet den Mechanismus ein: Umgebungsvariablen (env) und
		// Inhalt der globalen Config (cfg); script ist das Marker-Skript.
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

			// Kontrolle: ohne Schutz wird der Mechanismus benutzt.
			ctl := exec.Command("git", "ls-remote", url)
			ctl.Env = append(os.Environ(), base...)
			ctl.Env = append(ctl.Env, "GIT_TERMINAL_PROMPT=0")
			_ = ctl.Run()
			if !exists(marker) {
				t.Skipf("Kontrollaufruf löst %s nicht aus (andere git-Version?)", tc.name)
			}
			_ = os.Remove(marker)

			r := &Runner{Path: "git"}
			// Alles wird aus der Programmumgebung geerbt.
			for _, e := range base {
				k, v, _ := strings.Cut(e, "=")
				t.Setenv(k, v)
			}
			if _, err := r.Run(context.Background(), Command{Subcommand: "ls-remote", Args: []string{url}}); err == nil {
				t.Fatal("Fehler erwartet (Server verlangt Anmeldung)")
			}
			if exists(marker) {
				t.Errorf("%s wurde aufgerufen", tc.name)
			}
		})
	}
}

// Der dokumentierte Token-Mechanismus: eigener Helper über Args, Token über
// eine frei benannte Variable in Env. Ein geerbter Helper bleibt unbenutzt.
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
		t.Fatal("Fehler erwartet (Server antwortet immer 401)")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("Fehler enthält den Token: %s", err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("ci-user:"+token))
	got := srv.authHeaders()
	if len(got) == 0 || got[0] != want {
		t.Errorf("Authorization-Header = %v, erwartet %q", got, want)
	}
	if exists(marker) {
		t.Error("geerbter Credential-Helper wurde aufgerufen")
	}
}

func TestCredentialHelperResetIsFirstArgument(t *testing.T) {
	r := fakeGit(t, `printf '%s|%s|%s|%s|%s' "$1" "$2" "$3" "$4" "$5"`)
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", "credential.helper=!eigener"},
		Subcommand: "show",
		Args:       []string{"x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "-c|credential.helper=|-c|credential.helper=!eigener|show" {
		t.Errorf("Argumente = %q", res.Stdout)
	}
}
