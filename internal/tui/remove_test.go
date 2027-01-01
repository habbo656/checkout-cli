package tui

import (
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

// openRemove öffnet die Ansicht „Repository entfernen“ über das echte Menü.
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
		t.Fatal("Ansicht erwartet")
	}
	return m
}

func remv(m tea.Model) *removeView { return m.(model).active.(*removeView) }

// listDirs liefert die Verzeichnisnamen der gespeicherten Repo-Liste.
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
		t.Fatalf("Repo-Auswahl erwartet:\n%s", m.View())
	}
	m, _ = send(t, m, keyEnter)
	view := flat(m.View())
	if remv(m).phase != remConfirm || !strings.Contains(view, "? Delete directory a and remove grp/a from the repo list?") || strings.Contains(view, "Warning") {
		t.Fatalf("Nachfrage ohne Warnung erwartet:\n%s", view)
	}
	// Enter bestätigt nicht, nur „1“.
	m, _ = send(t, m, keyEnter)
	if remv(m).phase != remConfirm || !exists(clone) {
		t.Fatal("Enter darf nichts entfernen")
	}
	m, _ = send(t, m, runes("1"))

	if exists(clone) || !exists(filepath.Join(f.cfg.WorkDir, "b")) {
		t.Error("nur der Ordner a soll gelöscht sein")
	}
	if got := listDirs(t, f.cfg.WorkDir); got != "b" {
		t.Errorf("Repo-Liste = %q, erwartet \"b\"", got)
	}
	// Direkt zurück in der Auswahl: der Eintrag ist weg, die Meldung steht da.
	if remv(m).phase != remRepos || len(remv(m).repos) != 1 || !strings.Contains(m.View(), "grp/b") || strings.Contains(m.View(), "grp/a │") {
		t.Errorf("Auswahl ohne a erwartet:\n%s", m.View())
	}
	if !strings.Contains(flat(m.View()), "grp/a removed") || !strings.Contains(flat(m.View()), "Choose a repo (1 in the repo list)") {
		t.Errorf("Erfolgsmeldung erwartet:\n%s", m.View())
	}
	// Die Meldung verschwindet mit der nächsten Taste.
	m, _ = send(t, m, keyDown)
	if strings.Contains(m.View(), "removed") {
		t.Errorf("Meldung soll verschwinden:\n%s", m.View())
	}
}

func TestRemoveWarnsAboutUnsecuredWork(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	// Commit vor dem Upstream auf main, Branch ohne Upstream, untracked File.
	writeTestFile(t, clone, "m.txt", "m\n")
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-m", "m")
	gitIn(t, clone, "checkout", "--no-track", "-b", "feature/x", "origin/main")
	writeTestFile(t, clone, "x.txt", "x\n")
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-m", "x")
	writeTestFile(t, clone, "neu.txt", "neu\n")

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
			t.Errorf("Nachfrage enthält %q nicht:\n%s", want, view)
		}
	}

	// Abbrechen löscht nichts, die Auswahl bleibt.
	m, _ = send(t, m, runes("2"))
	if remv(m).phase != remRepos || !exists(clone) || listDirs(t, f.cfg.WorkDir) != "r" {
		t.Fatal("Abbrechen darf nichts entfernen")
	}
	// Esc in der Nachfrage ebenso.
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, keyEsc)
	if remv(m).phase != remRepos || !exists(clone) {
		t.Fatal("Esc darf nichts entfernen")
	}
	// Nach Bestätigung wird trotz Warnung entfernt.
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if remv(m).phase != remRepos || exists(clone) || listDirs(t, f.cfg.WorkDir) != "" {
		t.Error("Ordner und Eintrag sollen entfernt sein")
	}
}

func TestRemoveMissingFolderRemovesOnlyEntry(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "fehlt")
	f.remote(t, "da")
	f.clone(t, "da")

	m := f.openRemove(t)
	if !strings.Contains(m.View(), "grp/da") || !strings.Contains(flat(m.View()), "grp/fehlt p not checked out") {
		t.Fatalf("Markierung erwartet:\n%s", m.View())
	}
	m, _ = send(t, m, keyEnter) // der erste Eintrag ist „fehlt“
	if remv(m).repos[remv(m).repo].entry.Dir != "fehlt" {
		t.Fatalf("erster Eintrag sollte fehlt sein: %+v", remv(m).repos)
	}
	view := flat(m.View())
	if remv(m).phase != remConfirm || !strings.Contains(view, "does not exist") || !strings.Contains(view, "? Remove entry grp/fehlt from the repo list?") {
		t.Fatalf("Nachfrage für fehlenden Ordner erwartet:\n%s", view)
	}
	m, _ = send(t, m, runes("1"))
	if got := listDirs(t, f.cfg.WorkDir); got != "da" {
		t.Errorf("Repo-Liste = %q, erwartet \"da\"", got)
	}
	if !exists(filepath.Join(f.cfg.WorkDir, "da")) {
		t.Error("anderer Ordner darf nicht berührt werden")
	}
	if remv(m).phase != remRepos || !strings.Contains(flat(m.View()), "grp/fehlt removed") {
		t.Errorf("Auswahl mit Erfolgsmeldung erwartet:\n%s", m.View())
	}
}

