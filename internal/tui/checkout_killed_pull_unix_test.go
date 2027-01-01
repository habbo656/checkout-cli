//go:build linux || darwin

package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// behind creates a clone on main whose remote has a new commit (b.txt). With
// diverged, the clone also has a commit of its own (l.txt), so that a pull has
// to rebase instead of fast-forwarding.
func (f *checkoutFixture) behind(t *testing.T, name string, diverged bool) (remote, clone string) {
	t.Helper()
	remote = f.remote(t, name)
	clone = f.clone(t, name)
	if diverged {
		writeTestFile(t, clone, "l.txt", "l\n")
		gitIn(t, clone, "add", ".")
		gitIn(t, clone, "commit", "-m", "l")
	}
	writeTestFile(t, remote, "b.txt", "b\n")
	gitIn(t, remote, "add", ".")
	gitIn(t, remote, "commit", "-m", "b")
	return remote, clone
}

// hangHook installs a git hook that hangs when cond (shell) is true, and
// returns the file it creates as soon as it hangs.
func hangHook(t *testing.T, clone, hook, cond string) (mark string) {
	t.Helper()
	mark = filepath.Join(t.TempDir(), "hangs")
	path := strings.TrimSpace(gitIn(t, clone, "rev-parse", "--path-format=absolute", "--git-path", "hooks/"+hook))
	body := "#!/bin/sh\nif " + cond + "; then touch '" + mark + "'; sleep 40; fi\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return mark
}

const inRebase = `[ -d "$(git rev-parse --git-path rebase-merge)" ]`

// unhook removes the hook, so that the recovery commands do not hang.
func unhook(t *testing.T, clone, hook string) {
	t.Helper()
	path := strings.TrimSpace(gitIn(t, clone, "rev-parse", "--path-format=absolute", "--git-path", "hooks/"+hook))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// pressUntil presses key and returns as soon as the file mark exists, while the
// work is still in progress. msgs delivers the results of the work.
func pressUntil(t *testing.T, m tea.Model, key tea.Msg, mark string) (tea.Model, chan tea.Msg) {
	t.Helper()
	grace := pullGrace
	pullGrace = 50 * time.Millisecond
	t.Cleanup(func() { pullGrace = grace })
	m, cmd := m.Update(key)
	msgs := make(chan tea.Msg, 10)
	var run func(tea.Cmd)
	run = func(cmd tea.Cmd) {
		switch msg := cmd().(type) {
		case nil:
		case tea.BatchMsg:
			for _, c := range msg {
				go run(c)
			}
		default:
			msgs <- msg
		}
	}
	go run(cmd)
	waitForFile(t, mark)
	return m, msgs
}

// abortAndLeave presses Esc and 2 and delivers the results of all entries.
func abortAndLeave(t *testing.T, m tea.Model, msgs chan tea.Msg) tea.Model {
	t.Helper()
	n := cv(m).running
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	for range n {
		select {
		case msg := <-msgs:
			m, _ = send(t, m, msg)
		case <-time.After(20 * time.Second):
			t.Fatal("the pull was not stopped")
		}
	}
	return m
}

// checkLeftover checks that the view is still open with the cursor on entry r,
// and that its message contains want, but neither addresses nor paths.
func checkLeftover(t *testing.T, f *checkoutFixture, m tea.Model, status string, want ...string) string {
	t.Helper()
	if !inSubview(m) {
		t.Fatal("the view must stay open")
	}
	v := cv(m)
	it := v.items[v.cursor]
	if it.entry.Dir != "r" || it.status() != status || it.err == nil {
		t.Fatalf("cursor on %s: status=%q err=%v; want r with %q", it.entry.Dir, it.status(), it.err, status)
	}
	text := errText(it.err)
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("message %q does not contain %q", text, w)
		}
	}
	for _, secret := range []string{f.remotes, f.cfg.WorkDir, "example.com", "Created autostash"} {
		if strings.Contains(text, secret) {
			t.Errorf("message %q must not contain %q", text, secret)
		}
	}
	if !strings.Contains(m.View(), "Aborted") || !strings.Contains(m.View(), text[:40]) {
		t.Errorf("the view should show the message:\n%s", m.View())
	}
	return text
}

