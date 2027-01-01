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

// httpsRemote is a local remote over https (git http-backend behind a TLS test
// server) that only answers with the token as password. It records the
// Authorization headers.
type httpsRemote struct {
	*httptest.Server
	mu      sync.Mutex
	headers []string
}

func newHTTPSRemote(t *testing.T, r *Runner) *httpsRemote {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git --exec-path not available")
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend not installed")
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

// httpsTestRunner trusts the test certificate.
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
		dir := "cloned" + string(rune('0'+tr))
		if err := r.Clone(context.Background(), start, dir, src, tr, Credential{}); err != nil {
			t.Fatalf("transport %d: %v", tr, err)
		}
		if _, err := os.Stat(filepath.Join(start, dir, "a.txt")); err != nil {
			t.Errorf("transport %d: file missing in the clone: %v", tr, err)
		}
		if url, err := r.OriginURL(context.Background(), filepath.Join(start, dir)); err != nil || url != src {
			t.Errorf("origin = %q, %v; want %q", url, err, src)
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
		t.Fatalf("want *ExitError for clone, got %v", err)
	}
}

func TestCloneHTTPSTokenNotStored(t *testing.T) {
	r := httpsTestRunner()
	srv := newHTTPSRemote(t, r)
	start := t.TempDir()

	err := r.Clone(context.Background(), start, "cloned", srv.URL+"/repo.git", TransportHTTPS, Credential{BaseURL: srv.URL, Token: testToken})
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(start, "cloned", "a.txt")); err != nil {
		t.Fatalf("file missing in the clone: %v", err)
	}
	if len(srv.authHeaders()) == 0 {
		t.Error("the server never got the token")
	}

	// The token is nowhere in .git (config, hooks, ...).
	err = filepath.WalkDir(filepath.Join(start, "cloned", ".git"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), testToken) {
			t.Errorf("token is in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := os.ReadFile(filepath.Join(start, "cloned", ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), srv.URL+"/repo.git") || strings.Contains(string(cfg), "helper") {
		t.Errorf("unexpected .git/config:\n%s", cfg)
	}
}

func TestCloneHTTPSWrongTokenFails(t *testing.T) {
	r := httpsTestRunner()
	srv := newHTTPSRemote(t, r)
	start := t.TempDir()

	err := r.Clone(context.Background(), start, "cloned", srv.URL+"/repo.git", TransportHTTPS, Credential{BaseURL: srv.URL, Token: "wrong"})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(start, "cloned")); err == nil {
		t.Error("the directory must not remain after a failed clone")
	}
}

// The token only goes to the provider's host.
func TestCloneHTTPSTokenOnlyForProviderHost(t *testing.T) {
	r := httpsTestRunner()
	srv := newHTTPSRemote(t, r)
	other := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	if other == srv.URL {
		t.Skip("test server not at 127.0.0.1")
	}

	// The provider's host is 127.0.0.1, the clone comes from localhost (same
	// server).
	err := r.Clone(context.Background(), t.TempDir(), "cloned", other+"/repo.git", TransportHTTPS, Credential{BaseURL: srv.URL, Token: testToken})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError, got %v", err)
	}
	if h := srv.authHeaders(); len(h) != 0 {
		t.Errorf("token was sent to another host: %v", h)
	}

	// Control: if the host belongs to the provider, the same clone works.
	err = r.Clone(context.Background(), t.TempDir(), "cloned", other+"/repo.git", TransportHTTPS, Credential{BaseURL: other, Token: testToken})
	if err != nil {
		t.Errorf("clone with a matching provider host: %v", err)
	}
}

func TestCloneHTTPSBadBaseURL(t *testing.T) {
	r := testRunner()
	err := r.Clone(context.Background(), t.TempDir(), "cloned", "https://example.com/r.git", TransportHTTPS, Credential{BaseURL: "broken", Token: testToken})
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("expected an error without the token, got %v", err)
	}
}
