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

// testRunner isoliert git von der Konfiguration des Nutzers.
func testRunner() *Runner {
	return &Runner{Path: "git", Env: []string{
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
	}}
}

// testGlobal sind feste Einstellungen, die nicht von der Umgebung des Nutzers
// abhängen.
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

// newRepo legt ein temporäres Repo mit einem Commit an.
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

// fakeGit legt ein Shell-Skript als "git" an.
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
		t.Errorf("Stdout = %q, erwartet main", got)
	}
	if res.Stderr != "" || res.ExitCode != 0 {
		t.Errorf("Stderr = %q, ExitCode = %d", res.Stderr, res.ExitCode)
	}

	// Arbeitsverzeichnis wird verwendet.
	res = mustRun(t, r, dir, "rev-parse", "--show-toplevel")
	want, _ := filepath.EvalSymlinks(dir)
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(res.Stdout))
	if got != want {
		t.Errorf("Toplevel = %q, erwartet %q", got, want)
	}
}

func TestStdoutAndStderrAreSeparate(t *testing.T) {
	r := fakeGit(t, `echo "aus"; echo "fehler" >&2`)
	res, err := r.Run(context.Background(), Command{Subcommand: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "aus\n" || res.Stderr != "fehler\n" {
		t.Errorf("Stdout = %q, Stderr = %q", res.Stdout, res.Stderr)
	}
}

func TestExitError(t *testing.T) {
	r := testRunner()
	dir := t.TempDir()
	// Verhindert, dass git ein übergeordnetes Repo findet.
	r.Env = append(r.Env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))

	res, err := r.Run(context.Background(), Command{Dir: dir, Subcommand: "status"})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("erwartet *ExitError, bekam %T: %v", err, err)
	}
	if ee.ExitCode != 128 || res.ExitCode != 128 {
		t.Errorf("ExitCode = %d / %d, erwartet 128", ee.ExitCode, res.ExitCode)
	}
	if ee.Subcommand != "status" {
		t.Errorf("Subcommand = %q", ee.Subcommand)
	}
	if got, want := err.Error(), "git status fehlgeschlagen (Exit-Code 128)"; got != want {
		t.Errorf("Error() = %q, erwartet %q", got, want)
	}
	if !strings.Contains(ee.Details(), "not a git repository") {
		t.Errorf("Details() = %q", ee.Details())
	}
	if !strings.Contains(res.Stderr, "not a git repository") {
		t.Errorf("Result.Stderr = %q", res.Stderr)
	}
}

// Synthetische Werte in Argument und Umgebung dürfen nie in Error() landen,
// auch nicht über git-Ausgabe (die steht nur in Details()).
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
		t.Fatalf("erwartet *ExitError, bekam %v", err)
	}
	if got, want := err.Error(), "git rev-parse fehlgeschlagen (Exit-Code 128)"; got != want {
		// rev-parse --verify endet mit 128 bzw. 1, je nach Version.
		if !strings.HasPrefix(got, "git rev-parse fehlgeschlagen (Exit-Code ") {
			t.Errorf("Error() = %q", got)
		}
	}
	for _, secret := range []string{argSecret, envSecret, "Authorization", "extraheader", "fatal", "Needed a single revision"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Error() enthält %q: %s", secret, err)
		}
	}
}

func TestExitCodeOne(t *testing.T) {
	r := testRunner()
	dir := newRepo(t, r)
	_, err := r.Run(context.Background(), Command{Dir: dir, GlobalArgs: testGlobal, Subcommand: "rev-parse", Args: []string{"--verify", "gibt-es-nicht"}})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.ExitCode == 0 {
		t.Fatalf("erwartet *ExitError mit Exit-Code != 0, bekam %v", err)
	}
}

func TestGitNotFound(t *testing.T) {
	for name, path := range map[string]string{
		"Pfad":      filepath.Join(t.TempDir(), "kein-git"),
		"PATH-Name": "git-gibt-es-bestimmt-nicht",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := (&Runner{Path: path}).Run(context.Background(), Command{Subcommand: "status"})
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("erwartet ErrNotFound, bekam %v", err)
			}
			var nf *NotFoundError
			if !errors.As(err, &nf) {
				t.Fatalf("erwartet *NotFoundError, bekam %T", err)
			}
			for _, want := range []string{"git", "nicht gefunden", "PATH"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Meldung enthält %q nicht: %s", want, err)
				}
			}
			if strings.Contains(err.Error(), "kein-git") {
				t.Errorf("Meldung nennt den Pfad: %s", err)
			}
		})
	}
}

func TestMissingDirIsNotNotFound(t *testing.T) {
	r := testRunner()
	_, err := r.Run(context.Background(), Command{Dir: filepath.Join(t.TempDir(), "fehlt"), Subcommand: "status"})
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	if errors.Is(err, ErrNotFound) {
		t.Errorf("fehlendes Arbeitsverzeichnis ist kein ErrNotFound: %v", err)
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		t.Errorf("fehlendes Arbeitsverzeichnis ist kein ExitError: %v", err)
	}
}

