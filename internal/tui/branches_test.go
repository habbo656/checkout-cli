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

// openBranches öffnet die Ansicht „Branches pflegen“ über das echte Menü.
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
		t.Fatal("Ansicht erwartet")
	}
	return m
}

// flat gibt die Ansicht ohne Rahmen und Spaltentrenner zurück: pro Zeile
// einfache Leerzeichen zwischen den Wörtern, damit Tests nicht an der
// Spaltenbreite hängen.
func flat(view string) string {
	r := strings.NewReplacer("║", " ", "│", " ")
	lines := strings.Split(r.Replace(view), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, "\n")
}

func bv(m tea.Model) *branchesView { return m.(model).active.(*branchesView) }

// moveTo setzt den Cursor mit Tastendrücken auf den Branch name.
func moveTo(t *testing.T, m tea.Model, name string) tea.Model {
	t.Helper()
	idx := -1
	for i, it := range bv(m).items {
		if it.name == name {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("Branch %q nicht in der Liste", name)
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
	t.Fatalf("Branch %q nicht in der Liste", name)
	return branchItem{}
}

// branchFixture: ein ausgechecktes Repo „r“ auf main mit den Branches
// „gemergt“ (gemergt), „dev“ (gemergt) und „ungemergt“ (eigener Commit).
func branchFixture(t *testing.T) (*checkoutFixture, string) {
	t.Helper()
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "branch", "gemergt")
	gitIn(t, clone, "branch", "dev")
	gitIn(t, clone, "checkout", "-b", "ungemergt")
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
	f.remote(t, "da")
	f.remote(t, "fehlt")
	f.remote(t, "kein-git")
	f.clone(t, "da")
	if err := os.Mkdir(filepath.Join(f.cfg.WorkDir, "kein-git"), 0o755); err != nil {
		t.Fatal(err)
	}

	m := f.openBranches(t)
	v := bv(m)
	if len(v.repos) != 1 || v.repos[0].entry.Dir != "da" {
		t.Fatalf("erwartet nur das ausgecheckte Repo, bekam %+v", v.repos)
	}
	for _, want := range []string{"Manage branches", "Choose a repo (1 checked out)", "grp/da"} {
		if !strings.Contains(flat(m.View()), want) {
			t.Errorf("View enthält %q nicht:\n%s", want, m.View())
		}
	}
}

func TestBranchesEmptyList(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "fehlt")
	m := f.openBranches(t)
	if !strings.Contains(m.View(), "No repo in the repo list is checked out") {
		t.Errorf("Hinweis erwartet:\n%s", m.View())
	}
	// Enter wirkt nicht, Esc führt zurück.
	if m, _ = send(t, m, keyEnter); bv(m).phase != phaseRepos {
		t.Error("Enter ohne Repos darf nichts öffnen")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll ins Menü zurückführen")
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
		t.Errorf("Fehler erwartet:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); !inSubview(m) {
		t.Error("nur Esc darf wirken")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll zurückführen")
	}
}

func TestBranchesDeleteFlow(t *testing.T) {
	f, clone := branchFixture(t)
	m := f.openBranches(t)
	m, _ = send(t, m, keyEnter)
	v := bv(m)
	if v.phase != phaseBranches {
		t.Fatalf("phase = %v; Branches erwartet, Fehler %v", v.phase, v.loadErr)
	}
	view := m.View()
	for _, want := range []string{"0 of 4 branches selected", "[-] main protected: default branch, current branch", "[ ] gemergt", "[ ] ungemergt"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("View enthält %q nicht:\n%s", want, view)
		}
	}

	// Geschützter Branch lässt sich nicht ankreuzen.
	m = moveTo(t, m, "main")
	m, _ = send(t, m, keySpace)
	if bv(m).branch(t, "main").checked {
		t.Error("main darf nicht auswählbar sein")
	}
	// Enter ohne Auswahl fragt nicht.
	if m, _ = send(t, m, keyEnter); bv(m).phase != phaseBranches {
		t.Error("Enter ohne Auswahl darf nicht nachfragen")
	}

	for _, name := range []string{"gemergt", "ungemergt"} {
		m = moveTo(t, m, name)
		m, _ = send(t, m, keySpace)
	}
	if !strings.Contains(m.View(), "2 of 4 branches selected") {
		t.Errorf("Zähler erwartet:\n%s", m.View())
	}

	// Bestätigung: Abbrechen löscht nichts.
	m, _ = send(t, m, keyEnter)
	if bv(m).phase != phaseConfirm || !strings.Contains(m.View(), "? Delete 2 branches in grp/r with `git branch -d`?") {
		t.Fatalf("Nachfrage erwartet:\n%s", m.View())
	}
	m, _ = send(t, m, runes("2"))
	if bv(m).phase != phaseBranches || localBranches(t, clone) != "dev gemergt main ungemergt" {
		t.Fatalf("Abbrechen darf nichts löschen: %s", localBranches(t, clone))
	}
	// Auch andere Tasten löschen nicht, nur „1“.
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, keyEnter)
	if localBranches(t, clone) != "dev gemergt main ungemergt" {
		t.Fatalf("Enter in der Nachfrage darf nichts löschen: %s", localBranches(t, clone))
	}
	m, _ = send(t, m, runes("1"))

	if bv(m).phase != phaseResult {
		t.Fatalf("phase = %v; Ergebnis erwartet", bv(m).phase)
	}
	if got := localBranches(t, clone); got != "dev main ungemergt" {
		t.Errorf("Branches = %q; nur gemergt soll gelöscht sein", got)
	}
	view = m.View()
	for _, want := range []string{"1 deleted · 1 not merged (not deleted) · 0 errors", "gemergt deleted", "ungemergt not deleted: not merged"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("Ergebnis enthält %q nicht:\n%s", want, view)
		}
	}

	// Esc: zurück zur Repo-Auswahl, dann ins Menü; erneutes Öffnen lädt neu.
	m, _ = send(t, m, keyEsc)
	if bv(m).phase != phaseRepos {
		t.Fatalf("phase = %v; Repo-Auswahl erwartet", bv(m).phase)
	}
	m, _ = send(t, m, keyEnter)
	if strings.Contains(flat(m.View()), "[ ] gemergt") || !strings.Contains(flat(m.View()), "[ ] dev") {
		t.Errorf("Liste muss neu geladen sein:\n%s", m.View())
	}
	m, _ = send(t, m, keyEsc)
	if m, quit := send(t, m, keyEsc); quit || inSubview(m) {
		t.Error("Esc in der Repo-Auswahl soll ins Menü führen")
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
			t.Errorf("%s darf nicht auswählbar sein", name)
		}
	}
	if !strings.Contains(flat(m.View()), "[-] dev protected: current branch") {
		t.Errorf("Sperre sichtbar erwartet:\n%s", m.View())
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
		t.Errorf("dev soll löschbar sein: %q", got)
	}
	if !strings.Contains(m.View(), "detached HEAD") {
		t.Errorf("Hinweis erwartet:\n%s", m.View())
	}
}

