package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"checkout-cli/internal/config"
)

// openRemove opens the view "Remove repository" through the real menu.
func (f *checkoutFixture) openRemove(t *testing.T) tea.Model {
	t.Helper()
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	menuItems = []menuItem{{"Remove repository", func(c *config.Config, id viewID) tea.Model {
		v := newRemoveView(c, id)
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

func remv(m tea.Model) *removeView { return m.(model).active.(*removeView) }

// listDirs returns the directory names of the saved repo list.
func listDirs(t *testing.T, workDir string) string {
	t.Helper()
	repos, err := config.LoadRepos(workDir)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, r := range repos {
		dirs = append(dirs, r.Dir)
	}
	return strings.Join(dirs, " ")
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestRemoveCleanRepo(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "a")
	f.remote(t, "b")
	clone := f.clone(t, "a")
	f.clone(t, "b")

	m := f.openRemove(t)
	if !strings.Contains(flat(m.View()), "Choose a repo (2 in the repo list)") || !strings.Contains(m.View(), "grp/a") {
		t.Fatalf("expected the repo selection:\n%s", m.View())
	}
	m, _ = send(t, m, keyEnter)
	view := flat(m.View())
	if remv(m).phase != remConfirm || !strings.Contains(view, "? Delete directory a and remove grp/a from the repo list?") || strings.Contains(view, "Warning") {
		t.Fatalf("expected the prompt without a warning:\n%s", view)
	}
	// Enter does not confirm, only "1".
	m, _ = send(t, m, keyEnter)
	if remv(m).phase != remConfirm || !exists(clone) {
		t.Fatal("Enter must not remove anything")
	}
	m, _ = send(t, m, runes("1"))

	if exists(clone) || !exists(filepath.Join(f.cfg.WorkDir, "b")) {
		t.Error("only the directory a should be deleted")
	}
	if got := listDirs(t, f.cfg.WorkDir); got != "b" {
		t.Errorf("repo list = %q, want \"b\"", got)
	}
	// Straight back in the selection: the entry is gone, the message is there.
	if remv(m).phase != remRepos || len(remv(m).repos) != 1 || !strings.Contains(m.View(), "grp/b") || strings.Contains(m.View(), "grp/a │") {
		t.Errorf("expected the selection without a:\n%s", m.View())
	}
	if !strings.Contains(flat(m.View()), "grp/a removed") || !strings.Contains(flat(m.View()), "Choose a repo (1 in the repo list)") {
		t.Errorf("expected the success message:\n%s", m.View())
	}
	// The message disappears with the next key press.
	m, _ = send(t, m, keyDown)
	if strings.Contains(m.View(), "removed") {
		t.Errorf("the message should disappear:\n%s", m.View())
	}
}

func TestRemoveWarnsAboutUnsecuredWork(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	// Commit ahead of the upstream on main, branch without an upstream,
	// untracked file.
	writeTestFile(t, clone, "m.txt", "m\n")
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-m", "m")
	gitIn(t, clone, "checkout", "--no-track", "-b", "feature/x", "origin/main")
	writeTestFile(t, clone, "x.txt", "x\n")
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-m", "x")
	writeTestFile(t, clone, "new.txt", "new\n")

	m, _ := send(t, f.openRemove(t), keyEnter)
	view := flat(m.View())
	for _, want := range []string{
		"! Warning: removing this repo loses unsecured work!",
		"uncommitted changes",
		"branch feature/x: 1 commit not in any remote branch (no upstream)",
		"branch main: 1 commit ahead of the upstream",
		"1 Remove 2 Cancel",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("prompt does not contain %q:\n%s", want, view)
		}
	}

	// Cancel deletes nothing, the selection stays.
	m, _ = send(t, m, runes("2"))
	if remv(m).phase != remRepos || !exists(clone) || listDirs(t, f.cfg.WorkDir) != "r" {
		t.Fatal("Cancel must not remove anything")
	}
	// Esc in the prompt does the same.
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, keyEsc)
	if remv(m).phase != remRepos || !exists(clone) {
		t.Fatal("Esc must not remove anything")
	}
	// After confirmation the repo is removed despite the warning.
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if remv(m).phase != remRepos || exists(clone) || listDirs(t, f.cfg.WorkDir) != "" {
		t.Error("directory and entry should be removed")
	}
}

func TestRemoveMissingFolderRemovesOnlyEntry(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "missing")
	f.remote(t, "present")
	f.clone(t, "present")

	m := f.openRemove(t)
	if !strings.Contains(m.View(), "grp/present") || !strings.Contains(flat(m.View()), "grp/missing p not checked out") {
		t.Fatalf("expected the mark:\n%s", m.View())
	}
	m, _ = send(t, m, keyEnter) // the first entry is "missing"
	if remv(m).repos[remv(m).repo].entry.Dir != "missing" {
		t.Fatalf("the first entry should be missing: %+v", remv(m).repos)
	}
	view := flat(m.View())
	if remv(m).phase != remConfirm || !strings.Contains(view, "does not exist") || !strings.Contains(view, "? Remove entry grp/missing from the repo list?") {
		t.Fatalf("expected the prompt for a missing directory:\n%s", view)
	}
	m, _ = send(t, m, runes("1"))
	if got := listDirs(t, f.cfg.WorkDir); got != "present" {
		t.Errorf("repo list = %q, want \"present\"", got)
	}
	if !exists(filepath.Join(f.cfg.WorkDir, "present")) {
		t.Error("the other directory must not be touched")
	}
	if remv(m).phase != remRepos || !strings.Contains(flat(m.View()), "grp/missing removed") {
		t.Errorf("expected the selection with a success message:\n%s", m.View())
	}
}

func TestRemoveDeleteErrorKeepsEntry(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("write protection has no effect here")
	}
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")

	m, _ := send(t, f.openRemove(t), keyEnter)
	if remv(m).phase != remConfirm {
		t.Fatalf("expected the prompt:\n%s", m.View())
	}
	// The directory is made read-only: deleting it fails.
	if err := os.Chmod(clone, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(clone, 0o755) })
	m, _ = send(t, m, runes("1"))

	if !strings.Contains(flat(m.View()), "! The directory could not be deleted:") || !strings.Contains(flat(m.View()), "The entry stays in the repo list.") {
		t.Errorf("expected the error message:\n%s", m.View())
	}
	if got := listDirs(t, f.cfg.WorkDir); got != "r" {
		t.Errorf("repo list = %q; the entry must be kept", got)
	}
	// The entry also stays in the selection.
	m, _ = send(t, m, keyEsc)
	if len(remv(m).repos) != 1 {
		t.Errorf("the entry must stay in the selection: %+v", remv(m).repos)
	}
}

