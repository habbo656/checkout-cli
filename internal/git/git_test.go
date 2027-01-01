package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testRunner isolates git from the user's configuration.
func testRunner() *Runner {
	return &Runner{Path: "git", Env: []string{
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
	}}
}

// testGlobal are fixed settings that do not depend on the user's environment.
var testGlobal = []string{
	"-c", "user.name=Test", "-c", "user.email=test@example.com",
	"-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false",
}

func mustRun(t *testing.T, r *Runner, dir, sub string, args ...string) Result {
	t.Helper()
	res, err := r.Run(context.Background(), Command{Dir: dir, GlobalArgs: testGlobal, Subcommand: sub, Args: args})
	if err != nil {
		t.Fatalf("git %s %v: %v", sub, args, err)
	}
	return res
}

// newRepo creates a temporary repo with one commit.
func newRepo(t *testing.T, r *Runner) string {
	t.Helper()
	dir := t.TempDir()
	mustRun(t, r, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, r, dir, "add", "a.txt")
	mustRun(t, r, dir, "commit", "-m", "init")
	return dir
}

// fakeGit creates a shell script as "git".
func fakeGit(t *testing.T, script string) *Runner {
	t.Helper()
	p := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Runner{Path: p}
}

func TestRunSuccessInRepo(t *testing.T) {
	r := testRunner()
	dir := newRepo(t, r)

	res := mustRun(t, r, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if got := strings.TrimSpace(res.Stdout); got != "main" {
		t.Errorf("Stdout = %q, want main", got)
	}
	if res.Stderr != "" || res.ExitCode != 0 {
		t.Errorf("Stderr = %q, ExitCode = %d", res.Stderr, res.ExitCode)
	}

	// The working directory is used.
	res = mustRun(t, r, dir, "rev-parse", "--show-toplevel")
	want, _ := filepath.EvalSymlinks(dir)
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(res.Stdout))
	if got != want {
		t.Errorf("toplevel = %q, want %q", got, want)
	}
}

func TestStdoutAndStderrAreSeparate(t *testing.T) {
	r := fakeGit(t, `echo "out"; echo "err" >&2`)
	res, err := r.Run(context.Background(), Command{Subcommand: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "out\n" || res.Stderr != "err\n" {
		t.Errorf("Stdout = %q, Stderr = %q", res.Stdout, res.Stderr)
	}
}

func TestExitError(t *testing.T) {
	r := testRunner()
	dir := t.TempDir()
	// Prevents git from finding a parent repo.
	r.Env = append(r.Env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))

	res, err := r.Run(context.Background(), Command{Dir: dir, Subcommand: "status"})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError, got %T: %v", err, err)
	}
	if ee.ExitCode != 128 || res.ExitCode != 128 {
		t.Errorf("ExitCode = %d / %d, want 128", ee.ExitCode, res.ExitCode)
	}
	if ee.Subcommand != "status" {
		t.Errorf("Subcommand = %q", ee.Subcommand)
	}
	if got, want := err.Error(), "git status failed (exit code 128)"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !strings.Contains(ee.Details(), "not a git repository") {
		t.Errorf("Details() = %q", ee.Details())
	}
	if !strings.Contains(res.Stderr, "not a git repository") {
		t.Errorf("Result.Stderr = %q", res.Stderr)
	}
}

// Synthetic values in the arguments and the environment must never end up in
// Error(), not even through git's output (which is only in Details()).
func TestErrorNeverContainsArgsEnvOrOutput(t *testing.T) {
	r := testRunner()
	dir := newRepo(t, r)
	const argSecret = "SYNTH-ARG-0123456789abcdef"
	const envSecret = "SYNTH-ENV-0123456789abcdef"

	_, err := r.Run(context.Background(), Command{
		Dir:        dir,
		GlobalArgs: testGlobal,
		Subcommand: "rev-parse",
		Args:       []string{"--verify", argSecret},
		Env: []string{
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraheader",
			"GIT_CONFIG_VALUE_0=Authorization: " + envSecret,
		},
	})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError, got %v", err)
	}
	if got, want := err.Error(), "git rev-parse failed (exit code 128)"; got != want {
		// rev-parse --verify ends with 128 or 1, depending on the version.
		if !strings.HasPrefix(got, "git rev-parse failed (exit code ") {
			t.Errorf("Error() = %q", got)
		}
	}
	for _, secret := range []string{argSecret, envSecret, "Authorization", "extraheader", "fatal", "Needed a single revision"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Error() contains %q: %s", secret, err)
		}
	}
}

