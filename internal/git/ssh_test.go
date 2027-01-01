package git

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWithBatchMode(t *testing.T) {
	const b = " -o BatchMode=yes"
	tests := []struct{ in, want string }{
		{"ssh", "ssh" + b},
		{"ssh -i ~/.ssh/key", "ssh" + b + " -i ~/.ssh/key"},
		{"ssh -o BatchMode=no -i k", "ssh" + b + " -o BatchMode=no -i k"},
		{"  ssh -p 2222", "  ssh" + b + " -p 2222"},
		{"/usr/bin/ssh -F /x/config", "/usr/bin/ssh" + b + " -F /x/config"},
		{"~/bin/ssh -v", "~/bin/ssh" + b + " -v"},
		{"'/path with spaces/ssh' -v", "'/path with spaces/ssh'" + b + " -v"},
		{`"/path with spaces/ssh" -v`, `"/path with spaces/ssh"` + b + " -v"},
		{"ssh\t-v", "ssh" + b + "\t-v"},
		{"ssh -o 'ProxyCommand nc %h %p;'", "ssh" + b + " -o 'ProxyCommand nc %h %p;'"},
		{`ssh -o "ProxyCommand=nc \"x\" | y"`, "ssh" + b + ` -o "ProxyCommand=nc \"x\" | y"`},
		{"ssh -o 'ProxyCommand nc %h %p'", "ssh" + b + " -o 'ProxyCommand nc %h %p'"},
	}
	for _, tt := range tests {
		got, err := withBatchMode(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("withBatchMode(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}

	for _, in := range []string{
		"", "   ", "'ssh -v", `"ssh -v`, `"$X/ssh" -v`, "$SSH -v", "`which ssh` -v", `ss\h -v`,
		"FOO=bar ssh -v", "env FOO=bar ssh", "exec ssh -v", "sudo ssh", "time ssh", "! ssh",
		"ssh; echo", "ssh && ls", "ssh | cat", "ssh > /dev/null", "(ssh)", "{ ssh; }", "s*h -v",
		"s~h", "# ssh", "ssh -v; ls", "ssh 'unterminated", `ssh "unterminated`, "if true; then ssh; fi", "ssh\nls", "''",
	} {
		if got, err := withBatchMode(in); err == nil {
			t.Errorf("withBatchMode(%q) = %q, expected an error", in, got)
		}
	}
}

// In OpenSSH the first value wins: a `-o BatchMode=no` from the user must not
// override BatchMode=yes.
func TestBatchModeWinsOverUserOption(t *testing.T) {
	sshPath, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("ssh not installed")
	}
	for _, base := range []string{
		sshPath + " -o BatchMode=no",
		sshPath + " -o BatchMode=no -o BatchMode=no",
		sshPath + " -F /dev/null -o BatchMode=no",
	} {
		cmdline, err := withBatchMode(base)
		if err != nil {
			t.Fatal(err)
		}
		// ssh -G shows the effective configuration without connecting.
		out, err := exec.Command("sh", "-c", cmdline+" -G example.invalid").Output()
		if err != nil {
			t.Fatalf("%q: %v", cmdline, err)
		}
		if !strings.Contains(string(out), "\nbatchmode yes\n") {
			t.Errorf("%q: BatchMode has no effect:\n%s", cmdline, grepLine(string(out), "batchmode"))
		}
	}
}

func grepLine(s, sub string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			return l
		}
	}
	return ""
}

// fakeSSH writes its arguments to a file and fails.
func fakeSSH(t *testing.T) (script, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script = writeScript(t, dir, "ssh", `echo "$@" > '`+argsFile+`'; exit 255`)
	return script, argsFile
}

func lsRemoteSSH(t *testing.T, r *Runner, dir, argsFile string) (string, error) {
	t.Helper()
	_ = os.Remove(argsFile)
	_, err := r.Run(context.Background(), Command{Dir: dir, Subcommand: "ls-remote", Args: []string{"ssh://git@example.invalid/x.git"}})
	b, _ := os.ReadFile(argsFile)
	return string(b), err
}

