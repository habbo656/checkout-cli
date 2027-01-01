package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// updateRunner is testRunner with an identity, so that stash and rebase can
// commit.
func updateRunner() *Runner {
	r := testRunner()
	r.Env = append(r.Env,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	return r
}

// newClone creates a remote (newRepo) and a clone of it.
func newClone(t *testing.T, r *Runner) (remote, clone string) {
	t.Helper()
	remote = newRepo(t, r)
	start := t.TempDir()
	if err := r.Clone(context.Background(), start, "cloned", remote, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	return remote, filepath.Join(start, "cloned")
}

// commitFile writes a file and commits it.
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
		t.Fatalf("CurrentBranch = %q, %v; want main", b, err)
	}
	mustRun(t, r, clone, "checkout", "-b", "feature/x")
	if b, err := r.CurrentBranch(ctx, clone); err != nil || b != "feature/x" {
		t.Fatalf("CurrentBranch = %q, %v; want feature/x", b, err)
	}
}

func TestCurrentBranchDetachedHEAD(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "--detach")

	b, err := r.CurrentBranch(context.Background(), clone)
	if !errors.Is(err, ErrDetachedHEAD) || b != "" {
		t.Fatalf("CurrentBranch = %q, %v; want ErrDetachedHEAD", b, err)
	}
}

func TestCurrentBranchNoRepoIsError(t *testing.T) {
	r := updateRunner()
	_, err := r.CurrentBranch(context.Background(), t.TempDir())
	if err == nil || errors.Is(err, ErrDetachedHEAD) {
		t.Fatalf("want a different error, got %v", err)
	}
}

func TestDefaultBranch(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)

	if b, err := r.DefaultBranch(context.Background(), clone); err != nil || b != "main" {
		t.Fatalf("DefaultBranch = %q, %v; want main", b, err)
	}
}

func TestDefaultBranchMissingOriginHEAD(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)

	mustRun(t, r, clone, "remote", "set-head", "origin", "--delete")
	if b, err := r.DefaultBranch(ctx, clone); !errors.Is(err, ErrNoDefaultBranch) || b != "" {
		t.Errorf("DefaultBranch = %q, %v; want ErrNoDefaultBranch", b, err)
	}

	// Without origin as well.
	if _, err := r.DefaultBranch(ctx, remote); !errors.Is(err, ErrNoDefaultBranch) {
		t.Errorf("without origin: %v; want ErrNoDefaultBranch", err)
	}
}

// If origin/HEAD does not point to a branch of origin, the default branch is
// unknown; a wrong name would leave it unprotected.
func TestDefaultBranchOutsideOrigin(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/main")

	if b, err := r.DefaultBranch(context.Background(), clone); !errors.Is(err, ErrNoDefaultBranch) || b != "" {
		t.Errorf("DefaultBranch = %q, %v; want ErrNoDefaultBranch", b, err)
	}
}

func TestFetchRefreshesOriginHEAD(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)

	// The remote changes its default branch to develop.
	mustRun(t, r, remote, "checkout", "-b", "develop")
	commitFile(t, r, remote, "d.txt", "d\n")

	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "develop" {
		t.Fatalf("DefaultBranch = %q, %v; want develop", b, err)
	}

	// A missing origin/HEAD is created again by Fetch.
	mustRun(t, r, clone, "remote", "set-head", "origin", "--delete")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "develop" {
		t.Fatalf("DefaultBranch = %q, %v; want develop", b, err)
	}
}

// If the current branch follows another remote, Fetch still fetches origin.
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
		t.Errorf("origin/main = %q; want %q", got, want)
	}
}

func TestFetchFailureIsExitError(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "does-not-exist"))

	err := r.Fetch(context.Background(), clone, TransportUnknown, Credential{})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Subcommand != "fetch" {
		t.Fatalf("want *ExitError for fetch, got %v", err)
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
			t.Errorf("%s: HasChanges = %v, %v; want %v", msg, got, err, want)
		}
	}
	has(false, "clean")
	writeFile(t, clone, "new.txt", "n\n")
	has(false, "only an untracked file")
	writeFile(t, clone, "a.txt", "changed\n")
	has(true, "changed file")
	mustRun(t, r, clone, "add", "a.txt")
	has(true, "staged change")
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
		t.Errorf("branch = %q; want main", b)
	}

	// Branch only on the remote: git creates the local branch.
	mustRun(t, r, remote, "branch", "remote-only")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Checkout(ctx, clone, "remote-only"); err != nil {
		t.Fatal(err)
	}
	if b, _ := r.CurrentBranch(ctx, clone); b != "remote-only" {
		t.Errorf("branch = %q; want remote-only", b)
	}

	if err := r.Checkout(ctx, clone, "does-not-exist"); err == nil {
		t.Error("expected an error for an unknown branch")
	}
}