func TestRemoveSaveErrorShowsResult(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("write protection has no effect here")
	}
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")

	m, _ := send(t, f.openRemove(t), keyEnter)
	// The config file can no longer be written.
	dir := filepath.Dir(filepath.Join(f.cfg.WorkDir, config.LocalFile))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	m, _ = send(t, m, runes("1"))

	if remv(m).phase != remResult || exists(clone) || !strings.Contains(flat(m.View()), "! The entry could not be removed from the repo list:") {
		t.Errorf("expected the result with an error:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEsc); remv(m).phase != remRepos || len(remv(m).repos) != 1 || strings.Contains(m.View(), "grp/r removed") {
		t.Errorf("the entry stays in the selection, no success message:\n%s", m.View())
	}
}

// After the removal the cursor is on the neighbour, at the end on the last
// entry; the last removal leaves an empty list with a message.
func TestRemoveCursorAfterRemoval(t *testing.T) {
	f := newCheckoutFixture(t)
	for _, n := range []string{"a", "b", "c"} {
		f.remote(t, n)
		f.clone(t, n)
	}
	m := f.openRemove(t)
	remove := func() {
		t.Helper()
		m, _ = send(t, m, keyEnter)
		m, _ = send(t, m, runes("1"))
	}

	m, _ = send(t, m, keyDown) // b
	remove()
	if v := remv(m); v.phase != remRepos || v.cursor != 1 || v.repos[v.cursor].entry.Dir != "c" {
		t.Fatalf("the cursor should be on c: %+v", v.cursor)
	}
	remove() // c, the last entry: the cursor moves up to a
	if v := remv(m); v.cursor != 0 || v.repos[v.cursor].entry.Dir != "a" {
		t.Fatalf("the cursor should be on a: %+v", v.cursor)
	}
	remove()
	v := remv(m)
	if v.phase != remRepos || v.cursor != 0 || len(v.repos) != 0 || listDirs(t, f.cfg.WorkDir) != "" {
		t.Fatalf("expected an empty list: %+v", v.repos)
	}
	view := flat(m.View())
	if !strings.Contains(view, "The repo list is empty.") || !strings.Contains(view, "grp/a removed") {
		t.Errorf("expected an empty list with a message:\n%s", view)
	}
	checkSize(t, m.View(), 100, 30)
	if m, _ = send(t, m, keyEnter); !inSubview(m) || strings.Contains(m.View(), "removed") {
		t.Error("the message should disappear, Enter must not open anything")
	}
}

