package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

// checkoutFixture is a start directory with local "remotes". The provider "p"
// uses ssh; through url.insteadOf, git@example.com: points to the directory of
// the remotes, so that nothing goes to the network.
type checkoutFixture struct {
	cfg     *config.Config
	g       *git.Runner
	remotes string
}

var gitTestEnv = []string{
	"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
	"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
	"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
}

// gitIn runs git in dir and returns the output.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitTestEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newCheckoutFixture(t *testing.T) *checkoutFixture {
	t.Helper()
	remotes := t.TempDir()
	return &checkoutFixture{
		remotes: remotes,
		cfg: &config.Config{
			WorkDir: t.TempDir(),
			Providers: []config.Provider{{Name: "p", Type: "github", BaseURL: "https://example.com",
				TokenEnv: "CHECKOUT_CLI_TEST_TOKEN", Protocol: "ssh"}},
		},
		g: &git.Runner{Path: "git", Env: append([]string{
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=url." + remotes + "/.insteadOf",
			"GIT_CONFIG_VALUE_0=git@example.com:",
		}, gitTestEnv...)},
	}
}

func (f *checkoutFixture) entry(name string) config.Repo {
	return config.Repo{Provider: "p", Path: "grp/" + name, Dir: name,
		SSHURL:   "git@example.com:grp/" + name + ".git",
		HTTPSURL: "https://example.com/grp/" + name + ".git"}
}

// remote creates a remote with one commit (a.txt) and adds it to the repo list.
// The return value is the directory of the remote.
func (f *checkoutFixture) remote(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(f.remotes, "grp", name+".git")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init")
	writeTestFile(t, dir, "a.txt", "a\n")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-m", "init")
	f.list(t, f.entry(name))
	return dir
}

// list adds entries to the repo list in the start directory.
func (f *checkoutFixture) list(t *testing.T, entries ...config.Repo) {
	t.Helper()
	old, err := config.LoadRepos(f.cfg.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveRepos(f.cfg.WorkDir, append(old, entries...)); err != nil {
		t.Fatal(err)
	}
}

// clone clones the remote name into the start directory (as the tool would).
func (f *checkoutFixture) clone(t *testing.T, name string) string {
	t.Helper()
	gitIn(t, f.cfg.WorkDir, "clone", filepath.Join(f.remotes, "grp", name+".git"), name)
	gitIn(t, filepath.Join(f.cfg.WorkDir, name), "remote", "set-url", "origin", f.entry(name).SSHURL)
	return filepath.Join(f.cfg.WorkDir, name)
}

// open opens the view through the real menu.
func (f *checkoutFixture) open(t *testing.T) tea.Model {
	t.Helper()
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	menuItems = []menuItem{{"Check out / update", func(c *config.Config, id viewID) tea.Model {
		v := newCheckoutView(c, id)
		v.git = f.g
		return v
	}}}
	m := tea.Model(newModel(f.cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, quit := send(t, m, runes("1"))
	if quit || !inSubview(m) {
		t.Fatal("expected a view")
	}
	return m
}

func cv(m tea.Model) *checkoutView { return m.(model).active.(*checkoutView) }

func (v *checkoutView) item(t *testing.T, dir string) checkoutItem {
	t.Helper()
	for _, it := range v.items {
		if it.entry.Dir == dir {
			return it
		}
	}
	t.Fatalf("no entry %q", dir)
	return checkoutItem{}
}

func TestCheckoutOverviewAndRun(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "new")
	rb := f.remote(t, "behind")
	f.remote(t, "same")
	f.remote(t, "feature")
	f.clone(t, "behind")
	f.clone(t, "same")
	feat := f.clone(t, "feature")
	gitIn(t, feat, "checkout", "-b", "dev", "--track", "origin/main")
	writeTestFile(t, feat, "a.txt", "local\n")
	writeTestFile(t, rb, "b.txt", "b\n")
	gitIn(t, rb, "add", ".")
	gitIn(t, rb, "commit", "-m", "b")

	m := f.open(t)
	v := cv(m)
	view := m.View()
	for _, want := range []string{"4 repos in the repo list", "not checked out", "checked out · main", "checked out · dev · local changes", "Enter update all"} {
		if !strings.Contains(view, want) {
			t.Errorf("overview does not contain %q:\n%s", want, view)
		}
	}
	if it := v.item(t, "new"); it.info.exists {
		t.Errorf("new: the directory must not exist: %+v", it.info)
	}

	m, _ = send(t, m, keyEnter)
	v = cv(m)
	want := map[string]outcome{"new": outCloned, "behind": outUpdated, "same": outUnchanged, "feature": outUnchanged}
	for dir, out := range want {
		if it := v.item(t, dir); it.state != stateDone || it.out != out || it.err != nil {
			t.Errorf("%s: state=%v out=%v err=%v; want done with %v", dir, it.state, it.out, it.err, out)
		}
	}
	if got := readTestFile(t, filepath.Join(f.cfg.WorkDir, "new"), "a.txt"); got != "a\n" {
		t.Errorf("new not cloned: %q", got)
	}
	if got := readTestFile(t, filepath.Join(f.cfg.WorkDir, "behind"), "b.txt"); got != "b\n" {
		t.Errorf("behind not updated: %q", got)
	}
	view = m.View()
	for _, want := range []string{"Done: 1 cloned · 1 updated · 2 unchanged · 0 errors/conflicts", "cloned", "updated", "unchanged"} {
		if !strings.Contains(view, want) {
			t.Errorf("result does not contain %q:\n%s", want, view)
		}
	}
	// Pressing Enter a second time starts nothing again.
	if _, cmd := m.Update(keyEnter); cmd != nil {
		t.Error("a second Enter must not start anything")
	}
}

func TestCheckoutErrorsDoNotStopOthers(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "ok")
	f.clone(t, "ok")
	f.remote(t, "no-git")
	f.remote(t, "foreign")
	f.remote(t, "no-provider")
	other := f.remote(t, "other")

	// Directory without a git repo
	plain := filepath.Join(f.cfg.WorkDir, "no-git")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, plain, "x.txt", "x\n")
	// Clone with a different remote
	fremd := f.clone(t, "foreign")
	gitIn(t, fremd, "remote", "set-url", "origin", filepath.Join(f.remotes, "grp", "other.git"))
	// Entry whose provider is not in the config
	e := f.entry("no-provider")
	e.Provider = "gone"
	if err := config.SaveRepos(f.cfg.WorkDir, nil); err != nil {
		t.Fatal(err)
	}
	f.list(t, f.entry("ok"), f.entry("no-git"), f.entry("foreign"), e, f.entry("other"))
	writeTestFile(t, other, "c.txt", "c\n")
	gitIn(t, other, "add", ".")
	gitIn(t, other, "commit", "-m", "c")

	m := f.open(t)
	m, _ = send(t, m, keyEnter)
	v := cv(m)

	if it := v.item(t, "ok"); it.state != stateDone {
		t.Errorf("ok: %v, %v; want done", it.state, it.err)
	}
	if it := v.item(t, "other"); it.state != stateDone || it.out != outCloned {
		t.Errorf("other: %v, %v, %v; want cloned", it.state, it.out, it.err)
	}
	for dir, msg := range map[string]string{
		"no-git":      "not a git repo",
		"foreign":     "different remote",
		"no-provider": "provider is not",
	} {
		it := v.item(t, dir)
		if it.state != stateFailed || it.err == nil || !strings.Contains(it.err.Error(), msg) {
			t.Errorf("%s: state=%v err=%v; want an error with %q", dir, it.state, it.err, msg)
		}
	}
	// Nothing changed
	if _, err := os.Stat(filepath.Join(plain, ".git")); err == nil {
		t.Error("no-git: the directory must not become a repo")
	}
	if got := readTestFile(t, plain, "x.txt"); got != "x\n" {
		t.Errorf("no-git: content changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(fremd, "c.txt")); err == nil {
		t.Error("foreign: must not be updated")
	}
	if !strings.Contains(m.View(), "Done: 1 cloned · 0 updated · 1 unchanged · 3 errors/conflicts") {
		t.Errorf("expected the summary:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "Error") {
		t.Errorf("expected the status Error:\n%s", m.View())
	}
}

func TestCheckoutAutostashKeepsLocalChanges(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	clone := f.clone(t, "r")
	writeTestFile(t, clone, "a.txt", "local\n")
	writeTestFile(t, remote, "b.txt", "b\n")
	gitIn(t, remote, "add", ".")
	gitIn(t, remote, "commit", "-m", "b")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
	if got := readTestFile(t, clone, "a.txt"); got != "local\n" {
		t.Errorf("local change lost: %q", got)
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("the autostash must be restored, stash: %q", out)
	}
}

func TestCheckoutConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	clone := f.clone(t, "r")
	writeTestFile(t, clone, "a.txt", "local\n")
	gitIn(t, clone, "commit", "-am", "local")
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "remote")

	m, _ := send(t, f.open(t), keyEnter)
	it := cv(m).item(t, "r")
	if it.state != stateFailed || !strings.Contains(it.status(), "Conflict") {
		t.Fatalf("state=%v err=%v; want a conflict", it.state, it.err)
	}
	if !strings.Contains(m.View(), "Conflict") {
		t.Errorf("the view should show the conflict:\n%s", m.View())
	}
}

