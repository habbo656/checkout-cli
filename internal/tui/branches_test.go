package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
)

// openBranches opens the view "Manage branches" through the real menu.
func (f *checkoutFixture) openBranches(t *testing.T) tea.Model {
	t.Helper()
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	menuItems = []menuItem{{"Manage branches", func(c *config.Config, id viewID) tea.Model {
		v := newBranchesView(c, id)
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

// flat returns the view without the frame and column separators: single spaces
// between the words in each line, so that tests do not depend on the column
// width.
func flat(view string) string {
	r := strings.NewReplacer("║", " ", "│", " ")
	lines := strings.Split(r.Replace(view), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, "\n")
}

func bv(m tea.Model) *branchesView { return m.(model).active.(*branchesView) }

// moveTo moves the cursor to the branch name with key presses.
func moveTo(t *testing.T, m tea.Model, name string) tea.Model {
	t.Helper()
	idx := -1
	for i, it := range bv(m).items {
		if it.name == name {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("branch %q is not in the list", name)
	}
	for bv(m).cursor > idx {
		m, _ = send(t, m, keyUp)
	}
	for bv(m).cursor < idx {
		m, _ = send(t, m, keyDown)
	}
	return m
}

func (v *branchesView) branch(t *testing.T, name string) branchItem {
	t.Helper()
	for _, it := range v.items {
		if it.name == name {
			return it
		}
	}
	t.Fatalf("branch %q is not in the list", name)
	return branchItem{}
}

// branchFixture: a checked-out repo "r" on main with the branches "merged"
// (merged), "dev" (merged) and "unmerged" (a commit of its own).
func branchFixture(t *testing.T) (*checkoutFixture, string) {
	t.Helper()
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "branch", "merged")
	gitIn(t, clone, "branch", "dev")
	gitIn(t, clone, "checkout", "-b", "unmerged")
	writeTestFile(t, clone, "u.txt", "u\n")
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-m", "u")
	gitIn(t, clone, "checkout", "main")
	return f, clone
}

func localBranches(t *testing.T, clone string) string {
	t.Helper()
	return strings.Join(strings.Fields(gitIn(t, clone, "for-each-ref", "--format=%(refname:short)", "refs/heads")), " ")
}

func TestBranchesListsOnlyCheckedOutRepos(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "present")
	f.remote(t, "missing")
	f.remote(t, "no-git")
	f.clone(t, "present")
	if err := os.Mkdir(filepath.Join(f.cfg.WorkDir, "no-git"), 0o755); err != nil {
		t.Fatal(err)
	}

	m := f.openBranches(t)
	v := bv(m)
	if len(v.repos) != 1 || v.repos[0].entry.Dir != "present" {
		t.Fatalf("want only the checked-out repo, got %+v", v.repos)
	}
	for _, want := range []string{"Manage branches", "Choose a repo (1 checked out)", "grp/present"} {
		if !strings.Contains(flat(m.View()), want) {
			t.Errorf("view does not contain %q:\n%s", want, m.View())
		}
	}
}

func TestBranchesEmptyList(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "missing")
	m := f.openBranches(t)
	if !strings.Contains(m.View(), "No repo in the repo list is checked out") {
		t.Errorf("expected a hint:\n%s", m.View())
	}
	// Enter has no effect, Esc leads back.
	if m, _ = send(t, m, keyEnter); bv(m).phase != phaseRepos {
		t.Error("Enter without repos must not open anything")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back to the menu")
	}
}

func TestBranchesInvalidRepoList(t *testing.T) {
	f := newCheckoutFixture(t)
	local := filepath.Join(f.cfg.WorkDir, config.LocalFile)
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("repos:\n  - provider: p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := f.openBranches(t)
	if !strings.Contains(m.View(), "The repo list cannot be read") {
		t.Errorf("expected an error:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); !inSubview(m) {
		t.Error("only Esc may have an effect")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back")
	}
}

func TestBranchesDeleteFlow(t *testing.T) {
	f, clone := branchFixture(t)
	m := f.openBranches(t)
	m, _ = send(t, m, keyEnter)
	v := bv(m)
	if v.phase != phaseBranches {
		t.Fatalf("phase = %v; want branches, error %v", v.phase, v.loadErr)
	}
	view := m.View()
	for _, want := range []string{"0 of 4 branches selected", "[-] main protected: default branch, current branch", "[ ] merged", "[ ] unmerged"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("view does not contain %q:\n%s", want, view)
		}
	}

	// A protected branch cannot be checked.
	m = moveTo(t, m, "main")
	m, _ = send(t, m, keySpace)
	if bv(m).branch(t, "main").checked {
		t.Error("main must not be selectable")
	}
	// Enter without a selection does not ask.
	if m, _ = send(t, m, keyEnter); bv(m).phase != phaseBranches {
		t.Error("Enter without a selection must not ask")
	}

	for _, name := range []string{"merged", "unmerged"} {
		m = moveTo(t, m, name)
		m, _ = send(t, m, keySpace)
	}
	if !strings.Contains(m.View(), "2 of 4 branches selected") {
		t.Errorf("expected the counter:\n%s", m.View())
	}

	// Confirmation: Cancel deletes nothing.
	m, _ = send(t, m, keyEnter)
	if bv(m).phase != phaseConfirm || !strings.Contains(m.View(), "? Delete 2 branches in grp/r?") {
		t.Fatalf("expected the prompt:\n%s", m.View())
	}
	m, _ = send(t, m, runes("2"))
	if bv(m).phase != phaseBranches || localBranches(t, clone) != "dev main merged unmerged" {
		t.Fatalf("Cancel must not delete anything: %s", localBranches(t, clone))
	}
	// Other keys do not delete either, only "1".
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, keyEnter)
	if localBranches(t, clone) != "dev main merged unmerged" {
		t.Fatalf("Enter in the prompt must not delete anything: %s", localBranches(t, clone))
	}
	m, _ = send(t, m, runes("1"))

	if bv(m).phase != phaseResult {
		t.Fatalf("phase = %v; want the result", bv(m).phase)
	}
	if got := localBranches(t, clone); got != "dev main unmerged" {
		t.Errorf("branches = %q; only merged should be deleted", got)
	}
	view = m.View()
	for _, want := range []string{"1 deleted · 1 not merged (not deleted) · 0 errors", "merged deleted", "unmerged not deleted: not merged"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("result does not contain %q:\n%s", want, view)
		}
	}

	// Esc: back to the repo selection, then to the menu; opening it again
	// reloads.
	m, _ = send(t, m, keyEsc)
	if bv(m).phase != phaseRepos {
		t.Fatalf("phase = %v; want the repo selection", bv(m).phase)
	}
	m, _ = send(t, m, keyEnter)
	if strings.Contains(flat(m.View()), "[ ] merged") || !strings.Contains(flat(m.View()), "[ ] dev") {
		t.Errorf("the list must be reloaded:\n%s", m.View())
	}
	m, _ = send(t, m, keyEsc)
	if m, quit := send(t, m, keyEsc); quit || inSubview(m) {
		t.Error("Esc in the repo selection should lead to the menu")
	}
}

func TestBranchesCurrentAndDefaultAreProtected(t *testing.T) {
	f, clone := branchFixture(t)
	gitIn(t, clone, "checkout", "dev")

	m, _ := send(t, f.openBranches(t), keyEnter)
	v := bv(m)
	if got := v.branch(t, "main").protect; got != "default branch" {
		t.Errorf("main: %q", got)
	}
	if got := v.branch(t, "dev").protect; got != "current branch" {
		t.Errorf("dev: %q", got)
	}
	for _, name := range []string{"main", "dev"} {
		m = moveTo(t, m, name)
		m, _ = send(t, m, keySpace)
		if bv(m).branch(t, name).checked {
			t.Errorf("%s must not be selectable", name)
		}
	}
	if !strings.Contains(flat(m.View()), "[-] dev protected: current branch") {
		t.Errorf("expected the protection to be visible:\n%s", m.View())
	}
}

func TestBranchesDetachedHEAD(t *testing.T) {
	f, clone := branchFixture(t)
	gitIn(t, clone, "checkout", "--detach")

	m, _ := send(t, f.openBranches(t), keyEnter)
	v := bv(m)
	if v.phase != phaseBranches || !v.detached {
		t.Fatalf("phase = %v, detached = %v", v.phase, v.detached)
	}
	if got := v.branch(t, "main").protect; got != "default branch" {
		t.Errorf("main: %q", got)
	}
	if got := v.branch(t, "dev").protect; got != "" {
		t.Errorf("dev should be deletable: %q", got)
	}
	if !strings.Contains(m.View(), "detached HEAD") {
		t.Errorf("expected a hint:\n%s", m.View())
	}
}

func TestBranchesUnknownDefaultBranchBlocks(t *testing.T) {
	f, clone := branchFixture(t)
	gitIn(t, clone, "remote", "remove", "origin")

	m, _ := send(t, f.openBranches(t), keyEnter)
	view := m.View()
	for _, want := range []string{"! default branch unknown", "Update the repo first"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("view does not contain %q:\n%s", want, view)
		}
	}
	// Nothing can be selected or deleted.
	m, _ = send(t, m, keySpace)
	m, _ = send(t, m, keyEnter)
	if bv(m).phase != phaseBranches {
		t.Error("without a default branch nothing may be asked")
	}
	if m, _ = send(t, m, keyEsc); bv(m).phase != phaseRepos {
		t.Error("Esc should lead back to the repo selection")
	}
}