func TestRemoveDeleteErrorKeepsEntry(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("Schreibschutz greift hier nicht")
	}
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")

	m, _ := send(t, f.openRemove(t), keyEnter)
	if remv(m).phase != remConfirm {
		t.Fatalf("Nachfrage erwartet:\n%s", m.View())
	}
	// Der Ordner wird schreibgeschützt: Löschen scheitert.
	if err := os.Chmod(clone, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(clone, 0o755) })
	m, _ = send(t, m, runes("1"))

	if !strings.Contains(flat(m.View()), "! The directory could not be deleted:") || !strings.Contains(flat(m.View()), "The entry stays in the repo list.") {
		t.Errorf("Fehlermeldung erwartet:\n%s", m.View())
	}
	if got := listDirs(t, f.cfg.WorkDir); got != "r" {
		t.Errorf("Repo-Liste = %q; der Eintrag muss bleiben", got)
	}
	// Der Eintrag bleibt auch in der Auswahl.
	m, _ = send(t, m, keyEsc)
	if len(remv(m).repos) != 1 {
		t.Errorf("Eintrag muss in der Auswahl bleiben: %+v", remv(m).repos)
	}
}

func TestRemoveSaveErrorShowsResult(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("Schreibschutz greift hier nicht")
	}
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")

	m, _ := send(t, f.openRemove(t), keyEnter)
	// Die Config-Datei lässt sich nicht mehr schreiben.
	dir := filepath.Dir(filepath.Join(f.cfg.WorkDir, config.LocalFile))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	m, _ = send(t, m, runes("1"))

	if remv(m).phase != remResult || exists(clone) || !strings.Contains(flat(m.View()), "! The entry could not be removed from the repo list:") {
		t.Errorf("Ergebnis mit Fehler erwartet:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEsc); remv(m).phase != remRepos || len(remv(m).repos) != 1 || strings.Contains(m.View(), "grp/r removed") {
		t.Errorf("Eintrag bleibt in der Auswahl, keine Erfolgsmeldung:\n%s", m.View())
	}
}

// Nach dem Entfernen steht der Cursor auf dem Nachbarn, am Ende auf dem
// letzten Eintrag; die letzte Entfernung hinterlässt eine leere Liste mit Meldung.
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
		t.Fatalf("Cursor soll auf c stehen: %+v", v.cursor)
	}
	remove() // c, der letzte Eintrag: Cursor rückt auf a
	if v := remv(m); v.cursor != 0 || v.repos[v.cursor].entry.Dir != "a" {
		t.Fatalf("Cursor soll auf a stehen: %+v", v.cursor)
	}
	remove()
	v := remv(m)
	if v.phase != remRepos || v.cursor != 0 || len(v.repos) != 0 || listDirs(t, f.cfg.WorkDir) != "" {
		t.Fatalf("leere Liste erwartet: %+v", v.repos)
	}
	view := flat(m.View())
	if !strings.Contains(view, "The repo list is empty.") || !strings.Contains(view, "grp/a removed") {
		t.Errorf("leere Liste mit Meldung erwartet:\n%s", view)
	}
	checkSize(t, m.View(), 100, 30)
	if m, _ = send(t, m, keyEnter); !inSubview(m) || strings.Contains(m.View(), "removed") {
		t.Error("Meldung soll verschwinden, Enter darf nichts öffnen")
	}
}

func TestRemoveFolderWithoutGitIsNotDeleted(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	dir := filepath.Join(f.cfg.WorkDir, "r")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "wichtig.txt", "daten\n")

	m, _ := send(t, f.openRemove(t), keyEnter)
	view := flat(m.View())
	for _, want := range []string{"! Unsecured work cannot be checked: the directory is not a git repo", "The repo will not be removed."} {
		if !strings.Contains(view, want) {
			t.Errorf("View enthält %q nicht:\n%s", want, view)
		}
	}
	// „1“ wirkt nicht.
	m, _ = send(t, m, runes("1"))
	if remv(m).phase != remConfirm || !exists(filepath.Join(dir, "wichtig.txt")) || listDirs(t, f.cfg.WorkDir) != "r" {
		t.Fatal("nichts darf entfernt werden")
	}
	if m, _ = send(t, m, keyEsc); remv(m).phase != remRepos {
		t.Error("Esc soll zur Auswahl führen")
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
		t.Fatalf("Prüfung erwartet, phase = %v", v.phase)
	}
	m, _ = send(t, m, keyEsc)
	if v.phase != remRepos {
		t.Fatalf("phase = %v; Esc soll zur Auswahl führen", v.phase)
	}
	m, _ = send(t, m, cmd())
	if v.phase != remRepos {
		t.Errorf("verspätetes Ergebnis darf nichts ändern: phase = %v", v.phase)
	}
}