func TestBranchesUnknownDefaultBranchBlocks(t *testing.T) {
	f, clone := branchFixture(t)
	gitIn(t, clone, "remote", "remove", "origin")

	m, _ := send(t, f.openBranches(t), keyEnter)
	view := m.View()
	for _, want := range []string{"! default branch unknown", "Update the repo first"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("View enthält %q nicht:\n%s", want, view)
		}
	}
	// Nichts lässt sich auswählen oder löschen.
	m, _ = send(t, m, keySpace)
	m, _ = send(t, m, keyEnter)
	if bv(m).phase != phaseBranches {
		t.Error("ohne Default-Branch darf nichts nachgefragt werden")
	}
	if m, _ = send(t, m, keyEsc); bv(m).phase != phaseRepos {
		t.Error("Esc soll zur Repo-Auswahl zurückführen")
	}
}

func TestBranchesEscWhileLoadingIgnoresLateResult(t *testing.T) {
	f, _ := branchFixture(t)
	m := f.openBranches(t)
	v := bv(m)

	// Enter startet das Laden; das Ergebnis liegt noch nicht vor.
	m, cmd := m.Update(keyEnter)
	if bv(m).phase != phaseLoading || cmd == nil {
		t.Fatalf("Laden erwartet, phase = %v", bv(m).phase)
	}
	m, _ = send(t, m, keyEsc)
	if v.phase != phaseRepos {
		t.Fatalf("phase = %v; Esc soll zur Repo-Auswahl führen", v.phase)
	}
	// Das verspätete Ergebnis ändert nichts.
	m, _ = send(t, m, cmd())
	if v.phase != phaseRepos || v.items != nil {
		t.Errorf("verspätetes Ergebnis darf nichts ändern: phase = %v", v.phase)
	}
}

func TestBranchesFailedDeleteIsReported(t *testing.T) {
	f, clone := branchFixture(t)
	m, _ := send(t, f.openBranches(t), keyEnter)
	m = moveTo(t, m, "dev")
	m, _ = send(t, m, keySpace)
	// Der Branch verschwindet, bevor gelöscht wird.
	gitIn(t, clone, "branch", "-D", "dev")
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))

	if !strings.Contains(flat(m.View()), "0 deleted · 0 not merged (not deleted) · 1 errors") || !strings.Contains(flat(m.View()), "dev Error: git branch failed") {
		t.Errorf("Fehler erwartet:\n%s", m.View())
	}
}