func TestBranchesEscWhileLoadingIgnoresLateResult(t *testing.T) {
	f, _ := branchFixture(t)
	m := f.openBranches(t)
	v := bv(m)

	// Enter starts loading; the result is not there yet.
	m, cmd := m.Update(keyEnter)
	if bv(m).phase != phaseLoading || cmd == nil {
		t.Fatalf("want loading, phase = %v", bv(m).phase)
	}
	m, _ = send(t, m, keyEsc)
	if v.phase != phaseRepos {
		t.Fatalf("phase = %v; Esc should lead to the repo selection", v.phase)
	}
	// The late result changes nothing.
	m, _ = send(t, m, cmd())
	if v.phase != phaseRepos || v.items != nil {
		t.Errorf("a late result must not change anything: phase = %v", v.phase)
	}
}

func TestBranchesFailedDeleteIsReported(t *testing.T) {
	f, clone := branchFixture(t)
	m, _ := send(t, f.openBranches(t), keyEnter)
	m = moveTo(t, m, "dev")
	m, _ = send(t, m, keySpace)
	// The branch disappears before it is deleted.
	gitIn(t, clone, "branch", "-D", "dev")
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))

	if !strings.Contains(flat(m.View()), "0 deleted · 0 not merged (not deleted) · 1 errors") || !strings.Contains(flat(m.View()), "dev Error: git branch failed") {
		t.Errorf("expected an error:\n%s", m.View())
	}
}