func TestRemoveFolderWithoutGitIsNotDeleted(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	dir := filepath.Join(f.cfg.WorkDir, "r")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "important.txt", "data\n")

	m, _ := send(t, f.openRemove(t), keyEnter)
	view := flat(m.View())
	for _, want := range []string{"! Unsecured work cannot be checked: the directory is not a git repo", "The repo will not be removed."} {
		if !strings.Contains(view, want) {
			t.Errorf("view does not contain %q:\n%s", want, view)
		}
	}
	// "1" has no effect.
	m, _ = send(t, m, runes("1"))
	if remv(m).phase != remConfirm || !exists(filepath.Join(dir, "important.txt")) || listDirs(t, f.cfg.WorkDir) != "r" {
		t.Fatal("nothing may be removed")
	}
	if m, _ = send(t, m, keyEsc); remv(m).phase != remRepos {
		t.Error("Esc should lead to the selection")
	}
}

func TestRemoveEscWhileCheckingIgnoresLateResult(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	f.clone(t, "r")
	m := f.openRemove(t)
	v := remv(m)

	m, cmd := m.Update(keyEnter)
	if v.phase != remChecking || cmd == nil {
		t.Fatalf("want the check, phase = %v", v.phase)
	}
	m, _ = send(t, m, keyEsc)
	if v.phase != remRepos {
		t.Fatalf("phase = %v; Esc should lead to the selection", v.phase)
	}
	m, _ = send(t, m, cmd())
	if v.phase != remRepos {
		t.Errorf("a late result must not change anything: phase = %v", v.phase)
	}
}

func TestRemoveEmptyAndInvalidList(t *testing.T) {
	f := newCheckoutFixture(t)
	m := f.openRemove(t)
	if !strings.Contains(flat(m.View()), "The repo list is empty.") {
		t.Errorf("expected a hint:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); !inSubview(m) || remv(m).phase != remRepos {
		t.Error("Enter without repos must not open anything")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back to the menu")
	}

	f = newCheckoutFixture(t)
	local := filepath.Join(f.cfg.WorkDir, config.LocalFile)
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("repos:\n  - provider: p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = f.openRemove(t)
	if !strings.Contains(flat(m.View()), "The repo list cannot be read") {
		t.Errorf("expected an error:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); !inSubview(m) {
		t.Error("only Esc may have an effect")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back")
	}
}

// unsecuredClone creates a clone with uncommitted changes and n branches
// without an upstream (one commit each).
func (f *checkoutFixture) unsecuredClone(t *testing.T, name string, n int) {
	t.Helper()
	clone := f.clone(t, name)
	for i := 0; i < n; i++ {
		gitIn(t, clone, "checkout", "--no-track", "-b", fmt.Sprintf("feature/f%02d", i), "origin/main")
		writeTestFile(t, clone, "x.txt", fmt.Sprintf("%d\n", i))
		gitIn(t, clone, "add", ".")
		gitIn(t, clone, "commit", "-m", "x")
	}
	writeTestFile(t, clone, "new.txt", "new\n")
}

// Every step of the view fills the terminal exactly (width × height).
func TestRemoveLayoutFillsTerminal(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "clean")
	f.remote(t, "unsecured")
	f.remote(t, "missing")
	f.clone(t, "clean")
	f.unsecuredClone(t, "unsecured", 3)

	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]
		m := f.openRemove(t)
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		checkSizes(t, m, w, h)   // selection
		for i := 0; i < 3; i++ { // clean, unsecured, missing
			if i > 0 {
				m, _ = send(t, m, keyDown)
			}
			var cmd tea.Cmd
			m, cmd = m.Update(keyEnter)
			if remv(m).phase == remChecking {
				checkSizes(t, m, w, h) // the check is in progress
				m, _ = send(t, m, cmd())
			}
			if remv(m).phase != remConfirm {
				t.Fatalf("expected the prompt:\n%s", m.View())
			}
			checkSizes(t, m, w, h)
			m, _ = send(t, m, keyEsc)
		}
	}

	// Selection with a success message, empty list, error view.
	m := f.openRemove(t)
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if !strings.Contains(m.View(), "removed") {
		t.Fatalf("expected the success message:\n%s", m.View())
	}
	checkSizes(t, m, 80, 24)

	e := newCheckoutFixture(t)
	m = e.openRemove(t)
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	checkSizes(t, m, 80, 24)
}

