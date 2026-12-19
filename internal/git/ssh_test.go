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
		{"'/pfad mit leerzeichen/ssh' -v", "'/pfad mit leerzeichen/ssh'" + b + " -v"},
		{`"/pfad mit leerzeichen/ssh" -v`, `"/pfad mit leerzeichen/ssh"` + b + " -v"},
		{"ssh\t-v", "ssh" + b + "\t-v"},
		{"ssh -o 'ProxyCommand nc %h %p;'", "ssh" + b + " -o 'ProxyCommand nc %h %p;'"},
		{`ssh -o "ProxyCommand=nc \"x\" | y"`, "ssh" + b + ` -o "ProxyCommand=nc \"x\" | y"`},
		{"ssh -o 'ProxyCommand nc %h %p'", "ssh" + b + " -o 'ProxyCommand nc %h %p'"},
	}
	for _, tt := range tests {
		got, err := withBatchMode(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("withBatchMode(%q) = %q, %v; erwartet %q", tt.in, got, err, tt.want)
		}
	}

	for _, in := range []string{
		"", "   ", "'ssh -v", `"ssh -v`, `"$X/ssh" -v`, "$SSH -v", "`which ssh` -v", `ss\h -v`,
		"FOO=bar ssh -v", "env FOO=bar ssh", "exec ssh -v", "sudo ssh", "time ssh", "! ssh",
		"ssh; echo", "ssh && ls", "ssh | cat", "ssh > /dev/null", "(ssh)", "{ ssh; }", "s*h -v",
		"s~h", "# ssh", "ssh -v; ls", "ssh 'unbeendet", `ssh "unbeendet`, "if true; then ssh; fi", "ssh\nls", "''",
	} {
		if got, err := withBatchMode(in); err == nil {
			t.Errorf("withBatchMode(%q) = %q, Fehler erwartet", in, got)
		}
	}
}