// The text from git appears only on request (d) and goes through safeText.
func TestCheckoutDetailsOnRequest(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	f.clone(t, "r")
	script := filepath.Join(t.TempDir(), "git")
	body := "#!/bin/sh\nfor a in \"$@\"; do\n[ \"$a\" = fetch ] && { printf 'fatal: \\033[31mboom\\n' >&2; exit 128; }\ndone\nexec git \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	f.g.Path = script

	m, _ := send(t, f.open(t), keyEnter)
	view := m.View()
	if !strings.Contains(view, "git fetch failed (exit code 128)") {
		t.Errorf("expected a short error message:\n%s", view)
	}
	if strings.Contains(view, "boom") {
		t.Errorf("the text from git must not appear automatically:\n%s", view)
	}
	m, _ = send(t, m, runes("d"))
	view = m.View()
	if !strings.Contains(view, `fatal: \x1b[31mboom`) || strings.Contains(view, "\x1b[31m") {
		t.Errorf("expected the text from git to be escaped:\n%q", view)
	}
	m, _ = send(t, m, keyEsc)
	if !inSubview(m) || strings.Contains(m.View(), "boom") {
		t.Errorf("Esc closes only the details:\n%s", m.View())
	}
}

func TestCheckoutDetailsOnlyForErrors(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	m := f.open(t)
	m, _ = send(t, m, runes("d"))
	if cv(m).details {
		t.Error("no details without an error")
	}
}

// At most maxParallel repos are in progress at the same time, the others wait.
func TestCheckoutParallelLimit(t *testing.T) {
	f := newCheckoutFixture(t)
	n := maxParallel + 2
	for i := range n {
		f.list(t, f.entry(fmt.Sprintf("r%02d", i)))
	}
	m := f.open(t)
	m2, cmd := m.Update(keyEnter)
	v := cv(m2)
	t.Cleanup(v.Close)
	if cmd == nil {
		t.Fatal("Enter should start work")
	}
	counts := map[itemState]int{}
	for _, it := range v.items {
		counts[it.state]++
	}
	if counts[stateRunning] != maxParallel || counts[stateWaiting] != n-maxParallel {
		t.Errorf("running=%d waiting=%d; want %d/%d", counts[stateRunning], counts[stateWaiting], maxParallel, n-maxParallel)
	}
	view := m2.View()
	if !strings.Contains(view, "running…") || !strings.Contains(view, "waiting") || !strings.Contains(view, "0 of 10 done") {
		t.Errorf("expected the status running/waiting:\n%s", view)
	}
}

// Esc asks while work is in progress; only the confirmation aborts, and the
// view closes as soon as nothing is in progress any more.
func TestCheckoutLeaveCancelsWork(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	m := f.open(t)
	v := cv(m)
	m, work := m.Update(keyEnter) // work started, result not fetched
	m, _ = send(t, m, keyEsc)
	if !inSubview(m) || v.ctx.Err() != nil || !strings.Contains(m.View(), "Really abort") {
		t.Fatalf("expected the prompt without an abort:\n%s", m.View())
	}
	checkSize(t, m.View(), 100, 30)
	m, _ = send(t, m, runes("1"))
	if v.leaveAsk || v.ctx.Err() != nil {
		t.Fatal("1 should continue")
	}
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	if !inSubview(m) || !strings.Contains(m.View(), "Aborting") {
		t.Fatalf("the view should wait for steps in progress:\n%s", m.View())
	}
	m, quit := send(t, m, work())
	if quit || inSubview(m) {
		t.Fatal("Esc should lead back to the menu")
	}
	if v.ctx.Err() == nil {
		t.Error("leaving should cancel the context")
	}
}