func TestStashAndPop(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "changed\n")

	stash, err := r.Stash(ctx, clone)
	if err != nil || stash == "" {
		t.Fatalf("Stash = %q, %v", stash, err)
	}
	if has, _ := r.HasChanges(ctx, clone); has || readFile(t, clone, "a.txt") != "a\n" {
		t.Error("after Stash the directory must be clean")
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Fatalf("stashes = %d; want 1", n)
	}

	if err := r.StashPop(ctx, clone, stash); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, clone, "a.txt"); got != "changed\n" {
		t.Errorf("a.txt = %q after the pop", got)
	}
	if n := stashCount(t, r, clone); n != 0 {
		t.Errorf("stashes = %d after the pop; want 0", n)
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
		t.Fatalf("want ErrConflict with *ExitError, got %v", err)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("stashes = %d after the conflict; want 1", n)
	}
	if !strings.Contains(readFile(t, clone, "a.txt"), "<<<<<<<") {
		t.Error("expected conflict markers")
	}

	if err := r.DiscardConflict(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if has, _ := r.HasChanges(ctx, clone); has {
		t.Error("after DiscardConflict the directory must be clean")
	}
	if got := readFile(t, clone, "a.txt"); got != "commit\n" {
		t.Errorf("a.txt = %q; want the committed state", got)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("stashes = %d after DiscardConflict; want 1", n)
	}
}

// Without the tool's own stash, no other stash is touched.
func TestStashPopMissing(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "foreign\n")
	if _, err := r.Stash(ctx, clone); err != nil {
		t.Fatal(err)
	}

	err := r.StashPop(ctx, clone, strings.Repeat("0", 40))
	if !errors.Is(err, ErrStashMissing) || errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrStashMissing, got %v", err)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("stashes = %d; the foreign stash must be kept", n)
	}
}

// StashPop hits the tool's own stash, even if a newer one is on top of it.
func TestStashPopBelowNewer(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "own\n")
	stash, err := r.Stash(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, clone, "a.txt", "newer\n")
	if _, err := r.Stash(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if err := r.StashPop(ctx, clone, stash); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, clone, "a.txt"); got != "own\n" {
		t.Errorf("a.txt = %q; want the tool's own stash", got)
	}
}

// Without changes that can be stashed, Stash returns "" instead of an older
// stash.
func TestStashNothing(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "old\n")
	if _, err := r.Stash(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if stash, err := r.Stash(ctx, clone); err != nil || stash != "" {
		t.Errorf("Stash = %q, %v; want empty", stash, err)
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
		t.Errorf("b.txt = %q after the pull", got)
	}
}

func TestPullAutostash(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "b.txt", "b\n")
	writeFile(t, clone, "a.txt", "local\n")

	if err := r.Pull(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	if readFile(t, clone, "b.txt") != "b\n" || readFile(t, clone, "a.txt") != "local\n" {
		t.Error("Pull must fetch b.txt and keep the local change")
	}
	if n := stashCount(t, r, clone); n != 0 {
		t.Errorf("stashes = %d; want 0", n)
	}
}

func TestPullRebaseConflict(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "a.txt", "remote\n")
	commitFile(t, r, clone, "a.txt", "local\n")

	err := r.Pull(ctx, clone, TransportUnknown, Credential{})
	var ee *ExitError
	if !errors.Is(err, ErrConflict) || !errors.As(err, &ee) || ee.Subcommand != "pull" {
		t.Fatalf("want ErrConflict with *ExitError for pull, got %v", err)
	}
	// The rebase is not aborted.
	gitDir := strings.TrimSpace(mustRun(t, r, clone, "rev-parse", "--git-path", "rebase-merge").Stdout)
	if _, statErr := os.Stat(filepath.Join(clone, gitDir)); statErr != nil {
		t.Errorf("the rebase should still be in progress: %v", statErr)
	}
}