func TestSSHBatchModeFirst(t *testing.T) {
	fake, argsFile := fakeSSH(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "gitconfig")
	r := func(content string, env ...string) *Runner {
		if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return &Runner{Path: "git", Env: append([]string{"GIT_CONFIG_GLOBAL=" + cfg, "GIT_CONFIG_NOSYSTEM=1"}, env...)}
	}
	check := func(t *testing.T, got string, err error, want ...string) {
		t.Helper()
		var ee *ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("want *ExitError (ssh fails), got %v", err)
		}
		if !strings.HasPrefix(got, "-o BatchMode=yes ") {
			t.Errorf("BatchMode must come directly after the program: %q", got)
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("ssh arguments %q do not contain %q", got, w)
			}
		}
		if strings.Index(got, "example.invalid") < strings.Index(got, "BatchMode") {
			t.Errorf("BatchMode must come before the host: %q", got)
		}
	}

	t.Run("GIT_SSH_COMMAND", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("", "GIT_SSH_COMMAND="+fake+" -o BatchMode=no -i /my/key"), dir, argsFile)
		check(t, got, err, "-o BatchMode=no -i /my/key")
	})
	t.Run("core.sshCommand", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("[core]\n\tsshCommand = "+fake+" -o BatchMode=no -i /config/key\n"), dir, argsFile)
		check(t, got, err, "-o BatchMode=no -i /config/key")
	})
	t.Run("GIT_SSH_COMMAND takes precedence over core.sshCommand", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("[core]\n\tsshCommand = /does/not/exist\n", "GIT_SSH_COMMAND="+fake), dir, argsFile)
		check(t, got, err)
	})
	t.Run("core.sshCommand takes precedence over GIT_SSH", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("[core]\n\tsshCommand = "+fake+"\n", "GIT_SSH=/does/not/exist"), dir, argsFile)
		check(t, got, err)
	})
}

func TestSSHFailClosed(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "gitconfig")
	run := func(t *testing.T, content string, env ...string) error {
		t.Helper()
		if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		r := &Runner{Path: "git", Env: append([]string{"GIT_CONFIG_GLOBAL=" + cfg, "GIT_CONFIG_NOSYSTEM=1"}, env...)}
		_, err := r.Run(context.Background(), Command{Dir: dir, Subcommand: "fetch"})
		return err
	}
	assertSSHError := func(t *testing.T, err error, want string) {
		t.Helper()
		if !errors.Is(err, ErrSSHSetup) {
			t.Fatalf("want ErrSSHSetup, got %v", err)
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message does not contain %q: %s", want, err)
		}
		var ee *ExitError
		if errors.As(err, &ee) {
			t.Errorf("git must not have been started: %v", err)
		}
	}

	t.Run("GIT_SSH", func(t *testing.T) {
		err := run(t, "", "GIT_SSH=/usr/bin/ssh")
		assertSSHError(t, err, "GIT_SSH is not supported")
		assertSSHError(t, err, "GIT_SSH_COMMAND")
	})
	t.Run("complex GIT_SSH_COMMAND", func(t *testing.T) {
		err := run(t, "", "GIT_SSH_COMMAND=FOO=secret ssh -i k")
		assertSSHError(t, err, "cannot be parsed unambiguously")
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("message contains the value: %s", err)
		}
	})
	t.Run("complex core.sshCommand", func(t *testing.T) {
		assertSSHError(t, run(t, "[core]\n\tsshCommand = env X=1 ssh\n"), "cannot be parsed unambiguously")
	})
	t.Run("core.sshCommand not readable", func(t *testing.T) {
		// Broken config: git config fails with a code other than 1.
		assertSSHError(t, run(t, "[core\n\tsshCommand = ssh\n"), "core.sshCommand could not be read")
	})
	t.Run("subcommand without a remote is not affected", func(t *testing.T) {
		if err := os.WriteFile(cfg, []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		r := &Runner{Path: "git", Env: []string{"GIT_CONFIG_GLOBAL=" + cfg, "GIT_CONFIG_NOSYSTEM=1", "GIT_SSH=/usr/bin/ssh", "GIT_SSH_COMMAND=FOO=x ssh"}}
		_, err := r.Run(context.Background(), Command{Dir: dir, Subcommand: "version"})
		if err != nil {
			t.Errorf("version: %v", err)
		}
	})
}