// A run aborted while cloning leaves no directory behind; the next run clones
// normally.
func TestCheckoutAbortedCloneIsClonedByNextRun(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	normal := f.g
	dir := t.TempDir()
	mark := filepath.Join(dir, "connected")
	ssh := filepath.Join(dir, "ssh")
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\ntouch '"+mark+"'\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Without insteadOf: git hangs while connecting through ssh.
	f.g = &git.Runner{Path: "git", Env: append([]string{"GIT_SSH_COMMAND='" + ssh + "'"}, gitTestEnv...)}

	m, work := f.open(t).Update(keyEnter)
	done := make(chan tea.Msg, 1)
	go func() { done <- work() }()
	waitForFile(t, mark)
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	if m, _ = send(t, m, <-done); inSubview(m) {
		t.Fatalf("the view should close after the abort:\n%s", m.View())
	}
	if _, err := os.Lstat(filepath.Join(f.cfg.WorkDir, "r")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory of the aborted clone is still there (Lstat: %v)", err)
	}

	f.g = normal
	m, _ = send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.err != nil || it.out != outCloned {
		t.Errorf("next run: out = %v, err = %v; want cloned", it.out, it.err)
	}
}

// If the remains of an aborted clone cannot be deleted, the view stays open and
// says so.
func TestCheckoutStopShowsPartialClone(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may delete despite missing permissions")
	}
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	mark := filepath.Join(t.TempDir(), "started")
	f.script(t, `for a in "$@"; do [ "$a" = clone ] && { mkdir -p r/.git; chmod 500 r; touch "`+mark+`"; exec sleep 30; }; done`)
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(f.cfg.WorkDir, "r"), 0o755) })
	m, work := f.open(t).Update(keyEnter)
	done := make(chan tea.Msg, 1)
	go func() { done <- work() }()
	waitForFile(t, mark)
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	m, _ = send(t, m, <-done)
	if !inSubview(m) || !strings.Contains(m.View(), "could not be removed") {
		t.Errorf("the view should report the remains of the clone:\n%s", m.View())
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	t.Fatal("the clone has not started")
}

func TestCheckoutEmptyAndBlocked(t *testing.T) {
	f := newCheckoutFixture(t)
	m := f.open(t)
	if !strings.Contains(m.View(), "The repo list is empty") {
		t.Errorf("expected a hint about the empty list:\n%s", m.View())
	}
	if _, cmd := m.Update(keyEnter); cmd != nil {
		t.Error("Enter with an empty list starts nothing")
	}

	f = newCheckoutFixture(t)
	dir := filepath.Join(f.cfg.WorkDir, ".checkout-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "config.yaml", "repos:\n  - provider: p\n")
	m = f.open(t)
	if !strings.Contains(m.View(), "cannot be read") {
		t.Errorf("expected the error of the repo list:\n%s", m.View())
	}
	if _, cmd := m.Update(keyEnter); cmd != nil {
		t.Error("Enter with an invalid list starts nothing")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back")
	}
}

// The toggle is off by default, can be switched with w and is visible.
func TestCheckoutToggleDefaultBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	m := f.open(t)
	if cv(m).toDefault || !strings.Contains(m.View(), "[ ] Switch to the default branch before updating") {
		t.Errorf("the toggle should be off:\n%s", m.View())
	}
	m, _ = send(t, m, runes("w"))
	if !cv(m).toDefault || !strings.Contains(m.View(), "[x] Switch to the default branch before updating") {
		t.Errorf("the toggle should be on:\n%s", m.View())
	}
	m, _ = send(t, m, runes("w"))
	if cv(m).toDefault {
		t.Error("a second w should turn it off")
	}
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("w"))
	if !cv(m).toDefault {
		t.Error("after the start the toggle can no longer be changed")
	}
}

// Without the toggle, every repo stays on its branch.
func TestCheckoutWithoutSwitchKeepsBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "checkout", "-b", "dev", "--track", "origin/main")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateDone {
		t.Fatalf("state=%v err=%v", it.state, it.err)
	}
	if got := strings.TrimSpace(gitIn(t, clone, "branch", "--show-current")); got != "dev" {
		t.Errorf("branch = %q; want dev", got)
	}
}

// With the toggle, repos on another branch (or detached) switch to the default
// branch and are updated there; repos on the default branch stay there. For
// repos with changes see the prompt tests below.
func TestCheckoutSwitchToDefault(t *testing.T) {
	f := newCheckoutFixture(t)
	remotes := map[string]string{}
	for _, n := range []string{"dev", "det", "main"} {
		remotes[n] = f.remote(t, n)
	}
	gitIn(t, f.clone(t, "dev"), "checkout", "-b", "feature", "--track", "origin/main")
	gitIn(t, f.clone(t, "det"), "checkout", "--detach")
	f.clone(t, "main")
	for _, dir := range remotes {
		writeTestFile(t, dir, "b.txt", "b\n")
		gitIn(t, dir, "add", ".")
		gitIn(t, dir, "commit", "-m", "b")
	}

	m := f.open(t)
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	v := cv(m)
	for _, n := range []string{"dev", "det", "main"} {
		if it := v.item(t, n); it.state != stateDone || it.err != nil {
			t.Errorf("%s: state=%v err=%v", n, it.state, it.err)
		}
	}
	for _, n := range []string{"dev", "det", "main"} {
		dir := filepath.Join(f.cfg.WorkDir, n)
		if got := strings.TrimSpace(gitIn(t, dir, "branch", "--show-current")); got != "main" {
			t.Errorf("%s: branch = %q; want main", n, got)
		}
		if got := readTestFile(t, dir, "b.txt"); got != "b\n" {
			t.Errorf("%s: not updated", n)
		}
	}
	if it := v.item(t, "dev"); it.out != outUpdated {
		t.Errorf("dev: out=%v; want updated", it.out)
	}
}

// dirty creates a repo that is on the branch feature and has an uncommitted
// change to a.txt. Afterwards the remote has a new commit (b.txt). The return
// value is (remote, clone).
func (f *checkoutFixture) dirty(t *testing.T, name string) (string, string) {
	t.Helper()
	remote := f.remote(t, name)
	clone := f.clone(t, name)
	gitIn(t, clone, "checkout", "-b", "feature", "--track", "origin/main")
	writeTestFile(t, clone, "a.txt", "local\n")
	writeTestFile(t, remote, "b.txt", "b\n")
	gitIn(t, remote, "add", ".")
	gitIn(t, remote, "commit", "-m", "b")
	return remote, clone
}

// asked starts the run with the toggle turned on; the view then waits for the
// answer to the prompt.
func (f *checkoutFixture) asked(t *testing.T) tea.Model {
	t.Helper()
	m := f.open(t)
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	return m
}