// Bei OpenSSH gewinnt der erste Wert: Ein `-o BatchMode=no` des Nutzers darf
// BatchMode=yes nicht aufheben.
func TestBatchModeWinsOverUserOption(t *testing.T) {
	sshPath, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("ssh nicht installiert")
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
		// ssh -G zeigt die wirksame Konfiguration, ohne zu verbinden.
		out, err := exec.Command("sh", "-c", cmdline+" -G example.invalid").Output()
		if err != nil {
			t.Fatalf("%q: %v", cmdline, err)
		}
		if !strings.Contains(string(out), "\nbatchmode yes\n") {
			t.Errorf("%q: BatchMode nicht wirksam:\n%s", cmdline, grepLine(string(out), "batchmode"))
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

// fakeSSH schreibt seine Argumente in eine Datei und scheitert.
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
			t.Fatalf("erwartet *ExitError (ssh scheitert), bekam %v", err)
		}
		if !strings.HasPrefix(got, "-o BatchMode=yes ") {
			t.Errorf("BatchMode muss direkt hinter dem Programm stehen: %q", got)
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("ssh-Argumente %q enthalten %q nicht", got, w)
			}
		}
		if strings.Index(got, "example.invalid") < strings.Index(got, "BatchMode") {
			t.Errorf("BatchMode muss vor dem Host stehen: %q", got)
		}
	}

	t.Run("GIT_SSH_COMMAND", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("", "GIT_SSH_COMMAND="+fake+" -o BatchMode=no -i /mein/schluessel"), dir, argsFile)
		check(t, got, err, "-o BatchMode=no -i /mein/schluessel")
	})
	t.Run("core.sshCommand", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("[core]\n\tsshCommand = "+fake+" -o BatchMode=no -i /config/schluessel\n"), dir, argsFile)
		check(t, got, err, "-o BatchMode=no -i /config/schluessel")
	})
	t.Run("GIT_SSH_COMMAND hat Vorrang vor core.sshCommand", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("[core]\n\tsshCommand = /gibt/es/nicht\n", "GIT_SSH_COMMAND="+fake), dir, argsFile)
		check(t, got, err)
	})
	t.Run("core.sshCommand hat Vorrang vor GIT_SSH", func(t *testing.T) {
		got, err := lsRemoteSSH(t, r("[core]\n\tsshCommand = "+fake+"\n", "GIT_SSH=/gibt/es/nicht"), dir, argsFile)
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
			t.Fatalf("erwartet ErrSSHSetup, bekam %v", err)
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung enthält %q nicht: %s", want, err)
		}
		var ee *ExitError
		if errors.As(err, &ee) {
			t.Errorf("git darf nicht gestartet worden sein: %v", err)
		}
	}

	t.Run("GIT_SSH", func(t *testing.T) {
		err := run(t, "", "GIT_SSH=/usr/bin/ssh")
		assertSSHError(t, err, "GIT_SSH wird nicht unterstützt")
		assertSSHError(t, err, "GIT_SSH_COMMAND")
	})
	t.Run("komplexes GIT_SSH_COMMAND", func(t *testing.T) {
		err := run(t, "", "GIT_SSH_COMMAND=FOO=geheim ssh -i k")
		assertSSHError(t, err, "nicht eindeutig auswertbar")
		if strings.Contains(err.Error(), "geheim") {
			t.Errorf("Meldung enthält den Wert: %s", err)
		}
	})
	t.Run("komplexes core.sshCommand", func(t *testing.T) {
		assertSSHError(t, run(t, "[core]\n\tsshCommand = env X=1 ssh\n"), "nicht eindeutig auswertbar")
	})
	t.Run("core.sshCommand nicht lesbar", func(t *testing.T) {
		// Kaputte Config: git config scheitert mit einem anderen Code als 1.
		assertSSHError(t, run(t, "[core\n\tsshCommand = ssh\n"), "core.sshCommand konnte nicht gelesen werden")
	})
	t.Run("Unterkommando ohne Remote ist nicht betroffen", func(t *testing.T) {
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
	// Falsches git: Config-Abfrage meldet "nicht gesetzt" (Exit 1), sonst
	// wird GIT_SSH_COMMAND ausgegeben.
	script := `if [ "$1" = config ]; then exit 1; fi; printf '[%s]' "$GIT_SSH_COMMAND"`
	tests := []struct {
		name string
		sub  string
		env  []string
		want string
	}{
		{"Standard", "fetch", nil, "[ssh -o BatchMode=yes]"},
		{"vorhandenes GIT_SSH_COMMAND", "clone", []string{"GIT_SSH_COMMAND=ssh -i k"}, "[ssh -o BatchMode=yes -i k]"},
		{"ls-remote", "ls-remote", nil, "[ssh -o BatchMode=yes]"},
		{"remote", "remote", nil, "[ssh -o BatchMode=yes]"},
		{"pull", "pull", nil, "[ssh -o BatchMode=yes]"},
		{"push", "push", nil, "[ssh -o BatchMode=yes]"},
		{"submodule", "submodule", nil, "[ssh -o BatchMode=yes]"},
		{"Unterkommando ohne Remote", "status", []string{"GIT_SSH_COMMAND=ssh -i k"}, "[ssh -i k]"},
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
				t.Errorf("Stdout = %q, erwartet %q", res.Stdout, tt.want)
			}
		})
	}
}

// Die Auswahl des Netzwerk-Befehls hängt nur von Subcommand ab, nicht von
// Argumenten (auch nicht von globalen Optionen mit Wert).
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

// Ein Abbruch vor oder während der Abfrage von core.sshCommand ist ein
// Kontextfehler, kein ErrSSHSetup.
func TestContextErrorsDuringSSHSetup(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")

	t.Run("bereits abgebrochen", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := testRunner().Run(ctx, Command{Dir: t.TempDir(), Subcommand: "fetch"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("erwartet context.Canceled, bekam %v", err)
		}
		if errors.Is(err, ErrSSHSetup) {
			t.Errorf("Abbruch darf kein ErrSSHSetup sein: %v", err)
		}
	})

	t.Run("Deadline während core.sshCommand-Abfrage", func(t *testing.T) {
		// Falsches git, dessen Config-Abfrage hängt.
		r := fakeGit(t, `if [ "$1" = config ]; then sleep 30; fi`)
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := r.Run(ctx, Command{Subcommand: "fetch"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("erwartet DeadlineExceeded, bekam %v", err)
		}
		if errors.Is(err, ErrSSHSetup) {
			t.Errorf("Abbruch darf kein ErrSSHSetup sein: %v", err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("Abbruch dauerte %v", d)
		}
	})

	t.Run("Abbruch während der Abfrage", func(t *testing.T) {
		r := fakeGit(t, `if [ "$1" = config ]; then sleep 30; fi`)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(300 * time.Millisecond)
			cancel()
		}()
		_, err := r.Run(ctx, Command{Subcommand: "ls-remote"})
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrSSHSetup) {
			t.Fatalf("erwartet context.Canceled ohne ErrSSHSetup, bekam %v", err)
		}
	})
}