func TestSSHCommandSelection(t *testing.T) {
	// Fake git: the config query reports "not set" (exit 1), otherwise
	// GIT_SSH_COMMAND is printed.
	script := `if [ "$1" = config ]; then exit 1; fi; printf '[%s]' "$GIT_SSH_COMMAND"`
	tests := []struct {
		name string
		sub  string
		env  []string
		want string
	}{
		{"default", "fetch", nil, "[ssh -o BatchMode=yes]"},
		{"existing GIT_SSH_COMMAND", "clone", []string{"GIT_SSH_COMMAND=ssh -i k"}, "[ssh -o BatchMode=yes -i k]"},
		{"ls-remote", "ls-remote", nil, "[ssh -o BatchMode=yes]"},
		{"remote", "remote", nil, "[ssh -o BatchMode=yes]"},
		{"pull", "pull", nil, "[ssh -o BatchMode=yes]"},
		{"push", "push", nil, "[ssh -o BatchMode=yes]"},
		{"submodule", "submodule", nil, "[ssh -o BatchMode=yes]"},
		{"subcommand without a remote", "status", []string{"GIT_SSH_COMMAND=ssh -i k"}, "[ssh -i k]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GIT_SSH_COMMAND", "")
			t.Setenv("GIT_SSH", "")
			r := fakeGit(t, script)
			r.Env = tt.env
			res, err := r.Run(context.Background(), Command{Subcommand: tt.sub})
			if err != nil {
				t.Fatal(err)
			}
			if res.Stdout != tt.want {
				t.Errorf("Stdout = %q, want %q", res.Stdout, tt.want)
			}
		})
	}
}

// Whether a command counts as a network command depends only on Subcommand, not
// on arguments (not even on global options with a value).
func TestNetworkDecisionUsesOnlySubcommand(t *testing.T) {
	script := `if [ "$1" = config ]; then exit 1; fi; printf '[%s]' "$GIT_SSH_COMMAND"`
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")
	r := fakeGit(t, script)
	res, err := r.Run(context.Background(), Command{GlobalArgs: []string{"--git-dir", "fetch"}, Subcommand: "status", Args: []string{"fetch"}})
	if err != nil || res.Stdout != "[]" {
		t.Errorf("Stdout = %q, err = %v", res.Stdout, err)
	}
	res, err = r.Run(context.Background(), Command{GlobalArgs: []string{"--git-dir", "status"}, Subcommand: "fetch"})
	if err != nil || res.Stdout != "[ssh -o BatchMode=yes]" {
		t.Errorf("Stdout = %q, err = %v", res.Stdout, err)
	}
}

// An abort before or during the query of core.sshCommand is a context error,
// not ErrSSHSetup.
func TestContextErrorsDuringSSHSetup(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")

	t.Run("already cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := testRunner().Run(ctx, Command{Dir: t.TempDir(), Subcommand: "fetch"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want context.Canceled, got %v", err)
		}
		if errors.Is(err, ErrSSHSetup) {
			t.Errorf("an abort must not be ErrSSHSetup: %v", err)
		}
	})

	t.Run("deadline during the core.sshCommand query", func(t *testing.T) {
		// Fake git whose config query hangs.
		r := fakeGit(t, `if [ "$1" = config ]; then sleep 30; fi`)
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := r.Run(ctx, Command{Subcommand: "fetch"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("want DeadlineExceeded, got %v", err)
		}
		if errors.Is(err, ErrSSHSetup) {
			t.Errorf("an abort must not be ErrSSHSetup: %v", err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("the abort took %v", d)
		}
	})

	t.Run("abort during the query", func(t *testing.T) {
		r := fakeGit(t, `if [ "$1" = config ]; then sleep 30; fi`)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(300 * time.Millisecond)
			cancel()
		}()
		_, err := r.Run(ctx, Command{Subcommand: "ls-remote"})
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrSSHSetup) {
			t.Fatalf("want context.Canceled without ErrSSHSetup, got %v", err)
		}
	})
}

func TestTransportHTTPSSkipsSSHSetup(t *testing.T) {
	// GIT_SSH and a GIT_SSH_COMMAND that cannot be parsed would block
	// otherwise.
	for _, env := range [][]string{
		{"GIT_SSH=/usr/bin/ssh"},
		{"GIT_SSH_COMMAND=FOO=x ssh"},
	} {
		r := fakeGit(t, `printf '%s|' "$@"; printf '[%s]' "$GIT_SSH_COMMAND"`)
		r.Env = env
		res, err := r.Run(context.Background(), Command{
			GlobalArgs: []string{"-c", "a=b"},
			Subcommand: "fetch",
			Args:       []string{"--prune"},
			Transport:  TransportHTTPS,
		})
		if err != nil {
			t.Fatalf("%v: %v", env, err)
		}
		// The fake shows GIT_SSH_COMMAND from the environment unchanged.
		want := "-c|credential.helper=|-c|a=b|-c|protocol.allow=never|-c|protocol.https.allow=always|fetch|--prune|"
		if !strings.HasPrefix(res.Stdout, want) {
			t.Errorf("arguments = %q, want prefix %q", res.Stdout, want)
		}
		if strings.Contains(res.Stdout, "BatchMode") {
			t.Errorf("ssh must not be secured here: %q", res.Stdout)
		}
		// Without a transport the same call still fails closed.
		_, err = r.Run(context.Background(), Command{Subcommand: "fetch"})
		if !errors.Is(err, ErrSSHSetup) {
			t.Errorf("TransportUnknown: want ErrSSHSetup, got %v", err)
		}
		_, err = r.Run(context.Background(), Command{Subcommand: "fetch", Transport: TransportSSH})
		if !errors.Is(err, ErrSSHSetup) {
			t.Errorf("TransportSSH: want ErrSSHSetup, got %v", err)
		}
	}
}