func branchOf(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(gitIn(t, dir, "branch", "--show-current"))
}

// withoutStash removes the stash commits, which cannot be predicted.
func withoutStash(actions []action) []action {
	var out []action
	for _, a := range actions {
		a.stash = ""
		out = append(out, a)
	}
	return out
}

func actionKinds(it checkoutItem) []actionKind {
	var kinds []actionKind
	for _, a := range it.actions {
		kinds = append(kinds, a.kind)
	}
	return kinds
}

func TestCheckoutAsksOnChanges(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m := f.asked(t)
	it := cv(m).item(t, "r")
	if it.state != stateAsking {
		t.Fatalf("state=%v; want the prompt", it.state)
	}
	view := m.View()
	for _, want := range []string{"local changes, currently on “feature” (default branch: “main”)", "1 Skip", "2 Stash", "3 Stash + restore", "4 Update only", "5 Abort run", "waiting for answer", "0 of 1 done"} {
		if !strings.Contains(view, want) {
			t.Errorf("prompt does not contain %q:\n%s", want, view)
		}
	}
	// Until the answer nothing is changed; other keys have no effect.
	m, _ = send(t, m, runes("x"))
	m, _ = send(t, m, keyEnter)
	if cv(m).item(t, "r").state != stateAsking || branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "local\n" {
		t.Error("without an answer nothing may change")
	}
	// Esc leaves the view during the prompt too.
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back")
	}
}

func TestCheckoutAsksOnlyWhenSwitching(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "main")
	clone := f.clone(t, "main") // is on the default branch
	writeTestFile(t, clone, "a.txt", "local\n")
	writeTestFile(t, remote, "b.txt", "b\n")
	gitIn(t, remote, "add", ".")
	gitIn(t, remote, "commit", "-m", "b")

	m := f.asked(t)
	it := cv(m).item(t, "main")
	if it.state != stateDone || it.out != outUpdated || len(it.actions) != 0 {
		t.Fatalf("state=%v out=%v err=%v actions=%v; want updated without a prompt", it.state, it.out, it.err, it.actions)
	}
	if readTestFile(t, clone, "a.txt") != "local\n" {
		t.Error("local change lost")
	}
}