func TestExitCodeOne(t *testing.T) {
	r := testRunner()
	dir := newRepo(t, r)
	_, err := r.Run(context.Background(), Command{Dir: dir, GlobalArgs: testGlobal, Subcommand: "rev-parse", Args: []string{"--verify", "does-not-exist"}})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.ExitCode == 0 {
		t.Fatalf("want *ExitError with exit code != 0, got %v", err)
	}
}

func TestGitNotFound(t *testing.T) {
	for name, path := range map[string]string{
		"path":      filepath.Join(t.TempDir(), "no-git"),
		"PATH name": "git-that-surely-does-not-exist",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := (&Runner{Path: path}).Run(context.Background(), Command{Subcommand: "status"})
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("want ErrNotFound, got %v", err)
			}
			var nf *NotFoundError
			if !errors.As(err, &nf) {
				t.Fatalf("want *NotFoundError, got %T", err)
			}
			for _, want := range []string{"git", "not found", "PATH"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("message does not contain %q: %s", want, err)
				}
			}
			if strings.Contains(err.Error(), "no-git") {
				t.Errorf("message gives the path: %s", err)
			}
		})
	}
}

func TestMissingDirIsNotNotFound(t *testing.T) {
	r := testRunner()
	_, err := r.Run(context.Background(), Command{Dir: filepath.Join(t.TempDir(), "missing"), Subcommand: "status"})
	if err == nil {
		t.Fatal("expected an error")
	}
	if errors.Is(err, ErrNotFound) {
		t.Errorf("a missing working directory is not ErrNotFound: %v", err)
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		t.Errorf("a missing working directory is not an ExitError: %v", err)
	}
}

