package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// updateRunner ist testRunner mit Identität, damit stash und rebase committen
// können.
func updateRunner() *Runner {
	r := testRunner()
	r.Env = append(r.Env,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	return r
}

// newClone legt ein Remote (newRepo) und einen Klon davon an.
func newClone(t *testing.T, r *Runner) (remote, clone string) {
	t.Helper()
	remote = newRepo(t, r)
	start := t.TempDir()
	if err := r.Clone(context.Background(), start, "klon", remote, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	return remote, filepath.Join(start, "klon")
}

// commitFile schreibt eine Datei und committet sie.
func commitFile(t *testing.T, r *Runner, dir, name, content string) {
	t.Helper()
	writeFile(t, dir, name, content)
	mustRun(t, r, dir, "add", name)
	mustRun(t, r, dir, "commit", "-m", "change "+name)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func stashCount(t *testing.T, r *Runner, dir string) int {
	t.Helper()
	out := strings.TrimSpace(mustRun(t, r, dir, "stash", "list").Stdout)
	if out == "" {
		return 0
	}
	return len(strings.Split(out, "\n"))
}

func TestCurrentBranch(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	ctx := context.Background()

	if b, err := r.CurrentBranch(ctx, clone); err != nil || b != "main" {
		t.Fatalf("CurrentBranch = %q, %v; erwartet main", b, err)
	}
	mustRun(t, r, clone, "checkout", "-b", "feature/x")
	if b, err := r.CurrentBranch(ctx, clone); err != nil || b != "feature/x" {
		t.Fatalf("CurrentBranch = %q, %v; erwartet feature/x", b, err)
	}
}

func TestCurrentBranchDetachedHEAD(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "--detach")

	b, err := r.CurrentBranch(context.Background(), clone)
	if !errors.Is(err, ErrDetachedHEAD) || b != "" {
		t.Fatalf("CurrentBranch = %q, %v; erwartet ErrDetachedHEAD", b, err)
	}
}

func TestCurrentBranchNoRepoIsError(t *testing.T) {
	r := updateRunner()
	_, err := r.CurrentBranch(context.Background(), t.TempDir())
	if err == nil || errors.Is(err, ErrDetachedHEAD) {
		t.Fatalf("anderer Fehler erwartet, bekam %v", err)
	}
}

func TestDefaultBranch(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)

	if b, err := r.DefaultBranch(context.Background(), clone); err != nil || b != "main" {
		t.Fatalf("DefaultBranch = %q, %v; erwartet main", b, err)
	}
}

func TestDefaultBranchMissingOriginHEAD(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)

	mustRun(t, r, clone, "remote", "set-head", "origin", "--delete")
	if b, err := r.DefaultBranch(ctx, clone); !errors.Is(err, ErrNoDefaultBranch) || b != "" {
		t.Errorf("DefaultBranch = %q, %v; erwartet ErrNoDefaultBranch", b, err)
	}

	// Auch ohne origin.
	if _, err := r.DefaultBranch(ctx, remote); !errors.Is(err, ErrNoDefaultBranch) {
		t.Errorf("ohne origin: %v; erwartet ErrNoDefaultBranch", err)
	}
}

// Zeigt origin/HEAD nicht auf einen Branch von origin, ist der Default-Branch
// unbekannt; ein falscher Name würde ihn ungeschützt lassen.
func TestDefaultBranchOutsideOrigin(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/main")

	if b, err := r.DefaultBranch(context.Background(), clone); !errors.Is(err, ErrNoDefaultBranch) || b != "" {
		t.Errorf("DefaultBranch = %q, %v; erwartet ErrNoDefaultBranch", b, err)
	}
}

func TestFetchRefreshesOriginHEAD(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)

	// Das Remote wechselt seinen Default-Branch auf develop.
	mustRun(t, r, remote, "checkout", "-b", "develop")
	commitFile(t, r, remote, "d.txt", "d\n")

	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "develop" {
		t.Fatalf("DefaultBranch = %q, %v; erwartet develop", b, err)
	}

	// Fehlendes origin/HEAD wird durch Fetch wieder angelegt.
	mustRun(t, r, clone, "remote", "set-head", "origin", "--delete")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "develop" {
		t.Fatalf("DefaultBranch = %q, %v; erwartet develop", b, err)
	}
}