func TestRemoveEmptyAndInvalidList(t *testing.T) {
	f := newCheckoutFixture(t)
	m := f.openRemove(t)
	if !strings.Contains(flat(m.View()), "The repo list is empty.") {
		t.Errorf("Hinweis erwartet:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); !inSubview(m) || remv(m).phase != remRepos {
		t.Error("Enter ohne Repos darf nichts öffnen")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll ins Menü zurückführen")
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
		t.Errorf("Fehler erwartet:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); !inSubview(m) {
		t.Error("nur Esc darf wirken")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll zurückführen")
	}
}

// unsecuredClone legt einen Klon mit uncommitteten Änderungen und n Branches
// ohne Upstream (je ein Commit) an.
func (f *checkoutFixture) unsecuredClone(t *testing.T, name string, n int) {
	t.Helper()
	clone := f.clone(t, name)
	for i := 0; i < n; i++ {
		gitIn(t, clone, "checkout", "--no-track", "-b", fmt.Sprintf("feature/f%02d", i), "origin/main")
		writeTestFile(t, clone, "x.txt", fmt.Sprintf("%d\n", i))
		gitIn(t, clone, "add", ".")
		gitIn(t, clone, "commit", "-m", "x")
	}
	writeTestFile(t, clone, "neu.txt", "neu\n")
}

// Jeder Schritt der Ansicht füllt das Terminal genau (Breite × Höhe).
func TestRemoveLayoutFillsTerminal(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "sauber")
	f.remote(t, "ungesichert")
	f.remote(t, "fehlt")
	f.clone(t, "sauber")
	f.unsecuredClone(t, "ungesichert", 3)

	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]
		m := f.openRemove(t)
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		checkSizes(t, m, w, h)   // Auswahl
		for i := 0; i < 3; i++ { // sauber, ungesichert, fehlt
			if i > 0 {
				m, _ = send(t, m, keyDown)
			}
			var cmd tea.Cmd
			m, cmd = m.Update(keyEnter)
			if remv(m).phase == remChecking {
				checkSizes(t, m, w, h) // Prüfung läuft
				m, _ = send(t, m, cmd())
			}
			if remv(m).phase != remConfirm {
				t.Fatalf("Nachfrage erwartet:\n%s", m.View())
			}
			checkSizes(t, m, w, h)
			m, _ = send(t, m, keyEsc)
		}
	}

	// Auswahl mit Erfolgsmeldung, leere Liste, Fehleransicht.
	m := f.openRemove(t)
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("1"))
	if !strings.Contains(m.View(), "removed") {
		t.Fatalf("Erfolgsmeldung erwartet:\n%s", m.View())
	}
	checkSizes(t, m, 80, 24)

	e := newCheckoutFixture(t)
	m = e.openRemove(t)
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	checkSizes(t, m, 80, 24)
}

// Auch bei vielen Branches bleiben Warnung, Nachfrage und Tastenleiste
// sichtbar; die Branch-Liste wird gekürzt.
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
				t.Errorf("%dx%d: %q fehlt:\n%s", w, h, want, view)
			}
		}
		shown := strings.Count(flatView, "- branch feature/")
		if h <= 24 && (shown >= 20 || !strings.Contains(flatView, fmt.Sprintf("… and %d more branches", 20-shown))) {
			t.Errorf("%dx%d: gekürzte Liste mit Rest erwartet (%d gezeigt):\n%s", w, h, shown, view)
		}
		if h == 40 && shown != 20 {
			t.Errorf("%dx%d: alle 20 Branches erwartet, %d gezeigt", w, h, shown)
		}
	}
}

// Die Warnung ist rot hinterlegt, die Nachfrage gelb.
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
			t.Errorf("Zeile mit %q sollte rot hinterlegt sein: %q", want, line)
		}
	}
}

// Die Tastenleisten der Ansicht passen bei 80 Spalten vollständig.
func TestRemoveKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"Auswahl": keysRemRepos, "Prüfung": keysRemCheck, "Nachfrage": keysRemAsk, "Ergebnis": keysRemResult, "Zurück": keysRemBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q fehlt in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

// Der Cursor bleibt in allen Schritten sichtbar, auch wenn der Statusbereich
// wächst (Nachfrage mit Warnung).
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
	m, _ = send(t, m, keyEnter) // Ordner fehlt: gleich zur Nachfrage
	if remv(m).phase != remConfirm {
		t.Fatalf("Nachfrage erwartet:\n%s", m.View())
	}
	lines := strings.Split(m.View(), "\n")
	lh := remv(m).listHeight()
	if table := strings.Join(lines[3:3+lh], "\n"); !strings.Contains(table, "grp/r29") {
		t.Errorf("Cursorzeile nicht in der Tabelle:\n%s", m.View())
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
		t.Fatalf("Nachfrage ohne Warnung erwartet:\n%s", m.View())
	}
	m, _ = send(t, m, runes("1"))
	if remv(m).phase != remRepos || exists(clone) || listDirs(t, f.cfg.WorkDir) != "" {
		t.Error("Ordner und Eintrag sollen entfernt sein")
	}
}