func TestCanceledContext(t *testing.T) {
	r := testRunner()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.Run(ctx, Command{Subcommand: "version"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		t.Errorf("an abort is not an ExitError: %v", err)
	}
}

func TestDeadline(t *testing.T) {
	r := testRunner()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Run(ctx, Command{GlobalArgs: []string{"-c", "alias.slow=!sleep 30"}, Subcommand: "slow"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the abort took %v", d)
	}
}

func TestEnvReachesGit(t *testing.T) {
	r := testRunner()
	r.Env = append(r.Env, "RUNNER_VAR=from-runner", "BOTH=runner")
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", `alias.print=!printf '%s|%s|%s' "$RUNNER_VAR" "$CALL_VAR" "$BOTH"`},
		Subcommand: "print",
		Env:        []string{"CALL_VAR=from-call", "BOTH=call"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "from-runner|from-call|call" {
		t.Errorf("Stdout = %q", res.Stdout)
	}
}

func TestNonInteractiveEnvIsForced(t *testing.T) {
	// Values inherited from the program's environment are silently removed or
	// overwritten.
	t.Setenv("SSH_ASKPASS", "/inherited/ssh-askpass")
	t.Setenv("DISPLAY", ":7")
	t.Setenv("WAYLAND_DISPLAY", "wayland-7")
	t.Setenv("GIT_ASKPASS", "/inherited/git-askpass")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("GIT_PAGER", "less")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("SSH_ASKPASS_REQUIRE", "force")

	r := testRunner()
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", `alias.print=!printf '%s|%s|%s|%s|%s|%s|%s|%s' "$GIT_TERMINAL_PROMPT" "$GIT_PAGER" "$LC_ALL" "$GIT_ASKPASS" "$SSH_ASKPASS_REQUIRE" "${SSH_ASKPASS-UNSET}" "${DISPLAY-UNSET}" "${WAYLAND_DISPLAY-UNSET}"`},
		Subcommand: "print",
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "0|cat|C||never|UNSET|UNSET|UNSET"; res.Stdout != want {
		t.Errorf("Stdout = %q, want %q", res.Stdout, want)
	}
}

// Explicitly set protected variables are an error that gives only the name.
func TestProtectedEnvIsAnError(t *testing.T) {
	names := []string{
		"GIT_TERMINAL_PROMPT", "GIT_PAGER", "LC_ALL", "GIT_ASKPASS",
		"SSH_ASKPASS_REQUIRE", "SSH_ASKPASS", "DISPLAY", "WAYLAND_DISPLAY",
		"GIT_ALLOW_PROTOCOL",
	}
	for _, name := range names {
		for _, where := range []string{"Runner.Env", "Command.Env"} {
			t.Run(name+"/"+where, func(t *testing.T) {
				const value = "synth-secret-value"
				entry := name + "=" + value
				r := testRunner()
				c := Command{Subcommand: "status"}
				if where == "Runner.Env" {
					r.Env = append(r.Env, entry)
				} else {
					c.Env = []string{entry}
				}
				_, err := r.Run(context.Background(), c)
				if !errors.Is(err, ErrProtectedEnv) {
					t.Fatalf("want ErrProtectedEnv, got %v", err)
				}
				if !strings.Contains(err.Error(), name) {
					t.Errorf("message does not give the name: %s", err)
				}
				if strings.Contains(err.Error(), value) {
					t.Errorf("message contains the value: %s", err)
				}
			})
		}
	}
}

func TestInvalidSubcommand(t *testing.T) {
	const secret = "secret-value"
	for _, sub := range []string{"", "Fetch", "fetch --prune", "-c", "1fetch", "--git-dir=" + secret, "https://" + secret, "fetch\n"} {
		_, err := testRunner().Run(context.Background(), Command{Subcommand: sub})
		if !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("Subcommand %q: want ErrInvalidCommand, got %v", sub, err)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("message contains the value: %s", err)
		}
	}
	for _, sub := range []string{"fetch", "ls-remote", "rev-parse", "cat-file"} {
		if !subcommandRe.MatchString(sub) {
			t.Errorf("%q should be valid", sub)
		}
	}
}

// Global options with values (here --git-dir) must never appear as the
// subcommand or end up in error messages.
func TestGlobalOptionValueNeverInError(t *testing.T) {
	const secret = "synth-gitdir-secret"
	_, err := testRunner().Run(context.Background(), Command{
		Dir:        t.TempDir(),
		GlobalArgs: []string{"--git-dir", secret},
		Subcommand: "status",
	})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError, got %v", err)
	}
	if ee.Subcommand != "status" || strings.Contains(err.Error(), secret) {
		t.Errorf("Subcommand = %q, Error() = %s", ee.Subcommand, err)
	}
	if err.Error() != "git status failed (exit code 128)" {
		t.Errorf("Error() = %q", err)
	}
}

func TestOtherEnvIsNotProtected(t *testing.T) {
	r := testRunner()
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", `alias.print=!printf '%s' "$CHECKOUT_CLI_TOKEN"`},
		Subcommand: "print",
		Env:        []string{"CHECKOUT_CLI_TOKEN=synth"},
	})
	if err != nil || res.Stdout != "synth" {
		t.Errorf("Stdout = %q, err = %v", res.Stdout, err)
	}
}

func TestEnglishOutputRegardlessOfLocale(t *testing.T) {
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "de")
	t.Setenv("LC_MESSAGES", "de_DE.UTF-8")
	r := testRunner()
	dir := t.TempDir()
	r.Env = append(r.Env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	res, _ := r.Run(context.Background(), Command{Dir: dir, Subcommand: "status"})
	if !strings.Contains(res.Stderr, "not a git repository") {
		t.Errorf("Stderr is not English: %q", res.Stderr)
	}
}