func TestCanceledContext(t *testing.T) {
	r := testRunner()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.Run(ctx, Command{Subcommand: "version"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("erwartet context.Canceled, bekam %v", err)
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		t.Errorf("Abbruch ist kein ExitError: %v", err)
	}
}

func TestDeadline(t *testing.T) {
	r := testRunner()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Run(ctx, Command{GlobalArgs: []string{"-c", "alias.slow=!sleep 30"}, Subcommand: "slow"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("erwartet DeadlineExceeded, bekam %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("Abbruch dauerte %v", d)
	}
}

func TestEnvReachesGit(t *testing.T) {
	r := testRunner()
	r.Env = append(r.Env, "RUNNER_VAR=vom-runner", "BEIDE=runner")
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", `alias.zeigen=!printf '%s|%s|%s' "$RUNNER_VAR" "$CALL_VAR" "$BEIDE"`},
		Subcommand: "zeigen",
		Env:        []string{"CALL_VAR=vom-aufruf", "BEIDE=aufruf"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != "vom-runner|vom-aufruf|aufruf" {
		t.Errorf("Stdout = %q", res.Stdout)
	}
}

func TestNonInteractiveEnvIsForced(t *testing.T) {
	// Geerbte Werte aus der Programmumgebung werden still entfernt bzw.
	// überschrieben.
	t.Setenv("SSH_ASKPASS", "/erbe/ssh-askpass")
	t.Setenv("DISPLAY", ":7")
	t.Setenv("WAYLAND_DISPLAY", "wayland-7")
	t.Setenv("GIT_ASKPASS", "/erbe/git-askpass")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("GIT_PAGER", "less")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("SSH_ASKPASS_REQUIRE", "force")

	r := testRunner()
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", `alias.zeigen=!printf '%s|%s|%s|%s|%s|%s|%s|%s' "$GIT_TERMINAL_PROMPT" "$GIT_PAGER" "$LC_ALL" "$GIT_ASKPASS" "$SSH_ASKPASS_REQUIRE" "${SSH_ASKPASS-UNSET}" "${DISPLAY-UNSET}" "${WAYLAND_DISPLAY-UNSET}"`},
		Subcommand: "zeigen",
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "0|cat|C||never|UNSET|UNSET|UNSET"; res.Stdout != want {
		t.Errorf("Stdout = %q, erwartet %q", res.Stdout, want)
	}
}

// Ausdrücklich gesetzte geschützte Variablen sind ein Fehler, der nur den
// Namen nennt.
func TestProtectedEnvIsAnError(t *testing.T) {
	names := []string{
		"GIT_TERMINAL_PROMPT", "GIT_PAGER", "LC_ALL", "GIT_ASKPASS",
		"SSH_ASKPASS_REQUIRE", "SSH_ASKPASS", "DISPLAY", "WAYLAND_DISPLAY",
		"GIT_ALLOW_PROTOCOL",
	}
	for _, name := range names {
		for _, where := range []string{"Runner.Env", "Command.Env"} {
			t.Run(name+"/"+where, func(t *testing.T) {
				const value = "synth-wert-geheim"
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
					t.Fatalf("erwartet ErrProtectedEnv, bekam %v", err)
				}
				if !strings.Contains(err.Error(), name) {
					t.Errorf("Meldung nennt den Namen nicht: %s", err)
				}
				if strings.Contains(err.Error(), value) {
					t.Errorf("Meldung enthält den Wert: %s", err)
				}
			})
		}
	}
}

func TestInvalidSubcommand(t *testing.T) {
	const secret = "geheimer-wert"
	for _, sub := range []string{"", "Fetch", "fetch --prune", "-c", "1fetch", "--git-dir=" + secret, "https://" + secret, "fetch\n"} {
		_, err := testRunner().Run(context.Background(), Command{Subcommand: sub})
		if !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("Subcommand %q: erwartet ErrInvalidCommand, bekam %v", sub, err)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Meldung enthält den Wert: %s", err)
		}
	}
	for _, sub := range []string{"fetch", "ls-remote", "rev-parse", "cat-file"} {
		if !subcommandRe.MatchString(sub) {
			t.Errorf("%q sollte gültig sein", sub)
		}
	}
}

// Globale Optionen mit Werten (hier --git-dir) dürfen nie als Unterkommando
// erscheinen oder in Fehlermeldungen landen.
func TestGlobalOptionValueNeverInError(t *testing.T) {
	const secret = "synth-gitdir-geheim"
	_, err := testRunner().Run(context.Background(), Command{
		Dir:        t.TempDir(),
		GlobalArgs: []string{"--git-dir", secret},
		Subcommand: "status",
	})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("erwartet *ExitError, bekam %v", err)
	}
	if ee.Subcommand != "status" || strings.Contains(err.Error(), secret) {
		t.Errorf("Subcommand = %q, Error() = %s", ee.Subcommand, err)
	}
	if err.Error() != "git status fehlgeschlagen (Exit-Code 128)" {
		t.Errorf("Error() = %q", err)
	}
}

func TestOtherEnvIsNotProtected(t *testing.T) {
	r := testRunner()
	res, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", `alias.zeigen=!printf '%s' "$CHECKOUT_CLI_TOKEN"`},
		Subcommand: "zeigen",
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
		t.Errorf("Stderr nicht englisch: %q", res.Stderr)
	}
}