func TestCheckoutSkip(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("1"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outSkipped || it.status() != "skipped" || len(it.actions) != 0 {
		t.Fatalf("state=%v out=%v actions=%v; want skipped", it.state, it.out, it.actions)
	}
	if branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "local\n" {
		t.Error("the repo must stay unchanged")
	}
	if _, err := os.Stat(filepath.Join(clone, "b.txt")); err == nil {
		t.Error("the repo must not be updated")
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("expected no stash: %q", out)
	}
	if !strings.Contains(m.View(), "Done: 0 cloned · 0 updated · 0 unchanged · 1 skipped · 0 errors/conflicts") {
		t.Errorf("expected the summary:\n%s", m.View())
	}
}

func TestCheckoutStash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("2"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outUpdated || it.err != nil {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "b.txt") != "b\n" || readTestFile(t, clone, "a.txt") != "a\n" {
		t.Error("want: switched to main, updated, change stashed")
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash must be kept: %q", out)
	}
	want := []action{{kind: actStashed}, {kind: actSwitched, from: "feature"}}
	if fmt.Sprint(withoutStash(it.actions)) != fmt.Sprint(want) {
		t.Errorf("actions = %v; want %v", it.actions, want)
	}
}

func TestCheckoutStashPop(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("3"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outUpdated || it.err != nil {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "b.txt") != "b\n" || readTestFile(t, clone, "a.txt") != "local\n" {
		t.Error("want: switched to main, updated, change restored")
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("the stash must be restored: %q", out)
	}
	want := []action{{kind: actStashed}, {kind: actSwitched, from: "feature"}, {kind: actStashPopped}}
	if fmt.Sprint(withoutStash(it.actions)) != fmt.Sprint(want) {
		t.Errorf("actions = %v; want %v", it.actions, want)
	}
}

// For a detached HEAD, from is the commit.
func TestCheckoutStashDetached(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "checkout", "--detach")
	head := strings.TrimSpace(gitIn(t, clone, "rev-parse", "HEAD"))
	writeTestFile(t, clone, "a.txt", "local\n")

	m, _ := send(t, f.asked(t), runes("3"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.err != nil {
		t.Fatalf("state=%v err=%v", it.state, it.err)
	}
	if len(it.actions) != 3 || it.actions[1] != (action{kind: actSwitched, from: head}) {
		t.Errorf("actions = %v; want a switch from %s", it.actions, head)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "a.txt") != "local\n" {
		t.Error("want: on main, change restored")
	}
}

func TestCheckoutUpdateOnly(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("4"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outUpdated || it.err != nil || len(it.actions) != 0 {
		t.Fatalf("state=%v out=%v err=%v actions=%v; want updated", it.state, it.out, it.err, it.actions)
	}
	if branchOf(t, clone) != "feature" || readTestFile(t, clone, "b.txt") != "b\n" || readTestFile(t, clone, "a.txt") != "local\n" {
		t.Error("want: stayed on feature, updated, change kept")
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("the autostash must be restored: %q", out)
	}
}

// conflicted creates a repo (see dirty) in which "Stash + restore" leads to a
// conflict: the remote changes a.txt as well. The view waits for the answer
// about the conflict.
func (f *checkoutFixture) conflicted(t *testing.T, name string) (m tea.Model, clone string) {
	t.Helper()
	remote, clone := f.dirty(t, name)
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "a")
	m = answerFor(t, f.asked(t), name, "3")
	return m, clone
}

// A conflict while restoring is only ended after a prompt; until then the stash
// is kept, and the action "restored" is not in the log.
func TestCheckoutStashPopConflictAsks(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clone := f.conflicted(t, "r")
	it := cv(m).item(t, "r")
	if it.state != stateAsking || it.ask == nil || it.ask.conflict == nil {
		t.Fatalf("state=%v ask=%v; want the question about the conflict", it.state, it.ask)
	}
	view := m.View()
	for _, want := range []string{"conflict while restoring the stash", "1 Report only", "2 Discard + report", "The stash is kept in both cases", "0 of 1 done"} {
		if !strings.Contains(view, want) {
			t.Errorf("question does not contain %q:\n%s", want, view)
		}
	}
	// Other keys have no effect.
	m, _ = send(t, m, runes("3"))
	m, _ = send(t, m, keyEnter)
	if cv(m).item(t, "r").state != stateAsking {
		t.Error("the question must stay open")
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash must be kept: %q", out)
	}
	if fmt.Sprint(actionKinds(it)) != fmt.Sprint([]actionKind{actStashed, actSwitched}) {
		t.Errorf("actions = %v", it.actions)
	}
}

func TestCheckoutStashPopConflictReport(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clone := f.conflicted(t, "r")

	m, _ = send(t, m, runes("1"))
	v := cv(m)
	it := v.item(t, "r")
	if it.state != stateFailed || it.status() != "Conflict" || !errors.Is(it.err, git.ErrConflict) {
		t.Fatalf("state=%v status=%q err=%v; want a conflict", it.state, it.status(), it.err)
	}
	// The conflict state stays, and so does the stash.
	if out := gitIn(t, clone, "diff", "--name-only", "--diff-filter=U"); strings.TrimSpace(out) != "a.txt" {
		t.Errorf("the conflict must stay: %q", out)
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash must be kept: %q", out)
	}
	if !strings.Contains(m.View(), "1 errors/conflicts") || !strings.Contains(m.View(), "restoring the stash") {
		t.Errorf("expected the summary and the message:\n%s", m.View())
	}
	// The text from git is in the details.
	if m, _ = send(t, m, runes("d")); !cv(m).details {
		t.Error("d should open the details")
	}
}

func TestCheckoutStashPopConflictDiscard(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clone := f.conflicted(t, "r")

	m, _ = send(t, m, runes("2"))
	it := cv(m).item(t, "r")
	if it.state != stateFailed || it.status() != "Conflict" || !errors.Is(it.err, git.ErrConflict) || !strings.Contains(it.err.Error(), "conflict discarded") {
		t.Fatalf("state=%v status=%q err=%v; want a marked conflict", it.state, it.status(), it.err)
	}
	// The conflict is discarded: clean working directory on main, stash kept.
	if out := gitIn(t, clone, "status", "--porcelain", "--untracked-files=no"); out != "" {
		t.Errorf("the working directory must be clean: %q", out)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "a.txt") != "remote\n" {
		t.Error("want: on main, updated")
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash must be kept: %q", out)
	}
}

// The questions about the conflict come one after the other; each repo is
// answered separately.
func TestCheckoutStashPopConflictPerRepo(t *testing.T) {
	f := newCheckoutFixture(t)
	for _, n := range []string{"r1", "r2"} {
		remote, _ := f.dirty(t, n)
		writeTestFile(t, remote, "a.txt", "remote\n")
		gitIn(t, remote, "commit", "-am", "a")
	}
	m := f.asked(t)
	m = answerFor(t, m, "r1", "3")
	m = answerFor(t, m, "r2", "3")
	m = answerFor(t, m, "r1", "1")
	if !strings.Contains(m.View(), "conflict while restoring the stash") {
		t.Errorf("expected the second question:\n%s", m.View())
	}
	m = answerFor(t, m, "r2", "2")
	v := cv(m)
	for _, n := range []string{"r1", "r2"} {
		if it := v.item(t, n); it.state != stateFailed || it.status() != "Conflict" {
			t.Errorf("%s: state=%v", n, it.state)
		}
	}
	if out := gitIn(t, filepath.Join(f.cfg.WorkDir, "r1"), "diff", "--name-only", "--diff-filter=U"); strings.TrimSpace(out) != "a.txt" {
		t.Errorf("r1: the conflict must stay: %q", out)
	}
	if out := gitIn(t, filepath.Join(f.cfg.WorkDir, "r2"), "diff", "--name-only", "--diff-filter=U"); out != "" {
		t.Errorf("r2: the conflict must be discarded: %q", out)
	}
}

// Abort: the open question about the conflict is dropped as with "Report only";
// the repo stays marked. The question Keep / Reset only comes after that.
func TestCheckoutAbortWithConflictAsk(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, c1 := f.dirty(t, "r1")
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "a")
	f.dirty(t, "r2")

	m := f.asked(t)
	m = answerFor(t, m, "r1", "3") // conflict: the question comes after r2
	if v := cv(m); len(v.queue) != 2 || v.resetAsk {
		t.Fatalf("queue=%v resetAsk=%v", v.queue, v.resetAsk)
	}
	m = answerFor(t, m, "r2", "5")
	v := cv(m)
	if it := v.item(t, "r1"); it.state != stateFailed || it.status() != "Conflict" {
		t.Errorf("r1: state=%v err=%v; want a conflict", it.state, it.err)
	}
	if it := v.item(t, "r2"); it.out != outAborted {
		t.Errorf("r2: out=%v", it.out)
	}
	if !v.resetAsk {
		t.Fatal("expected the question Keep / Reset")
	}
	if out := gitIn(t, c1, "diff", "--name-only", "--diff-filter=U"); strings.TrimSpace(out) != "a.txt" {
		t.Errorf("the conflict must stay: %q", out)
	}
}

// Interaction with the reset after an abort (resetEntry): after "Discard +
// report" the repo is clean, and the reset succeeds (back to the original
// branch, stash restored). After "Report only" it fails because of the conflict
// state, and nothing is lost.
func TestCheckoutResetAfterStashPopConflict(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		ok        bool
	}{{"discarded", "2", true}, {"reported", "1", false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			m, clone := f.conflicted(t, "r")
			m, _ = send(t, m, runes(tc.key))
			v := cv(m)
			it := v.item(t, "r")
			err := resetEntry(context.Background(), v.git, clone, it.actions)
			if (err == nil) != tc.ok {
				t.Fatalf("resetEntry: err=%v; want success=%v", err, tc.ok)
			}
			if tc.ok {
				if branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "local\n" {
					t.Error("want: on feature with the local change")
				}
				if out := gitIn(t, clone, "stash", "list"); out != "" {
					t.Errorf("the stash must be restored: %q", out)
				}
				return
			}
			if !strings.Contains(err.Error(), "reset (") {
				t.Errorf("error = %v", err)
			}
			if branchOf(t, clone) != "main" {
				t.Error("the branch stays unchanged")
			}
			if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
				t.Errorf("the stash must be kept: %q", out)
			}
		})
	}
}