// Folgt der aktuelle Branch einem anderen Remote, holt Fetch trotzdem origin.
func TestFetchUsesOriginWhenBranchTracksOtherRemote(t *testing.T) {
	r := updateRunner()
	remote, clone := newClone(t, r)
	mustRun(t, r, clone, "remote", "add", "other", newRepo(t, r))
	mustRun(t, r, clone, "fetch", "other")
	mustRun(t, r, clone, "checkout", "-b", "feature", "--track", "other/main")

	commitFile(t, r, remote, "b.txt", "b\n")
	want := mustRun(t, r, remote, "rev-parse", "main").Stdout

	if err := r.Fetch(context.Background(), clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if got := mustRun(t, r, clone, "rev-parse", "refs/remotes/origin/main").Stdout; got != want {
		t.Errorf("origin/main = %q; erwartet %q", got, want)
	}
}

func TestFetchFailureIsExitError(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gibt-es-nicht"))

	err := r.Fetch(context.Background(), clone, TransportUnknown, Credential{})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Subcommand != "fetch" {
		t.Fatalf("erwartet *ExitError für fetch, bekam %v", err)
	}
}

func TestHasChanges(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)

	has := func(want bool, msg string) {
		t.Helper()
		got, err := r.HasChanges(ctx, clone)
		if err != nil || got != want {
			t.Errorf("%s: HasChanges = %v, %v; erwartet %v", msg, got, err, want)
		}
	}
	has(false, "sauber")
	writeFile(t, clone, "neu.txt", "n\n")
	has(false, "nur unversionierte Datei")
	writeFile(t, clone, "a.txt", "geändert\n")
	has(true, "geänderte Datei")
	mustRun(t, r, clone, "add", "a.txt")
	has(true, "gestagte Änderung")
}

func TestCheckout(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "feature")

	if err := r.Checkout(ctx, clone, "main"); err != nil {
		t.Fatal(err)
	}
	if b, _ := r.CurrentBranch(ctx, clone); b != "main" {
		t.Errorf("Branch = %q; erwartet main", b)
	}

	// Branch nur auf dem Remote: git legt den lokalen Branch an.
	mustRun(t, r, remote, "branch", "nur-remote")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Checkout(ctx, clone, "nur-remote"); err != nil {
		t.Fatal(err)
	}
	if b, _ := r.CurrentBranch(ctx, clone); b != "nur-remote" {
		t.Errorf("Branch = %q; erwartet nur-remote", b)
	}

	if err := r.Checkout(ctx, clone, "gibt-es-nicht"); err == nil {
		t.Error("Fehler für unbekannten Branch erwartet")
	}
}

func TestStashAndPop(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "geändert\n")

	stash, err := r.Stash(ctx, clone)
	if err != nil || stash == "" {
		t.Fatalf("Stash = %q, %v", stash, err)
	}
	if has, _ := r.HasChanges(ctx, clone); has || readFile(t, clone, "a.txt") != "a\n" {
		t.Error("nach Stash muss das Verzeichnis sauber sein")
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Fatalf("Stashes = %d; erwartet 1", n)
	}

	if err := r.StashPop(ctx, clone, stash); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, clone, "a.txt"); got != "geändert\n" {
		t.Errorf("a.txt = %q nach Pop", got)
	}
	if n := stashCount(t, r, clone); n != 0 {
		t.Errorf("Stashes = %d nach Pop; erwartet 0", n)
	}
}

func TestStashPopConflict(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)

	writeFile(t, clone, "a.txt", "stash\n")
	stash, err := r.Stash(ctx, clone)
	if err != nil || stash == "" {
		t.Fatalf("Stash = %q, %v", stash, err)
	}
	commitFile(t, r, clone, "a.txt", "commit\n")

	err = r.StashPop(ctx, clone, stash)
	var ee *ExitError
	if !errors.Is(err, ErrConflict) || !errors.As(err, &ee) || ee.Subcommand != "stash" {
		t.Fatalf("erwartet ErrConflict mit *ExitError, bekam %v", err)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("Stashes = %d nach Konflikt; erwartet 1", n)
	}
	if !strings.Contains(readFile(t, clone, "a.txt"), "<<<<<<<") {
		t.Error("Konfliktmarkierungen erwartet")
	}

	if err := r.DiscardConflict(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if has, _ := r.HasChanges(ctx, clone); has {
		t.Error("nach DiscardConflict muss das Verzeichnis sauber sein")
	}
	if got := readFile(t, clone, "a.txt"); got != "commit\n" {
		t.Errorf("a.txt = %q; erwartet den Commit-Stand", got)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("Stashes = %d nach DiscardConflict; erwartet 1", n)
	}
}