// If restoring the autostash fails, git ends without an error; the conflict is
// reported anyway, and the changes stay in the stash.
func TestPullAutostashConflict(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "a.txt", "remote\n")
	writeFile(t, clone, "a.txt", "local\n")

	err := r.Pull(ctx, clone, TransportUnknown, Credential{})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	if n := stashCount(t, r, clone); n != 1 {
		t.Errorf("stashes = %d; want 1", n)
	}
}

func TestPullFailureIsNoConflict(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "does-not-exist"))

	err := r.Pull(context.Background(), clone, TransportUnknown, Credential{})
	var ee *ExitError
	if err == nil || errors.Is(err, ErrConflict) || !errors.As(err, &ee) {
		t.Fatalf("want *ExitError without ErrConflict, got %v", err)
	}
}

// recordingGit is a "git" that appends every call (arguments and relevant
// environment) to a file. `config --get core.sshCommand` reports "not set".
func recordingGit(t *testing.T) (r *Runner, record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	script := `[ "$1" = config ] && exit 1` + "\n" +
		`echo "--- $*" >> '` + record + "'\n" +
		`env | grep -E '^(GIT_ALLOW_PROTOCOL|GIT_SSH_COMMAND|CHECKOUT_CLI_TOKEN)=' >> '` + record + "'\n"
	return fakeGit(t, script), record
}