// Even with many branches, the warning, the prompt and the key bar stay
// visible; the branch list is shortened.
func TestRemoveWarningStaysVisibleWithManyBranches(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	f.unsecuredClone(t, "r", 20)

	for _, size := range [][2]int{{80, 24}, {80, 14}, {120, 40}} {
		w, h := size[0], size[1]
		m := f.openRemove(t)
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		m, _ = send(t, m, keyEnter)
		view := m.View()
		checkSize(t, view, w, h)
		flatView := flat(view)
		for _, want := range []string{
			"! Warning: removing this repo loses unsecured work!",
			"uncommitted changes",
			"? Delete directory r and remove grp/r from the repo list?",
			"1 Remove 2 Cancel",
		} {
			if !strings.Contains(flatView, want) {
				t.Errorf("%dx%d: %q is missing:\n%s", w, h, want, view)
			}
		}
		shown := strings.Count(flatView, "- branch feature/")
		if h <= 24 && (shown >= 20 || !strings.Contains(flatView, fmt.Sprintf("… and %d more branches", 20-shown))) {
			t.Errorf("%dx%d: expected a shortened list with the remainder (%d shown):\n%s", w, h, shown, view)
		}
		if h == 40 && shown != 20 {
			t.Errorf("%dx%d: expected all 20 branches, %d shown", w, h, shown)
		}
	}
}

// The warning has a red background, the prompt is yellow.
func TestRemoveWarningIsRed(t *testing.T) {
	orig := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(orig)

	f := newCheckoutFixture(t)
	f.remote(t, "r")
	f.unsecuredClone(t, "r", 1)
	m, _ := send(t, f.openRemove(t), keyEnter)
	for _, want := range []string{"Warning", "uncommitted changes", "branch feature/f00"} {
		var line string
		for _, l := range strings.Split(m.View(), "\n") {
			if strings.Contains(l, want) {
				line = l
			}
		}
		if !strings.Contains(line, ";41m") {
			t.Errorf("the line with %q should have a red background: %q", want, line)
		}
	}
}

// The key bars of the view fit completely into 80 columns.
func TestRemoveKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"selection": keysRemRepos, "check": keysRemCheck, "prompt": keysRemAsk, "result": keysRemResult, "back": keysRemBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q is missing in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

// The cursor stays visible in all steps, even when the status area grows
// (prompt with a warning).
func TestRemoveCursorStaysVisible(t *testing.T) {
	f := newCheckoutFixture(t)
	for i := 0; i < 30; i++ {
		f.list(t, f.entry(fmt.Sprintf("r%02d", i)))
	}
	m := f.openRemove(t)
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	for range 29 {
		m, _ = send(t, m, keyDown)
	}
	m, _ = send(t, m, keyEnter) // the directory is missing: straight to the prompt
	if remv(m).phase != remConfirm {
		t.Fatalf("expected the prompt:\n%s", m.View())
	}
	lines := strings.Split(m.View(), "\n")
	lh := remv(m).listHeight()
	if table := strings.Join(lines[3:3+lh], "\n"); !strings.Contains(table, "grp/r29") {
		t.Errorf("the cursor row is not in the table:\n%s", m.View())
	}
}

func TestRemoveWithTagOfSameNameAsBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "branch", "rel")
	gitIn(t, clone, "tag", "rel")
	gitIn(t, clone, "tag", "main")

	m, _ := send(t, f.openRemove(t), keyEnter)
	if remv(m).phase != remConfirm || strings.Contains(m.View(), "Warning") {
		t.Fatalf("expected the prompt without a warning:\n%s", m.View())
	}
	m, _ = send(t, m, runes("1"))
	if remv(m).phase != remRepos || exists(clone) || listDirs(t, f.cfg.WorkDir) != "" {
		t.Error("directory and entry should be removed")
	}
}