// Ohne den eigenen Stash wird kein fremder angefasst.
func TestStashPopMissing(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "fremd\n")
	if _, err := r.Stash(ctx, clone); err != nil {
		t.Fatal(err)
	}

	err := r.StashPop(ctx, clone, strings.Repeat("0", 40))
	if !errors.Is(err, ErrStashMissing) || errors.Is(err, ErrConflict) {
		t.Fatalf("ErrStashMissing erwartet, bekam %v", err)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("Stashes = %d; der fremde Stash muss bleiben", n)
	}
}

// StashPop trifft den eigenen Stash, auch wenn ein neuerer darüber liegt.
func TestStashPopBelowNewer(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "eigen\n")
	stash, err := r.Stash(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, clone, "a.txt", "neuer\n")
	if _, err := r.Stash(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if err := r.StashPop(ctx, clone, stash); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, clone, "a.txt"); got != "eigen\n" {
		t.Errorf("a.txt = %q; erwartet den eigenen Stash", got)
	}
}

// Ohne stashbare Änderungen meldet Stash "" statt eines älteren Stashes.
func TestStashNothing(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "alt\n")
	if _, err := r.Stash(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if stash, err := r.Stash(ctx, clone); err != nil || stash != "" {
		t.Errorf("Stash = %q, %v; erwartet leer", stash, err)
	}
}

func TestPull(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "b.txt", "b\n")

	if err := r.Pull(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q nach Pull", got)
	}
}

func TestPullAutostash(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "b.txt", "b\n")
	writeFile(t, clone, "a.txt", "lokal\n")

	if err := r.Pull(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if readFile(t, clone, "b.txt") != "b\n" || readFile(t, clone, "a.txt") != "lokal\n" {
		t.Error("Pull muss b.txt holen und die lokale Änderung behalten")
	}
	if n := stashCount(t, r, clone); n != 0 {
		t.Errorf("Stashes = %d; erwartet 0", n)
	}
}

func TestPullRebaseConflict(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "a.txt", "remote\n")
	commitFile(t, r, clone, "a.txt", "lokal\n")

	err := r.Pull(ctx, clone, TransportUnknown, Credential{})
	var ee *ExitError
	if !errors.Is(err, ErrConflict) || !errors.As(err, &ee) || ee.Subcommand != "pull" {
		t.Fatalf("erwartet ErrConflict mit *ExitError für pull, bekam %v", err)
	}
	// Der Rebase wird nicht abgebrochen.
	gitDir := strings.TrimSpace(mustRun(t, r, clone, "rev-parse", "--git-path", "rebase-merge").Stdout)
	if _, statErr := os.Stat(filepath.Join(clone, gitDir)); statErr != nil {
		t.Errorf("Rebase sollte noch laufen: %v", statErr)
	}
}

// Schlägt das Zurückholen des Autostash fehl, endet git ohne Fehler; der
// Konflikt wird trotzdem gemeldet, die Änderungen bleiben im Stash.
func TestPullAutostashConflict(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "a.txt", "remote\n")
	writeFile(t, clone, "a.txt", "lokal\n")

	err := r.Pull(ctx, clone, TransportUnknown, Credential{})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("erwartet ErrConflict, bekam %v", err)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("Stashes = %d; erwartet 1", n)
	}
}

func TestPullFailureIsNoConflict(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gibt-es-nicht"))

	err := r.Pull(context.Background(), clone, TransportUnknown, Credential{})
	var ee *ExitError
	if err == nil || errors.Is(err, ErrConflict) || !errors.As(err, &ee) {
		t.Fatalf("*ExitError ohne ErrConflict erwartet, bekam %v", err)
	}
}

// recordingGit ist ein "git", das jeden Aufruf (Argumente und relevante
// Umgebung) an eine Datei anhängt. `config --get core.sshCommand` meldet
// "nicht gesetzt".
func recordingGit(t *testing.T) (r *Runner, record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	script := `[ "$1" = config ] && exit 1` + "\n" +
		`echo "--- $*" >> '` + record + "'\n" +
		`env | grep -E '^(GIT_ALLOW_PROTOCOL|GIT_SSH_COMMAND|CHECKOUT_CLI_TOKEN)=' >> '` + record + "'\n"
	return fakeGit(t, script), record
}