func TestTransportHTTPSSkipsSSHSetup(t *testing.T) {
	// GIT_SSH und ein nicht auswertbares GIT_SSH_COMMAND blockieren sonst.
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
		// Der Fake zeigt GIT_SSH_COMMAND aus der Umgebung unverändert.
		want := "-c|credential.helper=|-c|a=b|-c|protocol.allow=never|-c|protocol.https.allow=always|fetch|--prune|"
		if !strings.HasPrefix(res.Stdout, want) {
			t.Errorf("Argumente = %q, erwartet Präfix %q", res.Stdout, want)
		}
		if strings.Contains(res.Stdout, "BatchMode") {
			t.Errorf("SSH-Absicherung darf entfallen: %q", res.Stdout)
		}
		// Ohne Transport scheitert derselbe Aufruf weiter fail-closed.
		_, err = r.Run(context.Background(), Command{Subcommand: "fetch"})
		if !errors.Is(err, ErrSSHSetup) {
			t.Errorf("TransportUnknown: erwartet ErrSSHSetup, bekam %v", err)
		}
		_, err = r.Run(context.Background(), Command{Subcommand: "fetch", Transport: TransportSSH})
		if !errors.Is(err, ErrSSHSetup) {
			t.Errorf("TransportSSH: erwartet ErrSSHSetup, bekam %v", err)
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
		t.Errorf("Argumente = %q", res.Stdout)
	}
}

func TestInvalidTransport(t *testing.T) {
	for _, tr := range []Transport{-1, 3, 99} {
		_, err := testRunner().Run(context.Background(), Command{Subcommand: "status", Transport: tr})
		if !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("Transport %d: erwartet ErrInvalidCommand, bekam %v", tr, err)
		}
	}
}

// `url.<neu>.insteadOf` darf bei TransportHTTPS kein ssh starten, auch nicht
// bei protocol.ssh.allow=always (Config oder GlobalArgs) oder einem geerbten
// GIT_ALLOW_PROTOCOL, das ssh erlaubt.
func TestTransportHTTPSBlocksInsteadOfToSSH(t *testing.T) {
	const url = "https://example.invalid/org/repo.git"
	rewrite := "[url \"ssh://git@example.invalid/\"]\n\tinsteadOf = https://example.invalid/\n"
	cases := []struct {
		name       string
		config     string
		globalArgs []string
		inherited  string // GIT_ALLOW_PROTOCOL aus der Programmumgebung
	}{
		{name: "nur insteadOf", config: rewrite},
		{name: "protocol.ssh.allow in der Config", config: rewrite + "[protocol \"ssh\"]\n\tallow = always\n"},
		{name: "protocol.ssh.allow in GlobalArgs", config: rewrite, globalArgs: []string{"-c", "protocol.ssh.allow=always"}},
		{name: "geerbtes GIT_ALLOW_PROTOCOL", config: rewrite, inherited: "https:ssh"},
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

			// Kontrolle: Mit nur den -c-Flags aus httpsOnlyArgs würde ssh starten
			// (bei "nur insteadOf" nicht, das ist der Normalfall).
			if tc.name != "nur insteadOf" {
				ctl := exec.Command("git", append(append(append([]string{}, httpsOnlyArgs...), tc.globalArgs...), "ls-remote", url)...)
				ctl.Dir = dir
				ctl.Env = append(os.Environ(), env...)
				_ = ctl.Run()
				if !exists(argsFile) {
					t.Skip("Kontrollaufruf startet ssh nicht (andere git-Version?)")
				}
				_ = os.Remove(argsFile)
			}

			r := &Runner{Path: "git", Env: env}
			_, err := r.Run(context.Background(), Command{
				Dir: dir, GlobalArgs: tc.globalArgs, Subcommand: "ls-remote", Args: []string{url}, Transport: TransportHTTPS,
			})
			var ee *ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("erwartet git-Fehler (*ExitError), bekam %v", err)
			}
			if exists(argsFile) {
				t.Error("ssh wurde trotz TransportHTTPS gestartet")
			}
			if !strings.Contains(ee.Details(), "not allowed") {
				t.Errorf("Details = %q, erwartet Hinweis auf nicht erlaubtes Protokoll", ee.Details())
			}
		})
	}

	// Kontrolle der Umschreibung selbst: Mit TransportSSH startet ssh.
	t.Run("Kontrolle TransportSSH", func(t *testing.T) {
		fake, argsFile := fakeSSH(t)
		dir := t.TempDir()
		cfg := filepath.Join(dir, "gitconfig")
		if err := os.WriteFile(cfg, []byte(rewrite), 0o644); err != nil {
			t.Fatal(err)
		}
		r := &Runner{Path: "git", Env: []string{"GIT_CONFIG_GLOBAL=" + cfg, "GIT_CONFIG_NOSYSTEM=1", "GIT_SSH_COMMAND=" + fake}}
		_, err := r.Run(context.Background(), Command{Dir: dir, Subcommand: "ls-remote", Args: []string{url}, Transport: TransportSSH})
		if err == nil || !exists(argsFile) {
			t.Fatalf("ssh wurde nicht gestartet (err = %v)", err)
		}
	})
}