// Abort: repos that were asked about stay unchanged, the others in the queue
// and those not started yet are not processed, and those already finished are
// kept.
func TestCheckoutAbort(t *testing.T) {
	f := newCheckoutFixture(t)
	_, c1 := f.dirty(t, "r1")
	_, c2 := f.dirty(t, "r2")
	f.remote(t, "ok")
	f.clone(t, "ok")

	m, _ := send(t, f.asked(t), runes("5"))
	v := cv(m)
	for _, n := range []string{"r1", "r2"} {
		if it := v.item(t, n); it.state != stateDone || it.out != outAborted || it.status() != "aborted" {
			t.Errorf("%s: state=%v out=%v; want aborted", n, it.state, it.out)
		}
	}
	if it := v.item(t, "ok"); it.state != stateDone || it.err != nil {
		t.Errorf("ok: state=%v err=%v; want done", it.state, it.err)
	}
	for _, c := range []string{c1, c2} {
		if branchOf(t, c) != "feature" || readTestFile(t, c, "a.txt") != "local\n" {
			t.Errorf("%s must stay unchanged", c)
		}
	}
	if !v.aborted || len(v.queue) != 0 {
		t.Errorf("aborted=%v queue=%v", v.aborted, v.queue)
	}
	if !strings.Contains(m.View(), "Aborted: 0 cloned · 0 updated · 1 unchanged · 2 not processed · 0 errors/conflicts") {
		t.Errorf("expected the summary:\n%s", m.View())
	}
}

// After an abort, waiting entries are no longer started, and those in progress
// are finished.
func TestCheckoutAbortStopsWaiting(t *testing.T) {
	f := newCheckoutFixture(t)
	f.dirty(t, "r00")
	for i := 1; i < maxParallel+2; i++ {
		f.list(t, f.entry(fmt.Sprintf("r%02d", i)))
	}
	m := f.open(t)
	m, _ = send(t, m, runes("w"))
	m, cmd := m.Update(keyEnter)
	v := cv(m)
	t.Cleanup(v.Close)
	// Carry out only the work on r00: after that r08 is in progress and r09
	// waits.
	m, _ = m.Update(cmd().(tea.BatchMsg)[0]())
	if v.item(t, "r00").state != stateAsking || v.item(t, "r08").state != stateRunning || v.item(t, "r09").state != stateWaiting {
		t.Fatalf("initial state: %v %v %v", v.item(t, "r00").state, v.item(t, "r08").state, v.item(t, "r09").state)
	}
	m.Update(runes("5"))
	if it := v.item(t, "r09"); it.state != stateDone || it.out != outAborted {
		t.Errorf("r09: state=%v out=%v; want aborted", it.state, it.out)
	}
	if it := v.item(t, "r08"); it.state != stateRunning {
		t.Errorf("r08 continues: state=%v", it.state)
	}
	if v.next != len(v.items) {
		t.Error("nothing new may start")
	}
}

// answerFor answers the prompt that is currently shown; it must belong to name.
func answerFor(t *testing.T, m tea.Model, name, key string) tea.Model {
	t.Helper()
	v := cv(m)
	if len(v.queue) == 0 || v.items[v.queue[0]].entry.Dir != name {
		t.Fatalf("expected the prompt for %q, queue: %v", name, v.queue)
	}
	m, _ = send(t, m, runes(key))
	return m
}

// abortedWithWork processes r1 (Stash), r2 (Stash + restore) and d (detached
// HEAD, Stash + restore) and aborts at r3. The view then waits for Keep /
// Reset.
func abortedWithWork(t *testing.T, f *checkoutFixture) (m tea.Model, clones map[string]string, head string) {
	t.Helper()
	clones = map[string]string{}
	for _, n := range []string{"r1", "r2"} {
		_, clones[n] = f.dirty(t, n)
	}
	f.remote(t, "d")
	clones["d"] = f.clone(t, "d")
	gitIn(t, clones["d"], "checkout", "--detach")
	head = strings.TrimSpace(gitIn(t, clones["d"], "rev-parse", "HEAD"))
	writeTestFile(t, clones["d"], "a.txt", "local\n")
	_, clones["r3"] = f.dirty(t, "r3")

	m = f.asked(t)
	m = answerFor(t, m, "r1", "2")
	m = answerFor(t, m, "r2", "3")
	m = answerFor(t, m, "d", "3")
	m = answerFor(t, m, "r3", "5")
	if v := cv(m); !v.resetAsk || v.resetting {
		t.Fatalf("resetAsk=%v resetting=%v; want the question", v.resetAsk, v.resetting)
	}
	return m, clones, head
}

func TestCheckoutAbortAsksKeepOrReset(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clones, _ := abortedWithWork(t, f)
	view := m.View()
	for _, want := range []string{"Run aborted", "1 Keep", "2 Reset", "Clones and pulled commits stay"} {
		if !strings.Contains(view, want) {
			t.Errorf("question does not contain %q:\n%s", want, view)
		}
	}
	// Other keys have no effect.
	m, _ = send(t, m, runes("x"))
	m, _ = send(t, m, keyEnter)
	if !cv(m).resetAsk {
		t.Fatal("the question must stay open")
	}

	m, _ = send(t, m, runes("1"))
	v := cv(m)
	if v.resetAsk || v.resetting || v.resetDone {
		t.Errorf("resetAsk=%v resetting=%v resetDone=%v", v.resetAsk, v.resetting, v.resetDone)
	}
	if !strings.Contains(m.View(), "Aborted: 0 cloned · 3 updated") {
		t.Errorf("expected the summary:\n%s", m.View())
	}
	// Keep: nothing is reset.
	for _, n := range []string{"r1", "r2", "d"} {
		if branchOf(t, clones[n]) != "main" {
			t.Errorf("%s: the branch must stay main", n)
		}
		if it := v.item(t, n); it.reset || it.resetErr != nil {
			t.Errorf("%s: reset=%v err=%v", n, it.reset, it.resetErr)
		}
	}
	if out := gitIn(t, clones["r1"], "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash of r1 must be kept: %q", out)
	}
}

func TestCheckoutAbortEscKeeps(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clones, _ := abortedWithWork(t, f)
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back")
	}
	if branchOf(t, clones["r1"]) != "main" {
		t.Error("Esc does not reset")
	}
}