// Fetch und Pull setzen den Transport; bei unbekanntem Transport bleibt es bei
// TransportUnknown (ssh abgesichert, keine https-Beschränkung, kein Token).
func TestFetchPullTransport(t *testing.T) {
	cred := Credential{BaseURL: "https://example.com", Token: "synth"}
	ops := map[string]func(*Runner, string, Transport, Credential) error{
		"fetch": func(r *Runner, dir string, tr Transport, c Credential) error {
			return r.Fetch(context.Background(), dir, tr, c)
		},
		"pull": func(r *Runner, dir string, tr Transport, c Credential) error {
			return r.Pull(context.Background(), dir, tr, c)
		},
	}

	for name, op := range ops {
		for _, tc := range []struct {
			tr        Transport
			https     bool
			sshGuards bool
		}{
			{TransportUnknown, false, true},
			{TransportSSH, false, true},
			{TransportHTTPS, true, false},
		} {
			r, record := recordingGit(t)
			if err := op(r, t.TempDir(), tc.tr, cred); err != nil {
				t.Fatalf("%s, Transport %d: %v", name, tc.tr, err)
			}
			b, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			got := string(b)
			if has := strings.Contains(got, "GIT_ALLOW_PROTOCOL=https"); has != tc.https {
				t.Errorf("%s, Transport %d: GIT_ALLOW_PROTOCOL=https vorhanden = %v:\n%s", name, tc.tr, has, got)
			}
			if has := strings.Contains(got, "GIT_SSH_COMMAND=ssh -o BatchMode=yes"); has != tc.sshGuards {
				t.Errorf("%s, Transport %d: BatchMode vorhanden = %v:\n%s", name, tc.tr, has, got)
			}
			if has := strings.Contains(got, "CHECKOUT_CLI_TOKEN=synth"); has != tc.https {
				t.Errorf("%s, Transport %d: Token vorhanden = %v:\n%s", name, tc.tr, has, got)
			}
			if has := strings.Contains(got, "credential.https://example.com.helper="); has != tc.https {
				t.Errorf("%s, Transport %d: Helper vorhanden = %v:\n%s", name, tc.tr, has, got)
			}
			if name == "fetch" && !strings.Contains(got, "--- -c credential.helper=") {
				t.Errorf("fetch: Aufruf erwartet:\n%s", got)
			}
			if name == "fetch" && !strings.Contains(got, "remote set-head origin --auto") {
				t.Errorf("fetch: set-head erwartet:\n%s", got)
			}
			if strings.Count(got, "synth") != strings.Count(got, "CHECKOUT_CLI_TOKEN=synth") {
				t.Errorf("%s: Token darf nur in der Umgebung stehen:\n%s", name, got)
			}
		}
	}
}