// Fetch and Pull set the transport; with an unknown transport it stays
// TransportUnknown (ssh secured, no https restriction, no token).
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
				t.Fatalf("%s, transport %d: %v", name, tc.tr, err)
			}
			b, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			got := string(b)
			if has := strings.Contains(got, "GIT_ALLOW_PROTOCOL=https"); has != tc.https {
				t.Errorf("%s, transport %d: GIT_ALLOW_PROTOCOL=https present = %v:\n%s", name, tc.tr, has, got)
			}
			if has := strings.Contains(got, "GIT_SSH_COMMAND=ssh -o BatchMode=yes"); has != tc.sshGuards {
				t.Errorf("%s, transport %d: BatchMode present = %v:\n%s", name, tc.tr, has, got)
			}
			if has := strings.Contains(got, "CHECKOUT_CLI_TOKEN=synth"); has != tc.https {
				t.Errorf("%s, transport %d: token present = %v:\n%s", name, tc.tr, has, got)
			}
			if has := strings.Contains(got, "credential.https://example.com.helper="); has != tc.https {
				t.Errorf("%s, transport %d: helper present = %v:\n%s", name, tc.tr, has, got)
			}
			if name == "fetch" && !strings.Contains(got, "--- -c credential.helper=") {
				t.Errorf("fetch: expected the call:\n%s", got)
			}
			if name == "fetch" && !strings.Contains(got, "remote set-head origin --auto") {
				t.Errorf("fetch: expected set-head:\n%s", got)
			}
			if strings.Count(got, "synth") != strings.Count(got, "CHECKOUT_CLI_TOKEN=synth") {
				t.Errorf("%s: the token may only be in the environment:\n%s", name, got)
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
	if err := r.Clone(ctx, start, "cloned", srv.URL+"/repo.git", TransportHTTPS, cred); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(start, "cloned")

	before := len(srv.authHeaders())
	if err := r.Fetch(ctx, clone, TransportHTTPS, cred); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	afterFetch := len(srv.authHeaders())
	if afterFetch == before {
		t.Error("Fetch never sent the token")
	}
	if err := r.Pull(ctx, clone, TransportHTTPS, cred); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if len(srv.authHeaders()) == afterFetch {
		t.Error("Pull never sent the token")
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("DefaultBranch = %q, %v; want main", b, err)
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
			t.Errorf("token is in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg := readFile(t, filepath.Join(clone, ".git"), "config"); strings.Contains(cfg, "helper") {
		t.Errorf("unexpected .git/config:\n%s", cfg)
	}

	// Without a valid token both fail.
	bad := Credential{BaseURL: srv.URL, Token: "wrong"}
	var ee *ExitError
	if err := r.Fetch(ctx, clone, TransportHTTPS, bad); !errors.As(err, &ee) {
		t.Errorf("Fetch with a wrong token: want *ExitError, got %v", err)
	}
	if err := r.Pull(ctx, clone, TransportHTTPS, bad); !errors.As(err, &ee) {
		t.Errorf("Pull with a wrong token: want *ExitError, got %v", err)
	}
}

func TestHead(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	ctx := context.Background()

	before, err := r.Head(ctx, clone)
	if err != nil || len(before) != 40 {
		t.Fatalf("Head = %q, %v; want a SHA", before, err)
	}
	commitFile(t, r, clone, "b.txt", "b\n")
	after, err := r.Head(ctx, clone)
	if err != nil || after == before || len(after) != 40 {
		t.Fatalf("Head after the commit = %q, %v; want a new SHA", after, err)
	}

	empty := t.TempDir()
	mustRun(t, r, empty, "init")
	if h, err := r.Head(ctx, empty); err != nil || h != "" {
		t.Errorf("Head in an empty repo = %q, %v; want \"\" without an error", h, err)
	}
}

// newEmptyClone creates a remote without commits and a clone of it.
func newEmptyClone(t *testing.T, r *Runner) (remote, clone string) {
	t.Helper()
	remote = t.TempDir()
	mustRun(t, r, remote, "init", "-b", "main")
	start := t.TempDir()
	if err := r.Clone(context.Background(), start, "cloned", remote, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	return remote, filepath.Join(start, "cloned")
}

func TestFetchEmptyRemote(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newEmptyClone(t, r)

	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); !errors.Is(err, ErrEmptyRemote) {
		t.Fatalf("Fetch = %v; want ErrEmptyRemote", err)
	}

	commitFile(t, r, remote, "a.txt", "a\n")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatalf("Fetch after the first commit: %v", err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("DefaultBranch = %q, %v; want main", b, err)
	}
}

// If the remote has branches, an error from set-head stays an error, even if
// git prints the same text as for an empty remote.
func TestFetchReportsOtherSetHeadErrors(t *testing.T) {
	r := updateRunner()
	remote, clone := newClone(t, r)
	mustRun(t, r, remote, "symbolic-ref", "HEAD", "refs/heads/does-not-exist")

	err := r.Fetch(context.Background(), clone, TransportUnknown, Credential{})
	var ee *ExitError
	if errors.Is(err, ErrEmptyRemote) || !errors.As(err, &ee) || ee.Subcommand != "remote" {
		t.Fatalf("want *ExitError for remote, got %v", err)
	}
}

// If it cannot be determined after an error from set-head whether the remote is
// empty, the error from set-head is reported.
func TestFetchReportsSetHeadErrorWhenRemoteIsUnreachable(t *testing.T) {
	r := fakeGit(t, `for a in "$@"; do case "$a" in set-head|ls-remote) exit 1;; esac; done`)

	err := r.Fetch(context.Background(), t.TempDir(), TransportHTTPS, Credential{})
	var ee *ExitError
	if errors.Is(err, ErrEmptyRemote) || !errors.As(err, &ee) || ee.Subcommand != "remote" {
		t.Fatalf("want *ExitError for remote, got %v", err)
	}
}

// The switch to the first branch happens without a prompt and must therefore
// not overwrite any files of the user, not even ignored ones.
func TestCheckoutFirstBranchKeepsUserFiles(t *testing.T) {
	for name, exclude := range map[string]string{"untracked": "", "ignored": ".env\n"} {
		t.Run(name, func(t *testing.T) {
			r := updateRunner()
			ctx := context.Background()
			remote, clone := newEmptyClone(t, r)
			env := filepath.Join(clone, ".env")
			if err := os.WriteFile(filepath.Join(clone, ".git", "info", "exclude"), []byte(exclude), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(env, []byte("local\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			mustRun(t, r, remote, "symbolic-ref", "HEAD", "refs/heads/trunk")
			commitFile(t, r, remote, ".env", "remote\n")
			if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
				t.Fatal(err)
			}

			if err := r.CheckoutFirstBranch(ctx, clone); err == nil {
				t.Error("want an error, got nil")
			}
			if got, err := os.ReadFile(env); err != nil || string(got) != "local\n" {
				t.Errorf(".env = %q, %v; want it unchanged", got, err)
			}
			if h, err := r.Head(ctx, clone); err != nil || h != "" {
				t.Errorf("Head = %q, %v; want still no commit", h, err)
			}
		})
	}
}