func TestBranchesCountShownPerRepo(t *testing.T) {
	f, clone := branchFixture(t)
	gitIn(t, clone, "checkout", "dev") // the current branch does not count
	f.remote(t, "one")
	gitIn(t, f.clone(t, "one"), "branch", "x")
	f.remote(t, "broken")
	kaputt := f.clone(t, "broken")
	gitIn(t, kaputt, "remote", "remove", "origin")

	m := f.openBranches(t)
	view := m.View()
	for _, want := range []string{"p grp/r 2", "p grp/one 1", "p grp/broken Count unknown: default branch unknown"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("view does not contain %q:\n%s", want, view)
		}
	}
	// A failed repo entry does not prevent the selection.
	m, _ = send(t, m, keyDown)
	m, _ = send(t, m, keyDown)
	if m, _ = send(t, m, keyEnter); bv(m).phase != phaseBranches {
		t.Errorf("phase = %v; want branches", bv(m).phase)
	}
}

func TestBranchesCountDoesNotBlockSelection(t *testing.T) {
	f, _ := branchFixture(t)
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	var v *branchesView
	menuItems = []menuItem{{"Manage branches", func(c *config.Config, id viewID) tea.Model {
		v = newBranchesView(c, id)
		v.git = f.g
		return v
	}}}
	m := tea.Model(newModel(f.cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	// The count command is not run: the count is still missing, and the
	// selection works anyway.
	m, cmd := m.Update(runes("1"))
	if cmd == nil || !strings.Contains(flat(m.View()), "p grp/r …") {
		t.Fatalf("expected “(…)” to be shown:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); v.phase != phaseBranches {
		t.Fatalf("phase = %v; want branches", v.phase)
	}
	// The late result does not change the branch view, and the count is there
	// afterwards.
	m, _ = send(t, m, cmd())
	if v.phase != phaseBranches || !v.repos[0].counted || v.repos[0].count != 3 {
		t.Errorf("phase = %v, repo = %+v", v.phase, v.repos[0])
	}
	m, _ = send(t, m, keyEsc)
	if !strings.Contains(flat(m.View()), "p grp/r 3") {
		t.Errorf("expected the count:\n%s", m.View())
	}
}

func TestBranchesCountReloadedOnlyForDeletedRepo(t *testing.T) {
	f, clone := branchFixture(t)
	f.remote(t, "two")
	zwei := f.clone(t, "two")
	gitIn(t, zwei, "branch", "x")

	m := f.openBranches(t)
	view := m.View()
	for _, want := range []string{"p grp/r 3", "p grp/two 1"} {
		if !strings.Contains(flat(view), want) {
			t.Fatalf("view does not contain %q:\n%s", want, view)
		}
	}
	// Both repos change; branches are deleted only in "r".
	gitIn(t, zwei, "branch", "y")
	m, _ = send(t, m, keyEnter)
	m = moveTo(t, m, "merged")
	m, _ = send(t, m, keySpace)
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if localBranches(t, clone) != "dev main unmerged" {
		t.Fatalf("merged should be deleted: %s", localBranches(t, clone))
	}

	m, _ = send(t, m, keyEsc)
	view = m.View()
	for _, want := range []string{"p grp/r 2", "p grp/two 1"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("view does not contain %q:\n%s", want, view)
		}
	}
}

func TestBranchesCountRefreshDoesNotChainToOtherRepos(t *testing.T) {
	f, _ := branchFixture(t)
	f.remote(t, "two")
	f.clone(t, "two")
	m := f.openBranches(t)
	v := bv(m)

	// The result of a reload does not trigger another repo.
	if _, cmd := v.Update(branchCountMsg{idx: 0, count: 1, refresh: true}); cmd != nil {
		t.Error("a reload must not load another count")
	}
	if v.repos[0].count != 1 {
		t.Errorf("count = %d; want 1", v.repos[0].count)
	}
	if _, cmd := v.Update(branchCountMsg{idx: 0, count: 1}); cmd == nil {
		t.Error("the first load should trigger the next repo")
	}
}

// The view fills the terminal exactly, at 80×24 and larger, in every phase.
func TestBranchesLayoutFillsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}} {
		w, h := size[0], size[1]
		f, _ := branchFixture(t)
		m := f.openBranches(t)
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		checkSizes(t, m, w, h) // repo selection
		m, _ = send(t, m, keyEnter)
		checkSizes(t, m, w, h) // branch list
		m = moveTo(t, m, "merged")
		m, _ = send(t, m, keySpace)
		m, _ = send(t, m, keyEnter)
		checkSizes(t, m, w, h) // prompt
		m, _ = send(t, m, runes("1"))
		checkSizes(t, m, w, h) // result
		if !strings.Contains(m.View(), "Esc back to the repo selection") {
			t.Errorf("expected the key bar:\n%s", m.View())
		}
	}
}