func TestCheckoutAbortReset(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clones, head := abortedWithWork(t, f)

	m, _ = send(t, m, runes("2"))
	v := cv(m)
	if v.resetAsk || v.resetting || !v.resetDone {
		t.Fatalf("resetAsk=%v resetting=%v resetDone=%v", v.resetAsk, v.resetting, v.resetDone)
	}
	for _, n := range []string{"r1", "r2"} {
		c := clones[n]
		if branchOf(t, c) != "feature" || readTestFile(t, c, "a.txt") != "local\n" {
			t.Errorf("%s: want feature with the local change, branch %q", n, branchOf(t, c))
		}
		if out := gitIn(t, c, "stash", "list"); out != "" {
			t.Errorf("%s: expected no stash: %q", n, out)
		}
		// The update on main is kept.
		if main := gitIn(t, c, "show", "main:b.txt"); main != "b\n" {
			t.Errorf("%s: main must stay updated: %q", n, main)
		}
		if it := v.item(t, n); !it.reset || it.resetErr != nil || !strings.HasSuffix(it.status(), "· reset") {
			t.Errorf("%s: reset=%v err=%v status=%q", n, it.reset, it.resetErr, it.status())
		}
	}
	// Detached HEAD: back to the original commit.
	d := clones["d"]
	if branchOf(t, d) != "" || strings.TrimSpace(gitIn(t, d, "rev-parse", "HEAD")) != head || readTestFile(t, d, "a.txt") != "local\n" {
		t.Errorf("d: want detached at %s with the local change", head)
	}
	// r3 was not processed.
	if it := v.item(t, "r3"); it.reset || it.resetErr != nil || branchOf(t, clones["r3"]) != "feature" {
		t.Errorf("r3: reset=%v err=%v", it.reset, it.resetErr)
	}
	if !strings.Contains(m.View(), "Aborted and reset: 3 repos reset · 0 errors while resetting") {
		t.Errorf("expected the summary:\n%s", m.View())
	}
}

func TestCheckoutAbortResetErrorsPerRepo(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clones, _ := abortedWithWork(t, f)
	// The original branch of r1 is gone: the reset fails there.
	gitIn(t, clones["r1"], "branch", "-D", "feature")

	m, _ = send(t, m, runes("2"))
	v := cv(m)
	it := v.item(t, "r1")
	if it.reset || it.resetErr == nil || !strings.HasSuffix(it.status(), "· reset failed") {
		t.Fatalf("r1: reset=%v err=%v status=%q", it.reset, it.resetErr, it.status())
	}
	var ee *git.ExitError
	if !errors.As(it.resetErr, &ee) || !strings.Contains(it.resetErr.Error(), "reset (") {
		t.Errorf("error = %v", it.resetErr)
	}
	// The stash is not lost.
	if out := gitIn(t, clones["r1"], "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash of r1 must be kept: %q", out)
	}
	// The other repos are reset anyway.
	for _, n := range []string{"r2", "d"} {
		if it := v.item(t, n); !it.reset || it.resetErr != nil {
			t.Errorf("%s: reset=%v err=%v", n, it.reset, it.resetErr)
		}
	}
	if !strings.Contains(m.View(), "Aborted and reset: 2 repos reset · 1 errors while resetting") {
		t.Errorf("expected the summary:\n%s", m.View())
	}
	// The message is below the list, the text from git on request in the
	// details.
	v.cursor = 0
	if view := m.View(); !strings.Contains(view, "! reset (switching back to “feature”)") {
		t.Errorf("expected the error message:\n%s", view)
	}
	m, _ = send(t, m, runes("d"))
	if !cv(m).details {
		t.Error("d should open the details")
	}
}

// The question only comes when no entry is in progress any more.
func TestCheckoutAbortWaitsForRunning(t *testing.T) {
	f := newCheckoutFixture(t)
	f.dirty(t, "r00")
	for i := 1; i < maxParallel+2; i++ {
		f.list(t, f.entry(fmt.Sprintf("r%02d", i)))
	}
	m := f.open(t)
	m, _ = send(t, m, runes("w"))
	m, cmd := m.Update(keyEnter)
	v := cv(m)
	t.Cleanup(v.Close)
	batch := cmd().(tea.BatchMsg)
	m, cmd = m.Update(batch[0]())
	pending := append(batch[1:], cmd) // r01 to r07 and r08
	m, _ = m.Update(runes("5"))
	if v.resetAsk {
		t.Fatal("other entries are still in progress: no question")
	}
	// The entries in progress end (here: errors, because there are no remotes).
	for _, c := range pending {
		m, _ = m.Update(c())
	}
	if !v.resetAsk {
		t.Error("after all entries in progress have ended, the question should come")
	}
}

// resize reports a new window size to the menu.
func resize(t *testing.T, m tea.Model, w, h int) tea.Model {
	t.Helper()
	m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// Every state of the view fills the terminal exactly (width × height).
func TestCheckoutLayoutFillsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]

		f := newCheckoutFixture(t)
		m := resize(t, f.open(t), w, h)
		checkSizes(t, m, w, h) // empty list

		f = newCheckoutFixture(t)
		for i := range 40 {
			f.list(t, f.entry(fmt.Sprintf("r%02d", i)))
		}
		m = resize(t, f.open(t), w, h)
		checkSizes(t, m, w, h) // overview, list longer than the screen

		f = newCheckoutFixture(t)
		f.dirty(t, "r")
		m = resize(t, f.asked(t), w, h)
		checkSizes(t, m, w, h) // prompt

		f = newCheckoutFixture(t)
		m, _ = f.conflicted(t, "r")
		m = resize(t, m, w, h)
		checkSizes(t, m, w, h) // question about the conflict
		m = answerFor(t, m, "r", "1")
		checkSizes(t, m, w, h) // result with an error
		m, _ = send(t, m, runes("d"))
		checkSizes(t, m, w, h) // details

		f = newCheckoutFixture(t)
		m, _, _ = abortedWithWork(t, f)
		m = resize(t, m, w, h)
		checkSizes(t, m, w, h) // question Keep / Reset
	}

	// Error view.
	f := newCheckoutFixture(t)
	dir := filepath.Join(f.cfg.WorkDir, ".checkout-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "config.yaml", "repos:\n  - provider: p\n")
	checkSizes(t, f.open(t), 100, 30)
}

// The key bars of the view fit completely into 80 columns.
func TestCheckoutKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"overview": keysCheckOverview, "run": keysCheckRun, "result": keysCheckDone, "prompt": keysCheckAsk,
		"conflict": keysCheckConflict, "abort": keysCheckReset, "details": keysCheckDetails,
		"load": keysCheckLoad, "leave": keysCheckLeave, "back": keysCheckBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q is missing in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

// The key bar follows the state of the view.
func TestCheckoutKeyBarFollowsState(t *testing.T) {
	f := newCheckoutFixture(t)
	f.dirty(t, "r")
	m := f.open(t)
	if !strings.Contains(m.View(), "Enter update all") || !strings.Contains(m.View(), "w default branch") {
		t.Errorf("expected the bar of the overview:\n%s", m.View())
	}
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	if !strings.Contains(m.View(), "1-5 choose an answer") {
		t.Errorf("expected the bar of the prompt:\n%s", m.View())
	}
	m = answerFor(t, m, "r", "2")
	if view := m.View(); !strings.Contains(view, "d error text") || !strings.Contains(view, "Esc back") {
		t.Errorf("expected the bar after the run:\n%s", view)
	}
}