func TestCredentialsMaskedInStderr(t *testing.T) {
	r := fakeGit(t, `echo "fatal: unable to access 'https://user:p@ss:word@host.example/org/repo.git/': boom" >&2; exit 128`)
	res, err := r.Run(context.Background(), Command{Subcommand: "log"})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("want *ExitError, got %v", err)
	}
	for name, s := range map[string]string{"ExitError.Details": ee.Details(), "Result.Stderr": res.Stderr} {
		for _, secret := range []string{"user", "p@ss", "word"} {
			if strings.Contains(s, secret) {
				t.Errorf("%s contains %q: %s", name, secret, s)
			}
		}
		if !strings.Contains(s, "https://***@host.example/org/repo.git/") {
			t.Errorf("%s: masked URL is missing: %s", name, s)
		}
	}
	if strings.Contains(err.Error(), "boom") || strings.Contains(err.Error(), "host.example") {
		t.Errorf("Error() contains git's output: %s", err)
	}
}

func TestEnvAndArgsNeverInError(t *testing.T) {
	r := fakeGit(t, `echo "fatal: broken" >&2; exit 1`)
	r.Env = []string{"RUNNER_SECRET=secret-runner"}
	_, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", "http.extraheader=Authorization: secret-arg", "--git-dir", "secret-gitdir"},
		Subcommand: "log",
		Args:       []string{"https://secret-url.example"},
		Env:        []string{"GIT_TOKEN=secret-env"},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if err.Error() != "git log failed (exit code 1)" {
		t.Errorf("message = %s", err)
	}
}

func TestMaskCredentials(t *testing.T) {
	tests := []struct{ in, want string }{
		{"no url", "no url"},
		{"https://host/path", "https://host/path"},
		{"https://user:pass@host/path", "https://***@host/path"},
		{"https://token@host/path", "https://***@host/path"},
		{"ssh://git@host:22/x.git", "ssh://***@host:22/x.git"},
		{"a 'https://u:p@h/x' b http://u2:p2@h2", "a 'https://***@h/x' b http://***@h2"},
		{"git@github.com:org/repo.git", "git@github.com:org/repo.git"},
		{"https://host/path?mail=a@b", "https://host/path?mail=a@b"},
		// sub-delims, pct-encoded, unreserved
		{"https://u:pa'ss@host/x", "https://***@host/x"},
		{"'https://u:pa'ss@host/x'", "'https://***@host/x'"},
		{"https://us!er:p$a&s'w(o)r*d+,;=@host/x", "https://***@host/x"},
		{"https://u:p%40ss%2Fword@host/x", "https://***@host/x"},
		{"https://u~._-:p~._-@host/x", "https://***@host/x"},
		{"https://u:p@ss@word@host/x", "https://***@host/x"},
		{"https://u:pass@host", "https://***@host"},
		// invalid characters that git/curl accept anyway
		{`https://u:pa"s<s>{w}|o^r` + "`d@host/x", "https://***@host/x"},
		// password with an apostrophe at the end of the context
		{"fatal: unable to access 'https://x-token:ghp'abc@github.com/o/r.git/': 401", "fatal: unable to access 'https://***@github.com/o/r.git/': 401"},
		// several lines: the whitespace limits the masking
		{"https://u:p@h/x\nmail a@b", "https://***@h/x\nmail a@b"},
	}
	for _, tt := range tests {
		if got := maskCredentials(tt.in); got != tt.want {
			t.Errorf("maskCredentials(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestOriginURL(t *testing.T) {
	r := testRunner()
	dir := newRepo(t, r)

	// Without origin: ExitError with exit code 1.
	_, err := r.OriginURL(context.Background(), dir)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode != 1 {
		t.Fatalf("without origin: err = %v, want ExitError with code 1", err)
	}

	mustRun(t, r, dir, "remote", "add", "origin", "git@example.com:org/foo.git")
	got, err := r.OriginURL(context.Background(), dir)
	if err != nil || got != "git@example.com:org/foo.git" {
		t.Errorf("OriginURL = %q, %v", got, err)
	}
}