func TestTransportHTTPSOnlyAffectsRemoteCommands(t *testing.T) {
	r := fakeGit(t, `printf '%s|' "$@"`)
	res, err := r.Run(context.Background(), Command{Subcommand: "status", Transport: TransportHTTPS})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "-c|credential.helper=|status|" {
		t.Errorf("arguments = %q", res.Stdout)
	}
}

func TestInvalidTransport(t *testing.T) {
	for _, tr := range []Transport{-1, 3, 99} {
		_, err := testRunner().Run(context.Background(), Command{Subcommand: "status", Transport: tr})
		if !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("transport %d: want ErrInvalidCommand, got %v", tr, err)
		}
	}
}

// `url.<new>.insteadOf` must not start ssh with TransportHTTPS, not even with
// protocol.ssh.allow=always (config or GlobalArgs) or an inherited
// GIT_ALLOW_PROTOCOL that allows ssh.
func TestTransportHTTPSBlocksInsteadOfToSSH(t *testing.T) {
	const url = "https://example.invalid/org/repo.git"
	rewrite := "[url \"ssh://git@example.invalid/\"]\n\tinsteadOf = https://example.invalid/\n"
	cases := []struct {
		name       string
		config     string
		globalArgs []string
		inherited  string // GIT_ALLOW_PROTOCOL from the program's environment
	}{
		{name: "only insteadOf", config: rewrite},
		{name: "protocol.ssh.allow in the config", config: rewrite + "[protocol \"ssh\"]\n\tallow = always\n"},
		{name: "protocol.ssh.allow in GlobalArgs", config: rewrite, globalArgs: []string{"-c", "protocol.ssh.allow=always"}},
		{name: "inherited GIT_ALLOW_PROTOCOL", config: rewrite, inherited: "https:ssh"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, argsFile := fakeSSH(t)
			dir := t.TempDir()
			cfg := filepath.Join(dir, "gitconfig")
			if err := os.WriteFile(cfg, []byte(tc.config), 0o644); err != nil {
				t.Fatal(err)
			}
			if tc.inherited != "" {
				t.Setenv("GIT_ALLOW_PROTOCOL", tc.inherited)
			}
			env := []string{"GIT_CONFIG_GLOBAL=" + cfg, "GIT_CONFIG_NOSYSTEM=1", "GIT_SSH_COMMAND=" + fake}

			// Control: with only the -c flags from httpsOnlyArgs, ssh would
			// start (not for "only insteadOf", that is the normal case).
			if tc.name != "only insteadOf" {
				ctl := exec.Command("git", append(append(append([]string{}, httpsOnlyArgs...), tc.globalArgs...), "ls-remote", url)...)
				ctl.Dir = dir
				ctl.Env = append(os.Environ(), env...)
				_ = ctl.Run()
				if !exists(argsFile) {
					t.Skip("control call does not start ssh (different git version?)")
				}
				_ = os.Remove(argsFile)
			}

			r := &Runner{Path: "git", Env: env}
			_, err := r.Run(context.Background(), Command{
				Dir: dir, GlobalArgs: tc.globalArgs, Subcommand: "ls-remote", Args: []string{url}, Transport: TransportHTTPS,
			})
			var ee *ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("want a git error (*ExitError), got %v", err)
			}
			if exists(argsFile) {
				t.Error("ssh was started despite TransportHTTPS")
			}
			if !strings.Contains(ee.Details(), "not allowed") {
				t.Errorf("Details = %q, want a hint about a protocol that is not allowed", ee.Details())
			}
		})
	}

	// Control of the rewrite itself: with TransportSSH, ssh starts.
	t.Run("control TransportSSH", func(t *testing.T) {
		fake, argsFile := fakeSSH(t)
		dir := t.TempDir()
		cfg := filepath.Join(dir, "gitconfig")
		if err := os.WriteFile(cfg, []byte(rewrite), 0o644); err != nil {
			t.Fatal(err)
		}
		r := &Runner{Path: "git", Env: []string{"GIT_CONFIG_GLOBAL=" + cfg, "GIT_CONFIG_NOSYSTEM=1", "GIT_SSH_COMMAND=" + fake}}
		_, err := r.Run(context.Background(), Command{Dir: dir, Subcommand: "ls-remote", Args: []string{url}, Transport: TransportSSH})
		if err == nil || !exists(argsFile) {
			t.Fatalf("ssh was not started (err = %v)", err)
		}
	})
}