// startRemoval confirms the removal of the first entry and returns while its
// directory is being deleted. finish lets the deletion end: with err, or if err
// is nil by really deleting the directory. done delivers the result.
func startRemoval(t *testing.T, f *checkoutFixture, err error) (m tea.Model, finish func(), done chan tea.Msg) {
	t.Helper()
	m, _ = send(t, f.openRemove(t), keyEnter)
	begun, release := make(chan struct{}), make(chan struct{})
	remv(m).deleteDir = func(path string) error {
		close(begun)
		<-release
		if err != nil {
			return err
		}
		return os.RemoveAll(path)
	}
	m, cmd := m.Update(runes("1"))
	if remv(m).phase != remRemoving || cmd == nil {
		t.Fatalf("want the removal, phase = %v", remv(m).phase)
	}
	done = make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	<-begun
	return m, func() { close(release) }, done
}

// quitRemoval presses Ctrl+C, calls then, and returns the notes that Run prints
// once the work that has begun is finished.
func quitRemoval(t *testing.T, m tea.Model, then func()) []string {
	t.Helper()
	m, quit := send(t, m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if !quit {
		t.Fatal("Ctrl+C should quit")
	}
	m.(model).closeActive() // Run closes the view once more
	then()
	w, ok := m.(model).active.(waiter)
	if !ok {
		t.Fatal("the program does not wait for the removal")
	}
	return w.Wait()
}

func TestRemoveCtrlCFinishesRemoval(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	m, finish, _ := startRemoval(t, f, nil)

	if notes := quitRemoval(t, m, finish); len(notes) != 0 {
		t.Errorf("notes = %q; a success prints nothing", notes)
	}
	if exists(clone) || listDirs(t, f.cfg.WorkDir) != "" {
		t.Error("directory and entry should be removed")
	}
}

func TestRemoveCtrlCReportsFailedDeletion(t *testing.T) {
	const want = `grp/r: the directory could not be deleted: disk \x1b[31m error; the entry stays in the repo list`
	failure := errors.New("disk \x1b[31m\nerror")
	for name, quit := range map[string]func(*testing.T, tea.Model, func(), chan tea.Msg) []string{
		"deletion ends after Ctrl+C": func(t *testing.T, m tea.Model, finish func(), _ chan tea.Msg) []string {
			return quitRemoval(t, m, finish)
		},
		"result arrives after Ctrl+C": func(t *testing.T, m tea.Model, finish func(), done chan tea.Msg) []string {
			finish()
			msg := <-done
			return quitRemoval(t, m, func() { m.Update(msg) })
		},
		"result never arrives": func(t *testing.T, m tea.Model, finish func(), done chan tea.Msg) []string {
			finish()
			<-done
			return quitRemoval(t, m, func() {})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			f.remote(t, "r")
			f.clone(t, "r")
			m, finish, done := startRemoval(t, f, failure)
			if notes := quit(t, m, finish, done); len(notes) != 1 || notes[0] != want {
				t.Errorf("notes = %q, want %q", notes, want)
			}
			if got := listDirs(t, f.cfg.WorkDir); got != "r" {
				t.Errorf("repo list = %q; the entry must be kept", got)
			}
		})
	}
}

// An error the view has already shown is not repeated in the terminal.
func TestRemoveCtrlCDoesNotRepeatShownError(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	f.clone(t, "r")
	m, finish, done := startRemoval(t, f, errors.New("disk error"))
	finish()
	m, _ = send(t, m, <-done)
	if remv(m).phase != remResult {
		t.Fatalf("expected the error result:\n%s", m.View())
	}
	if notes := quitRemoval(t, m, func() {}); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
}

func TestRemoveCtrlCReportsFailedSave(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	m, finish, _ := startRemoval(t, f, nil)
	// The repo list becomes invalid while the directory is being deleted.
	if err := os.WriteFile(filepath.Join(f.cfg.WorkDir, config.LocalFile), []byte("repos:\n  - provider: p\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	notes := quitRemoval(t, m, finish)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "grp/r: the directory was deleted, but the entry could not be removed from the repo list: ") {
		t.Errorf("notes = %q; want one about the entry", notes)
	}
	if exists(clone) {
		t.Error("the directory should be deleted")
	}
}

func TestRemoveCtrlCBeforeRemovalBeginsKeepsRepo(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	m, _ := send(t, f.openRemove(t), keyEnter)
	m, cmd := m.Update(runes("1"))

	// The command is only run after the view has been closed.
	if notes := quitRemoval(t, m, func() { cmd() }); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
	if !exists(filepath.Join(clone, ".git")) || listDirs(t, f.cfg.WorkDir) != "r" {
		t.Error("nothing may be removed")
	}
}