func TestBranchesCountShownPerRepo(t *testing.T) {
	f, clone := branchFixture(t)
	gitIn(t, clone, "checkout", "dev") // aktueller Branch zählt nicht mit
	f.remote(t, "eins")
	gitIn(t, f.clone(t, "eins"), "branch", "x")
	f.remote(t, "kaputt")
	kaputt := f.clone(t, "kaputt")
	gitIn(t, kaputt, "remote", "remove", "origin")

	m := f.openBranches(t)
	view := m.View()
	for _, want := range []string{"p grp/r 2", "p grp/eins 1", "p grp/kaputt Count unknown: default branch unknown"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("View enthält %q nicht:\n%s", want, view)
		}
	}
	// Ein gescheiterter Repo-Eintrag hindert die Auswahl nicht.
	m, _ = send(t, m, keyDown)
	m, _ = send(t, m, keyDown)
	if m, _ = send(t, m, keyEnter); bv(m).phase != phaseBranches {
		t.Errorf("phase = %v; Branches erwartet", bv(m).phase)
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
	// Die Anzahl wird nicht ausgeführt: Sie fehlt noch, die Auswahl wirkt trotzdem.
	m, cmd := m.Update(runes("1"))
	if cmd == nil || !strings.Contains(flat(m.View()), "p grp/r …") {
		t.Fatalf("Anzeige „(…)“ erwartet:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); v.phase != phaseBranches {
		t.Fatalf("phase = %v; Branches erwartet", v.phase)
	}
	// Das späte Ergebnis ändert die Branch-Ansicht nicht, die Anzahl ist danach da.
	m, _ = send(t, m, cmd())
	if v.phase != phaseBranches || !v.repos[0].counted || v.repos[0].count != 3 {
		t.Errorf("phase = %v, Repo = %+v", v.phase, v.repos[0])
	}
	m, _ = send(t, m, keyEsc)
	if !strings.Contains(flat(m.View()), "p grp/r 3") {
		t.Errorf("Anzahl erwartet:\n%s", m.View())
	}
}

func TestBranchesCountReloadedOnlyForDeletedRepo(t *testing.T) {
	f, clone := branchFixture(t)
	f.remote(t, "zwei")
	zwei := f.clone(t, "zwei")
	gitIn(t, zwei, "branch", "x")

	m := f.openBranches(t)
	view := m.View()
	for _, want := range []string{"p grp/r 3", "p grp/zwei 1"} {
		if !strings.Contains(flat(view), want) {
			t.Fatalf("View enthält %q nicht:\n%s", want, view)
		}
	}
	// Beide Repos ändern sich; nur in „r“ wird gelöscht.
	gitIn(t, zwei, "branch", "y")
	m, _ = send(t, m, keyEnter)
	m = moveTo(t, m, "gemergt")
	m, _ = send(t, m, keySpace)
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if localBranches(t, clone) != "dev main ungemergt" {
		t.Fatalf("gemergt soll gelöscht sein: %s", localBranches(t, clone))
	}

	m, _ = send(t, m, keyEsc)
	view = m.View()
	for _, want := range []string{"p grp/r 2", "p grp/zwei 1"} {
		if !strings.Contains(flat(view), want) {
			t.Errorf("View enthält %q nicht:\n%s", want, view)
		}
	}
}

func TestBranchesCountRefreshDoesNotChainToOtherRepos(t *testing.T) {
	f, _ := branchFixture(t)
	f.remote(t, "zwei")
	f.clone(t, "zwei")
	m := f.openBranches(t)
	v := bv(m)

	// Das Ergebnis eines Neuladens stößt kein weiteres Repo an.
	if _, cmd := v.Update(branchCountMsg{idx: 0, count: 1, refresh: true}); cmd != nil {
		t.Error("Neuladen darf keine weitere Anzahl laden")
	}
	if v.repos[0].count != 1 {
		t.Errorf("count = %d; 1 erwartet", v.repos[0].count)
	}
	if _, cmd := v.Update(branchCountMsg{idx: 0, count: 1}); cmd == nil {
		t.Error("das Erstladen soll das nächste Repo anstoßen")
	}
}

// Die Ansicht füllt das Terminal genau, bei 80×24 und größer, in jeder Phase.
func TestBranchesLayoutFillsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}} {
		w, h := size[0], size[1]
		f, _ := branchFixture(t)
		m := f.openBranches(t)
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		checkSizes(t, m, w, h) // Repo-Auswahl
		m, _ = send(t, m, keyEnter)
		checkSizes(t, m, w, h) // Branch-Liste
		m = moveTo(t, m, "gemergt")
		m, _ = send(t, m, keySpace)
		m, _ = send(t, m, keyEnter)
		checkSizes(t, m, w, h) // Nachfrage
		m, _ = send(t, m, runes("1"))
		checkSizes(t, m, w, h) // Ergebnis
		if !strings.Contains(m.View(), "Esc back to the repo selection") {
			t.Errorf("Tastenleiste erwartet:\n%s", m.View())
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
		t.Errorf("Cursor muss sichtbar sein:\n%s", m.View())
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
			t.Errorf("Schutz von %s = %q; erwartet %q", name, got, want)
		}
	}
	m = moveTo(t, m, "rel")
	m, _ = send(t, m, keySpace)
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if !strings.Contains(flat(m.View()), "rel deleted") {
		t.Errorf("Löschen erwartet:\n%s", m.View())
	}
	// Nur der Branch ist weg, das gleichnamige Tag bleibt.
	if got := strings.Fields(gitIn(t, clone, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags")); strings.Join(got, " ") !=
		"refs/heads/dev refs/heads/main refs/tags/dev refs/tags/main refs/tags/rel" {
		t.Errorf("Refs = %v", got)
	}
}