func TestBranchesLayoutScrollsLongList(t *testing.T) {
	f, clone := branchFixture(t)
	for i := 0; i < 40; i++ {
		gitIn(t, clone, "branch", fmt.Sprintf("b%02d", i))
	}
	m := f.openBranches(t)
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = send(t, m, keyEnter)
	for range 30 {
		m, _ = send(t, m, keyDown)
	}
	checkSize(t, m.View(), 80, 24)
	if view := flat(m.View()); !strings.Contains(view, "[ ] "+bv(m).items[30].name) {
		t.Errorf("the cursor must be visible:\n%s", m.View())
	}
}

func TestBranchesWithTagOfSameName(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "branch", "rel")
	gitIn(t, clone, "checkout", "-b", "dev")
	for _, tag := range []string{"rel", "main", "dev"} {
		gitIn(t, clone, "tag", tag)
	}

	m, _ := send(t, f.openBranches(t), keyEnter)
	for name, want := range map[string]string{"main": "default branch", "dev": "current branch", "rel": ""} {
		if got := bv(m).branch(t, name).protect; got != want {
			t.Errorf("protection of %s = %q; want %q", name, got, want)
		}
	}
	m = moveTo(t, m, "rel")
	m, _ = send(t, m, keySpace)
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if !strings.Contains(flat(m.View()), "rel deleted") {
		t.Errorf("expected the deletion:\n%s", m.View())
	}
	// Only the branch is gone, the tag with the same name stays.
	if got := strings.Fields(gitIn(t, clone, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags")); strings.Join(got, " ") !=
		"refs/heads/dev refs/heads/main refs/tags/dev refs/tags/main refs/tags/rel" {
		t.Errorf("refs = %v", got)
	}
}

// After a run that fetched the remote state, a squash-merged branch is deleted
// and a pushed branch that was not merged is kept, even though both are gone on
// the remote. "Remove repository" warns only about the second one.
func TestBranchesAndRemoveAfterRun(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	clone := f.clone(t, "r")
	for _, name := range []string{"squashed", "open"} {
		gitIn(t, clone, "checkout", "--no-track", "-b", name, "origin/main")
		for _, step := range []string{"1", "2"} {
			writeTestFile(t, clone, name+".txt", step+"\n")
			gitIn(t, clone, "add", ".")
			gitIn(t, clone, "commit", "-m", name+step)
		}
		gitIn(t, clone, "push", "-u", remote, name)
		gitIn(t, clone, "fetch", remote, "+refs/heads/*:refs/remotes/origin/*")
		gitIn(t, clone, "config", "branch."+name+".remote", "origin")
	}
	gitIn(t, clone, "checkout", "main")
	gitIn(t, remote, "merge", "--squash", "squashed")
	gitIn(t, remote, "commit", "-m", "squash")
	gitIn(t, remote, "branch", "-D", "squashed", "open")

	m := f.open(t)
	send(t, m, keyEnter)
	if refs := gitIn(t, clone, "for-each-ref", "--format=%(refname)", "refs/remotes/origin"); strings.Contains(refs, "squashed") || strings.Contains(refs, "open") {
		t.Errorf("outdated remote branches after the run:\n%s", refs)
	}

	m, _ = send(t, f.openRemove(t), keyEnter)
	view := flat(m.View())
	if !strings.Contains(view, "branch open: 2 commits not in any remote branch") || strings.Contains(view, "squashed") {
		t.Errorf("want a warning only about open:\n%s", view)
	}

	m, _ = send(t, f.openBranches(t), keyEnter)
	for _, name := range []string{"squashed", "open"} {
		m = moveTo(t, m, name)
		m, _ = send(t, m, keySpace)
	}
	m, _ = send(t, m, keyEnter)
	if view := m.View(); strings.Contains(view, "git branch") {
		t.Errorf("the prompt names a git command:\n%s", view)
	}
	m, _ = send(t, m, runes("1"))
	view = flat(m.View())
	for _, want := range []string{"squashed deleted", "open not deleted: not merged"} {
		if !strings.Contains(view, want) {
			t.Errorf("result does not contain %q:\n%s", want, view)
		}
	}
	if got := localBranches(t, clone); got != "main open" {
		t.Errorf("branches = %q; want main and open", got)
	}
}
