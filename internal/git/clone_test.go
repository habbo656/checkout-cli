package git

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testToken = "synth-token-4711"

// httpsRemote ist ein lokales Remote per https (git http-backend hinter einem
// TLS-Testserver), das nur mit dem Token als Passwort antwortet. Es merkt sich
// die Authorization-Header.
type httpsRemote struct {
	*httptest.Server
	mu      sync.Mutex
	headers []string
}

func newHTTPSRemote(t *testing.T, r *Runner) *httpsRemote {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git --exec-path nicht verfügbar")
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend nicht installiert")
	}

	src := newRepo(t, r)
	root := t.TempDir()
	mustRun(t, r, root, "clone", "--bare", src, "repo.git")

	cgiHandler := &cgi.Handler{
		Path:       backend,
		InheritEnv: []string{"PATH"},
		Env:        []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"},
	}
	s := &httpsRemote{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		auth := req.Header.Get("Authorization")
		s.mu.Lock()
		s.headers = append(s.headers, auth)
		s.mu.Unlock()
		if auth != "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+testToken)) {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		cgiHandler.ServeHTTP(w, req)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *httpsRemote) authHeaders() []string {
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

// httpsTestRunner vertraut dem Test-Zertifikat.
func httpsTestRunner() *Runner {
	r := testRunner()
	r.Env = append(r.Env, "GIT_SSL_NO_VERIFY=true")
	return r
}

func TestCloneLocal(t *testing.T) {
	r := testRunner()
	src := newRepo(t, r)
	start := t.TempDir()

	for _, tr := range []Transport{TransportUnknown, TransportSSH} {
		dir := "klon" + string(rune('0'+tr))
		if err := r.Clone(context.Background(), start, dir, src, tr, Credential{}); err != nil {
			t.Fatalf("Transport %d: %v", tr, err)
		}
		if _, err := os.Stat(filepath.Join(start, dir, "a.txt")); err != nil {
			t.Errorf("Transport %d: Datei fehlt im Klon: %v", tr, err)
		}
		if url, err := r.OriginURL(context.Background(), filepath.Join(start, dir)); err != nil || url != src {
			t.Errorf("origin = %q, %v; erwartet %q", url, err, src)
		}
	}
}

func TestCloneExistingDirFails(t *testing.T) {
	r := testRunner()
	src := newRepo(t, r)
	start := t.TempDir()
	if err := os.MkdirAll(filepath.Join(start, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(start, "x", "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	err := r.Clone(context.Background(), start, "x", src, TransportUnknown, Credential{})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Subcommand != "clone" {
		t.Fatalf("erwartet *ExitError für clone, bekam %v", err)
	}
}

func TestCloneHTTPSTokenNotStored(t *testing.T) {
	r := httpsTestRunner()
	srv := newHTTPSRemote(t, r)
	start := t.TempDir()

	err := r.Clone(context.Background(), start, "klon", srv.URL+"/repo.git", TransportHTTPS, Credential{BaseURL: srv.URL, Token: testToken})
	if err != nil {
		t.Fatalf("Klon: %v", err)
	}
	if _, err := os.Stat(filepath.Join(start, "klon", "a.txt")); err != nil {
		t.Fatalf("Datei fehlt im Klon: %v", err)
	}
	if len(srv.authHeaders()) == 0 {
		t.Error("Server bekam nie den Token")
	}

	// Der Token steht nirgends in .git (Config, Hooks, ...).
	err = filepath.WalkDir(filepath.Join(start, "klon", ".git"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), testToken) {
			t.Errorf("Token steht in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := os.ReadFile(filepath.Join(start, "klon", ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), srv.URL+"/repo.git") || strings.Contains(string(cfg), "helper") {
		t.Errorf(".git/config unerwartet:\n%s", cfg)
	}
}

func TestCloneHTTPSWrongTokenFails(t *testing.T) {
	r := httpsTestRunner()
	srv := newHTTPSRemote(t, r)
	start := t.TempDir()

	err := r.Clone(context.Background(), start, "klon", srv.URL+"/repo.git", TransportHTTPS, Credential{BaseURL: srv.URL, Token: "falsch"})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("erwartet *ExitError, bekam %v", err)
	}
	if _, err := os.Stat(filepath.Join(start, "klon")); err == nil {
		t.Error("Ordner darf nach fehlgeschlagenem Klon nicht bleiben")
	}
}

// Der Token geht nur an den Host des Providers.
func TestCloneHTTPSTokenOnlyForProviderHost(t *testing.T) {
	r := httpsTestRunner()
	srv := newHTTPSRemote(t, r)
	other := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	if other == srv.URL {
		t.Skip("Test-Server nicht unter 127.0.0.1")
	}

	// Provider-Host ist 127.0.0.1, geklont wird von localhost (gleicher Server).
	err := r.Clone(context.Background(), t.TempDir(), "klon", other+"/repo.git", TransportHTTPS, Credential{BaseURL: srv.URL, Token: testToken})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("erwartet *ExitError, bekam %v", err)
	}
	if h := srv.authHeaders(); len(h) != 0 {
		t.Errorf("Token wurde an fremden Host gesendet: %v", h)
	}

	// Kontrolle: Gehört der Host zum Provider, klappt derselbe Klon.
	err = r.Clone(context.Background(), t.TempDir(), "klon", other+"/repo.git", TransportHTTPS, Credential{BaseURL: other, Token: testToken})
	if err != nil {
		t.Errorf("Klon mit passendem Provider-Host: %v", err)
	}
}

func TestCloneHTTPSBadBaseURL(t *testing.T) {
	r := testRunner()
	err := r.Clone(context.Background(), t.TempDir(), "klon", "https://example.com/r.git", TransportHTTPS, Credential{BaseURL: "kaputt", Token: testToken})
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("Fehler ohne Token erwartet, bekam %v", err)
	}
}