// The cursor stays visible even when a prompt enlarges the status area; the row
// under the cursor is the bar.
func TestCheckoutCursorStaysVisible(t *testing.T) {
	f := newCheckoutFixture(t)
	for i := range 30 {
		f.list(t, f.entry(fmt.Sprintf("r%02d", i)))
	}
	f.dirty(t, "zz")
	m := resize(t, f.open(t), 80, 24)
	for range 40 {
		m, _ = send(t, m, keyDown)
	}
	if v := cv(m); v.cursor != len(v.items)-1 {
		t.Fatalf("cursor=%d; want the last row", v.cursor)
	}
	if view := m.View(); !strings.Contains(view, "grp/zz") {
		t.Errorf("the cursor row is missing:\n%s", view)
	}
	// With the prompt the status area is larger: the cursor stays visible.
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	m = answerFor(t, m, "zz", "1")
	checkSize(t, m.View(), 80, 24)
	if view := m.View(); !strings.Contains(view, "grp/zz") {
		t.Errorf("the cursor row is missing after the run:\n%s", view)
	}
}

// The row under the cursor is the selection bar.
func TestCheckoutCursorRowIsBar(t *testing.T) {
	orig := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(orig)

	f := newCheckoutFixture(t)
	f.list(t, f.entry("a"), f.entry("b"))
	m := f.open(t)
	lines := strings.Split(m.View(), "\n")
	if !strings.Contains(lines[3], "\x1b[30;46m") || strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("expected the bar only in the first row:\n%q\n%q", lines[3], lines[4])
	}
	m, _ = send(t, m, keyDown)
	lines = strings.Split(m.View(), "\n")
	if strings.Contains(lines[3], "\x1b[30;46m") || !strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("expected the bar in the second row after ↓:\n%q\n%q", lines[3], lines[4])
	}
}

// script replaces git with a script that runs body before the real call.
func (f *checkoutFixture) script(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\nexec git \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.g.Path = path
}

const failPull = `for a in "$@"; do [ "$a" = pull ] && exit 1; done`

// If the pull fails after "Stash + restore", the user has their changes back on
// the original branch.
func TestCheckoutPullFailureRestoresStash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m := f.asked(t)
	f.script(t, failPull)
	m, _ = send(t, m, runes("3"))
	it := cv(m).item(t, "r")
	if it.state != stateFailed || len(it.actions) != 0 || !strings.Contains(it.err.Error(), "restored") {
		t.Fatalf("state=%v err=%v actions=%v", it.state, it.err, it.actions)
	}
	if branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "local\n" || gitIn(t, clone, "stash", "list") != "" {
		t.Error("want: feature with the local change, no stash")
	}
}

// With "Stash" the stash is kept as requested, and the message says so.
func TestCheckoutPullFailureMentionsStash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m := f.asked(t)
	f.script(t, failPull)
	m, _ = send(t, m, runes("2"))
	if it := cv(m).item(t, "r"); !errors.Is(it.err, errStashLeft) {
		t.Errorf("err=%v; want a hint about the stash", it.err)
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash must be kept: %q", out)
	}
}

// Git does not stash local changes that are only in a submodule; an older stash
// of the user stays untouched.
func TestCheckoutSubmoduleKeepsForeignStash(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	sub := filepath.Join(clone, "sub")
	gitIn(t, clone, "init", "sub")
	writeTestFile(t, sub, "s.txt", "s\n")
	gitIn(t, sub, "add", ".")
	gitIn(t, sub, "commit", "-m", "s")
	gitIn(t, clone, "checkout", "-b", "feature")
	gitIn(t, clone, "add", "sub")
	gitIn(t, clone, "commit", "-m", "sub")
	gitIn(t, clone, "branch", "-f", "main", "feature")
	writeTestFile(t, clone, "a.txt", "old stash\n")
	gitIn(t, clone, "stash")
	writeTestFile(t, sub, "s.txt", "local\n")

	m, _ := send(t, f.asked(t), runes("3"))
	if it := cv(m).item(t, "r"); it.state == stateAsking {
		t.Fatalf("unexpected question: %+v", it.ask)
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the foreign stash must be kept: %q", out)
	}
	if readTestFile(t, clone, "a.txt") != "a\n" || readTestFile(t, sub, "s.txt") != "local\n" {
		t.Error("the files must not change")
	}
}

// startStashPop starts "Stash + restore" and returns as soon as the branch
// switch is in progress (it then still takes a while). done delivers the
// result.
func startStashPop(t *testing.T, f *checkoutFixture) (m tea.Model, done chan tea.Msg) {
	t.Helper()
	m = f.asked(t)
	mark := filepath.Join(t.TempDir(), "switch")
	f.script(t, `for a in "$@"; do [ "$a" = checkout ] && { touch "`+mark+`"; sleep 1; }; done`)
	m, cmd := m.Update(runes("3"))
	done = make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	for range 200 {
		if _, err := os.Stat(mark); err == nil {
			return m, done
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the switch has not started")
	return nil, nil
}

// Abort in the middle of the process: the step ends cleanly, no stash is left
// behind.
func TestCheckoutStopDoesNotStrandStash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m, done := startStashPop(t, f)
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	if !inSubview(m) {
		t.Fatal("the view must wait for the step in progress")
	}
	if m, _ = send(t, m, <-done); inSubview(m) {
		t.Errorf("the view should close after that:\n%s", m.View())
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" || readTestFile(t, clone, "a.txt") != "local\n" {
		t.Errorf("the change must be restored, stash: %q", out)
	}
}

// Ctrl+C: Wait only returns when the step that has begun is finished.
func TestCheckoutWaitFinishesWork(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m, _ := startStashPop(t, f)
	v := cv(m)
	v.Close()
	if notes := v.Wait(); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" || readTestFile(t, clone, "a.txt") != "local\n" {
		t.Errorf("the change must be restored, stash: %q", out)
	}
}

// If the abort leaves something behind, the view stays open and shows it.
func TestCheckoutStopShowsLeftover(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, _ := f.dirty(t, "r")
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "a")
	m, done := startStashPop(t, f)
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	m, _ = send(t, m, <-done)
	if !inSubview(m) || !strings.Contains(m.View(), "Conflict") || !strings.Contains(m.View(), "Aborted") {
		t.Fatalf("the view should show the conflict:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("the next Esc leaves the view")
	}
}