func TestCheckoutKilledRebaseShowsAutostash(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "first")
	f.clone(t, "first")
	_, clone := f.behind(t, "r", true)
	writeTestFile(t, clone, "a.txt", "local\n")
	mark := hangHook(t, clone, "post-checkout", inRebase)

	m, msgs := pressUntil(t, f.open(t), keyEnter, mark)
	m = abortAndLeave(t, m, msgs)
	checkLeftover(t, f, m, "Error", "rebase in progress", "local changes", "autostash", "git rebase --continue", "git rebase --abort")
	// Nothing is repaired automatically; the named command helps.
	if got := readTestFile(t, clone, "a.txt"); got != "a\n" {
		t.Errorf("a.txt = %q; want the change only in the autostash", got)
	}
	unhook(t, clone, "post-checkout")
	gitIn(t, clone, "rebase", "--abort")
	if got := readTestFile(t, clone, "a.txt"); got != "local\n" {
		t.Errorf("a.txt = %q after git rebase --abort", got)
	}
}

// The state is also found if .git is a file.
func TestCheckoutKilledRebaseWithoutChanges(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.behind(t, "r", true)
	gitIn(t, clone, "init", "--separate-git-dir", filepath.Join(t.TempDir(), "gitdir"))
	mark := hangHook(t, clone, "post-checkout", inRebase)

	m, msgs := pressUntil(t, f.open(t), keyEnter, mark)
	m = abortAndLeave(t, m, msgs)
	text := checkLeftover(t, f, m, "Error", "rebase in progress", "git rebase --continue", "git rebase --abort")
	if strings.Contains(text, "changes") || strings.Contains(text, "stash") {
		t.Errorf("message %q must not mention changes that were put aside", text)
	}
}

// Killed before the rebase has really begun, git knows only the autostash;
// --continue and --abort fail then.
func TestCheckoutKilledBeforeRebaseBeginsShowsAutostash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.behind(t, "r", true)
	writeTestFile(t, clone, "a.txt", "local\n")
	mark := hangHook(t, clone, "pre-rebase", "true")

	m, msgs := pressUntil(t, f.open(t), keyEnter, mark)
	m = abortAndLeave(t, m, msgs)
	text := checkLeftover(t, f, m, "Error", "local changes", "autostash", "git rebase --quit")
	if strings.Contains(text, "--continue") || strings.Contains(text, "--abort") {
		t.Errorf("message %q names commands that fail", text)
	}
	gitIn(t, clone, "rebase", "--quit")
	gitIn(t, clone, "stash", "pop")
	if got := readTestFile(t, clone, "a.txt"); got != "local\n" {
		t.Errorf("a.txt = %q after the recovery", got)
	}
}

func TestCheckoutKilledFastForwardShowsAutostash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.behind(t, "r", false)
	writeTestFile(t, clone, "a.txt", "local\n")
	mark := hangHook(t, clone, "post-merge", "true")

	m, msgs := pressUntil(t, f.open(t), keyEnter, mark)
	m = abortAndLeave(t, m, msgs)
	text := checkLeftover(t, f, m, "Error", "local changes", "autostash", "git merge --quit")
	if strings.Contains(text, "rebase") {
		t.Errorf("message %q must not mention a rebase", text)
	}
	gitIn(t, clone, "merge", "--quit")
	gitIn(t, clone, "stash", "pop")
	if got := readTestFile(t, clone, "a.txt"); got != "local\n" {
		t.Errorf("a.txt = %q after the recovery", got)
	}
}

// After a default branch switch, the repo is not switched back while the rebase
// is open.
func TestCheckoutKilledRebaseAfterSwitchKeepsState(t *testing.T) {
	for _, key := range []string{"2", "3"} {
		t.Run("answer "+key, func(t *testing.T) {
			f := newCheckoutFixture(t)
			_, clone := f.behind(t, "r", true)
			gitIn(t, clone, "checkout", "-b", "feature", "--track", "origin/main")
			writeTestFile(t, clone, "a.txt", "local\n")
			mark := hangHook(t, clone, "post-checkout", inRebase)

			m, msgs := pressUntil(t, f.asked(t), runes(key), mark)
			m = abortAndLeave(t, m, msgs)
			checkLeftover(t, f, m, "Error", "rebase in progress", "git rebase --abort", errStashLeft.Error())
			if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
				t.Errorf("the stash must be kept: %q", out)
			}
			unhook(t, clone, "post-checkout")
			gitIn(t, clone, "rebase", "--abort")
			if b := branchOf(t, clone); b != "main" {
				t.Errorf("branch = %q; want main (not switched back)", b)
			}
		})
	}
}

func TestCheckoutKilledPullWithConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, clone := f.behind(t, "r", true)
	writeTestFile(t, clone, "a.txt", "local\n")
	gitIn(t, clone, "commit", "-am", "local")
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "remote")
	m := f.open(t)
	mark := filepath.Join(t.TempDir(), "hangs")
	f.script(t, `for a in "$@"; do [ "$a" = pull ] && { git "$@"; touch "`+mark+`"; sleep 40; }; done`)

	m, msgs := pressUntil(t, m, keyEnter, mark)
	m = abortAndLeave(t, m, msgs)
	checkLeftover(t, f, m, "Conflict", "conflict", "rebase in progress")
}

// Ctrl+C prints the same message as the view.
func TestCheckoutKilledPullIsNotedOnQuit(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.behind(t, "r", true)
	writeTestFile(t, clone, "a.txt", "local\n")
	mark := hangHook(t, clone, "post-checkout", inRebase)

	m, msgs := pressUntil(t, f.open(t), keyEnter, mark)
	v := cv(m)
	v.Close()
	notes := v.Wait()
	m, _ = send(t, m, <-msgs)
	want := "grp/r: " + errText(cv(m).item(t, "r").err)
	if len(notes) != 1 || notes[0] != want || !strings.Contains(want, "rebase in progress, local changes") {
		t.Errorf("notes = %q; want %q with the rebase", notes, want)
	}
}

// A pull killed before it changed anything counts as aborted, also if the user
// had left a rebase with a conflict in the repo before.
func TestCheckoutKilledPullWithoutLeftover(t *testing.T) {
	for _, rebasing := range []bool{false, true} {
		name := "clean"
		if rebasing {
			name = "rebase before the run"
		}
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			remote, clone := f.behind(t, "r", true)
			if rebasing {
				writeTestFile(t, clone, "a.txt", "local\n")
				gitIn(t, clone, "commit", "-am", "local")
				writeTestFile(t, remote, "a.txt", "remote\n")
				gitIn(t, remote, "commit", "-am", "remote")
				pull := exec.Command("git", "pull", "--rebase", remote, "main")
				pull.Dir, pull.Env = clone, append(os.Environ(), gitTestEnv...)
				if out, err := pull.CombinedOutput(); err == nil {
					t.Fatalf("expected a conflict:\n%s", out)
				}
			}
			status := gitIn(t, clone, "status", "--porcelain")
			m := f.open(t)
			v := cv(m)
			mark := filepath.Join(t.TempDir(), "hangs")
			f.script(t, `for a in "$@"; do [ "$a" = pull ] && { touch "`+mark+`"; sleep 40; }; done`)

			m, msgs := pressUntil(t, m, keyEnter, mark)
			m = abortAndLeave(t, m, msgs)
			if it := v.item(t, "r"); inSubview(m) || it.status() != "aborted" {
				t.Errorf("status=%q err=%v open=%v; want aborted and the menu", it.status(), it.err, inSubview(m))
			}
			if got := gitIn(t, clone, "status", "--porcelain"); got != status {
				t.Errorf("git status = %q; want %q", got, status)
			}
		})
	}
}

// A killed pull that left nothing behind still undoes the switch and the stash.
func TestCheckoutKilledPullUndoesSwitch(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m := f.asked(t)
	mark := filepath.Join(t.TempDir(), "hangs")
	f.script(t, `for a in "$@"; do [ "$a" = pull ] && { touch "`+mark+`"; sleep 40; }; done`)

	m, msgs := pressUntil(t, m, runes("3"), mark)
	if m = abortAndLeave(t, m, msgs); inSubview(m) {
		t.Errorf("the view should close:\n%s", m.View())
	}
	if branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "local\n" || gitIn(t, clone, "stash", "list") != "" {
		t.Error("want: feature with the local change, no stash")
	}
}

// If the state after the killed pull cannot be checked, that is an error and
// not "aborted"; a stash and a switch are then left alone.
func TestCheckoutKilledPullCheckFails(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m := f.asked(t)
	mark := filepath.Join(t.TempDir(), "hangs")
	f.script(t, `[ -e "`+mark+`" ] && exit 1
for a in "$@"; do [ "$a" = pull ] && { touch "`+mark+`"; sleep 40; }; done`)

	m, msgs := pressUntil(t, m, runes("3"), mark)
	m = abortAndLeave(t, m, msgs)
	checkLeftover(t, f, m, "Error", "could not be checked", errStashLeft.Error())
	if b := branchOf(t, clone); b != "main" {
		t.Errorf("branch = %q; want main (not switched back)", b)
	}
}