// GIT_ALLOW_PROTOCOL: bei TransportHTTPS verbindlich "https", sonst bleibt ein
// geerbter Wert unverändert.
func TestAllowProtocolEnv(t *testing.T) {
	script := `printf '[%s]' "${GIT_ALLOW_PROTOCOL-UNSET}"`
	tests := []struct {
		name      string
		inherited string
		cmd       Command
		want      string
	}{
		{"HTTPS überschreibt geerbten Wert", "https:ssh", Command{Subcommand: "fetch", Transport: TransportHTTPS}, "[https]"},
		{"HTTPS ohne geerbten Wert", "", Command{Subcommand: "fetch", Transport: TransportHTTPS}, "[https]"},
		{"Unknown lässt geerbten Wert", "https:ssh", Command{Subcommand: "status"}, "[https:ssh]"},
		{"HTTPS ohne Remote lässt geerbten Wert", "https:ssh", Command{Subcommand: "status", Transport: TransportHTTPS}, "[https:ssh]"},
		{"SSH lässt geerbten Wert", "ssh", Command{Subcommand: "status", Transport: TransportSSH}, "[ssh]"},
		{"nichts gesetzt", "", Command{Subcommand: "status"}, "[UNSET]"},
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
				t.Errorf("Stdout = %q, erwartet %q", res.Stdout, tt.want)
			}
		})
	}
}

// Auch Klartext-http ist bei TransportHTTPS verboten.
func TestTransportHTTPSBlocksPlainHTTP(t *testing.T) {
	srv := newAuthServer(t)
	_, err := testRunner().Run(context.Background(), Command{
		Dir: t.TempDir(), Subcommand: "ls-remote", Args: []string{srv.URL + "/repo.git"}, Transport: TransportHTTPS,
	})
	var ee *ExitError
	if !errors.As(err, &ee) || !strings.Contains(ee.Details(), "not allowed") {
		t.Fatalf("erwartet Fehler 'not allowed', bekam %v", err)
	}
	srv.mu.Lock()
	n := len(srv.headers)
	srv.mu.Unlock()
	if n != 0 {
		t.Errorf("Server bekam %d Anfragen, erwartet 0", n)
	}
}

// https funktioniert mit den Einschränkungen, auch mit gesetztem GIT_SSH
// und mit dem Token-Mechanismus.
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
			"-c", "http.sslVerify=false", // nur für das Test-Zertifikat
			"-c", `credential.helper=!f() { echo username=ci-user; echo "password=$CHECKOUT_CLI_TOKEN"; }; f`,
		},
		Subcommand: "ls-remote",
		Args:       []string{srv.URL + "/repo.git"},
		Env:        []string{"CHECKOUT_CLI_TOKEN=synth-token"},
		Transport:  TransportHTTPS,
	})
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("erwartet *ExitError (Server antwortet 401), bekam %v", err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("ci-user:synth-token"))
	mu.Lock()
	defer mu.Unlock()
	if len(got) < 2 || got[len(got)-1] != want {
		t.Errorf("Authorization-Header = %v, erwartet letzter %q", got, want)
	}
}