func TestCredentialsMaskedInStderr(t *testing.T) {
	r := fakeGit(t, `echo "fatal: unable to access 'https://user:p@ss:wort@host.example/org/repo.git/': boom" >&2; exit 128`)
	res, err := r.Run(context.Background(), Command{Subcommand: "log"})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("erwartet *ExitError, bekam %v", err)
	}
	for name, s := range map[string]string{"ExitError.Details": ee.Details(), "Result.Stderr": res.Stderr} {
		for _, secret := range []string{"user", "p@ss", "wort"} {
			if strings.Contains(s, secret) {
				t.Errorf("%s enthält %q: %s", name, secret, s)
			}
		}
		if !strings.Contains(s, "https://***@host.example/org/repo.git/") {
			t.Errorf("%s: maskierte URL fehlt: %s", name, s)
		}
	}
	if strings.Contains(err.Error(), "boom") || strings.Contains(err.Error(), "host.example") {
		t.Errorf("Error() enthält git-Ausgabe: %s", err)
	}
}

func TestEnvAndArgsNeverInError(t *testing.T) {
	r := fakeGit(t, `echo "fatal: kaputt" >&2; exit 1`)
	r.Env = []string{"RUNNER_SECRET=geheim-runner"}
	_, err := r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", "http.extraheader=Authorization: geheim-arg", "--git-dir", "geheim-gitdir"},
		Subcommand: "log",
		Args:       []string{"https://geheim-url.example"},
		Env:        []string{"GIT_TOKEN=geheim-env"},
	})
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	if err.Error() != "git log fehlgeschlagen (Exit-Code 1)" {
		t.Errorf("Meldung = %s", err)
	}
}

func TestMaskCredentials(t *testing.T) {
	tests := []struct{ in, want string }{
		{"keine url", "keine url"},
		{"https://host/pfad", "https://host/pfad"},
		{"https://user:pass@host/pfad", "https://***@host/pfad"},
		{"https://token@host/pfad", "https://***@host/pfad"},
		{"ssh://git@host:22/x.git", "ssh://***@host:22/x.git"},
		{"a 'https://u:p@h/x' b http://u2:p2@h2", "a 'https://***@h/x' b http://***@h2"},
		{"git@github.com:org/repo.git", "git@github.com:org/repo.git"},
		{"https://host/pfad?mail=a@b", "https://host/pfad?mail=a@b"},
		// sub-delims, pct-encoded, unreserved
		{"https://u:pa'ss@host/x", "https://***@host/x"},
		{"'https://u:pa'ss@host/x'", "'https://***@host/x'"},
		{"https://us!er:p$a&s'w(o)r*d+,;=@host/x", "https://***@host/x"},
		{"https://u:p%40ss%2Fwort@host/x", "https://***@host/x"},
		{"https://u~._-:p~._-@host/x", "https://***@host/x"},
		{"https://u:p@ss@wort@host/x", "https://***@host/x"},
		{"https://u:pass@host", "https://***@host"},
		// ungültige, aber von git/curl akzeptierte Zeichen
		{`https://u:pa"s<s>{w}|o^r` + "`d@host/x", "https://***@host/x"},
		// Passwort mit Apostroph am Ende von Kontext
		{"fatal: unable to access 'https://x-token:ghp'abc@github.com/o/r.git/': 401", "fatal: unable to access 'https://***@github.com/o/r.git/': 401"},
		// Mehrzeilig: der Leerraum begrenzt die Maskierung
		{"https://u:p@h/x\nmail a@b", "https://***@h/x\nmail a@b"},
	}
	for _, tt := range tests {
		if got := maskCredentials(tt.in); got != tt.want {
			t.Errorf("maskCredentials(%q) = %q, erwartet %q", tt.in, got, tt.want)
		}
	}
}

func TestOriginURL(t *testing.T) {
	r := testRunner()
	dir := newRepo(t, r)

	// Ohne origin: ExitError mit Exit-Code 1.
	_, err := r.OriginURL(context.Background(), dir)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode != 1 {
		t.Fatalf("ohne origin: err = %v, erwartet ExitError mit Code 1", err)
	}

	mustRun(t, r, dir, "remote", "add", "origin", "git@example.com:org/foo.git")
	got, err := r.OriginURL(context.Background(), dir)
	if err != nil || got != "git@example.com:org/foo.git" {
		t.Errorf("OriginURL = %q, %v", got, err)
	}
}