func TestFetchPullHTTPSTokenNotStored(t *testing.T) {
	r := httpsTestRunner()
	r.Env = append(r.Env,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	srv := newHTTPSRemote(t, r)
	ctx := context.Background()
	cred := Credential{BaseURL: srv.URL, Token: testToken}
	start := t.TempDir()
	if err := r.Clone(ctx, start, "klon", srv.URL+"/repo.git", TransportHTTPS, cred); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(start, "klon")

	before := len(srv.authHeaders())
	if err := r.Fetch(ctx, clone, TransportHTTPS, cred); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	afterFetch := len(srv.authHeaders())
	if afterFetch == before {
		t.Error("Fetch hat den Token nie gesendet")
	}
	if err := r.Pull(ctx, clone, TransportHTTPS, cred); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if len(srv.authHeaders()) == afterFetch {
		t.Error("Pull hat den Token nie gesendet")
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("DefaultBranch = %q, %v; erwartet main", b, err)
	}

	err := filepath.WalkDir(filepath.Join(clone, ".git"), func(p string, d os.DirEntry, err error) error {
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
	if cfg := readFile(t, filepath.Join(clone, ".git"), "config"); strings.Contains(cfg, "helper") {
		t.Errorf(".git/config unerwartet:\n%s", cfg)
	}

	// Ohne gültigen Token schlagen beide fehl.
	bad := Credential{BaseURL: srv.URL, Token: "falsch"}
	var ee *ExitError
	if err := r.Fetch(ctx, clone, TransportHTTPS, bad); !errors.As(err, &ee) {
		t.Errorf("Fetch mit falschem Token: erwartet *ExitError, bekam %v", err)
	}
	if err := r.Pull(ctx, clone, TransportHTTPS, bad); !errors.As(err, &ee) {
		t.Errorf("Pull mit falschem Token: erwartet *ExitError, bekam %v", err)
	}
}

func TestHead(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	ctx := context.Background()

	before, err := r.Head(ctx, clone)
	if err != nil || len(before) != 40 {
		t.Fatalf("Head = %q, %v; erwartet SHA", before, err)
	}
	commitFile(t, r, clone, "b.txt", "b\n")
	after, err := r.Head(ctx, clone)
	if err != nil || after == before || len(after) != 40 {
		t.Fatalf("Head nach Commit = %q, %v; erwartet neue SHA", after, err)
	}

	empty := t.TempDir()
	mustRun(t, r, empty, "init")
	if h, err := r.Head(ctx, empty); err != nil || h != "" {
		t.Errorf("Head im leeren Repo = %q, %v; erwartet \"\" ohne Fehler", h, err)
	}
}

// newEmptyClone legt ein Remote ohne Commits und einen Klon davon an.
func newEmptyClone(t *testing.T, r *Runner) (remote, clone string) {
	t.Helper()
	remote = t.TempDir()
	mustRun(t, r, remote, "init", "-b", "main")
	start := t.TempDir()
	if err := r.Clone(context.Background(), start, "klon", remote, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	return remote, filepath.Join(start, "klon")
}

func TestFetchEmptyRemote(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newEmptyClone(t, r)

	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); !errors.Is(err, ErrEmptyRemote) {
		t.Fatalf("Fetch = %v; erwartet ErrEmptyRemote", err)
	}

	commitFile(t, r, remote, "a.txt", "a\n")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatalf("Fetch nach dem ersten Commit: %v", err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("DefaultBranch = %q, %v; erwartet main", b, err)
	}
}

// Hat das Remote Branches, bleibt ein Fehler von set-head ein Fehler, auch wenn
// git denselben Text wie beim leeren Remote ausgibt.
func TestFetchReportsOtherSetHeadErrors(t *testing.T) {
	r := updateRunner()
	remote, clone := newClone(t, r)
	mustRun(t, r, remote, "symbolic-ref", "HEAD", "refs/heads/gibt-es-nicht")

	err := r.Fetch(context.Background(), clone, TransportUnknown, Credential{})
	var ee *ExitError
	if errors.Is(err, ErrEmptyRemote) || !errors.As(err, &ee) || ee.Subcommand != "remote" {
		t.Fatalf("erwartet *ExitError für remote, bekam %v", err)
	}
}

// Lässt sich nach einem Fehler von set-head nicht klären, ob das Remote leer
// ist, wird der Fehler von set-head gemeldet.
func TestFetchReportsSetHeadErrorWhenRemoteIsUnreachable(t *testing.T) {
	r := fakeGit(t, `for a in "$@"; do case "$a" in set-head|ls-remote) exit 1;; esac; done`)

	err := r.Fetch(context.Background(), t.TempDir(), TransportHTTPS, Credential{})
	var ee *ExitError
	if errors.Is(err, ErrEmptyRemote) || !errors.As(err, &ee) || ee.Subcommand != "remote" {
		t.Fatalf("erwartet *ExitError für remote, bekam %v", err)
	}
}

// Der Wechsel auf den ersten Branch geschieht ohne Rückfrage und darf deshalb
// keine Dateien des Nutzers überschreiben, auch keine ignorierten.
func TestCheckoutFirstBranchKeepsUserFiles(t *testing.T) {
	for name, exclude := range map[string]string{"unversioniert": "", "ignoriert": ".env\n"} {
		t.Run(name, func(t *testing.T) {
			r := updateRunner()
			ctx := context.Background()
			remote, clone := newEmptyClone(t, r)
			env := filepath.Join(clone, ".env")
			if err := os.WriteFile(filepath.Join(clone, ".git", "info", "exclude"), []byte(exclude), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(env, []byte("lokal\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			mustRun(t, r, remote, "symbolic-ref", "HEAD", "refs/heads/trunk")
			commitFile(t, r, remote, ".env", "remote\n")
			if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
				t.Fatal(err)
			}

			if err := r.CheckoutFirstBranch(ctx, clone); err == nil {
				t.Error("erwartet Fehler, bekam nil")
			}
			if got, err := os.ReadFile(env); err != nil || string(got) != "lokal\n" {
				t.Errorf(".env = %q, %v; erwartet unverändert", got, err)
			}
			if h, err := r.Head(ctx, clone); err != nil || h != "" {
				t.Errorf("Head = %q, %v; erwartet weiter ohne Commit", h, err)
			}
		})
	}
}