// GIT_ALLOW_PROTOCOL: always "https" with TransportHTTPS, otherwise an
// inherited value stays unchanged.
func TestAllowProtocolEnv(t *testing.T) {
	script := `printf '[%s]' "${GIT_ALLOW_PROTOCOL-UNSET}"`
	tests := []struct {
		name      string
		inherited string
		cmd       Command
		want      string
	}{
		{"HTTPS overwrites the inherited value", "https:ssh", Command{Subcommand: "fetch", Transport: TransportHTTPS}, "[https]"},
		{"HTTPS without an inherited value", "", Command{Subcommand: "fetch", Transport: TransportHTTPS}, "[https]"},
		{"Unknown keeps the inherited value", "https:ssh", Command{Subcommand: "status"}, "[https:ssh]"},
		{"HTTPS without a remote keeps the inherited value", "https:ssh", Command{Subcommand: "status", Transport: TransportHTTPS}, "[https:ssh]"},
		{"SSH keeps the inherited value", "ssh", Command{Subcommand: "status", Transport: TransportSSH}, "[ssh]"},
		{"nothing set", "", Command{Subcommand: "status"}, "[UNSET]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GIT_ALLOW_PROTOCOL", tt.inherited)
			if tt.inherited == "" {
				os.Unsetenv("GIT_ALLOW_PROTOCOL")
			}
			res, err := fakeGit(t, script).Run(context.Background(), tt.cmd)
			if err != nil {
				t.Fatal(err)
			}
			if res.Stdout != tt.want {
				t.Errorf("Stdout = %q, want %q", res.Stdout, tt.want)
			}
		})
	}
}

// Plain-text http is forbidden with TransportHTTPS too.
func TestTransportHTTPSBlocksPlainHTTP(t *testing.T) {
	srv := newAuthServer(t)
	_, err := testRunner().Run(context.Background(), Command{
		Dir: t.TempDir(), Subcommand: "ls-remote", Args: []string{srv.URL + "/repo.git"}, Transport: TransportHTTPS,
	})
	var ee *ExitError
	if !errors.As(err, &ee) || !strings.Contains(ee.Details(), "not allowed") {
		t.Fatalf("want error 'not allowed', got %v", err)
	}
	srv.mu.Lock()
	n := len(srv.headers)
	srv.mu.Unlock()
	if n != 0 {
		t.Errorf("the server got %d requests, want 0", n)
	}
}

// https works with the restrictions, even with GIT_SSH set and with the token
// mechanism.
func TestTransportHTTPSWorksWithTokenAndGitSSH(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		got = append(got, req.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	r := testRunner()
	r.Env = append(r.Env, "GIT_SSH=/usr/bin/ssh")
	_, err := r.Run(context.Background(), Command{
		Dir: t.TempDir(),
		GlobalArgs: []string{
			"-c", "http.sslVerify=false", // only for the test certificate
			"-c", `credential.helper=!f() { echo username=ci-user; echo "password=$CHECKOUT_CLI_TOKEN"; }; f`,
		},
		Subcommand: "ls-remote",
		Args:       []string{srv.URL + "/repo.git"},
		Env:        []string{"CHECKOUT_CLI_TOKEN=synth-token"},
		Transport:  TransportHTTPS,
	})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError (the server answers 401), got %v", err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("ci-user:synth-token"))
	mu.Lock()
	defer mu.Unlock()
	if len(got) < 2 || got[len(got)-1] != want {
		t.Errorf("Authorization headers = %v, want %q as the last one", got, want)
	}
}
