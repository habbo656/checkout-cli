package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
)

// openRemove öffnet die Ansicht „Repository entfernen“ über das echte Menü.
func (f *checkoutFixture) openRemove(t *testing.T) tea.Model {
	t.Helper()
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	menuItems = []menuItem{{"Repository entfernen", func(c *config.Config, id viewID) tea.Model {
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
	if !strings.Contains(m.View(), "Repo wählen (2 in der Repo-Liste)") || !strings.Contains(m.View(), "grp/a") {
		t.Fatalf("Repo-Auswahl erwartet:\n%s", m.View())
	}
	m, _ = send(t, m, keyEnter)
	view := m.View()
	if remv(m).phase != remConfirm || !strings.Contains(view, "? Ordner a löschen und grp/a aus der Repo-Liste entfernen?") || strings.Contains(view, "Warnung") {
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
	if !strings.Contains(m.View(), "Ordner gelöscht und Eintrag entfernt.") {
		t.Errorf("Ergebnis erwartet:\n%s", m.View())
	}
	// Zurück zur Auswahl: der Eintrag ist weg.
	m, _ = send(t, m, keyEsc)
	if remv(m).phase != remRepos || len(remv(m).repos) != 1 || !strings.Contains(m.View(), "grp/b") || strings.Contains(m.View(), "grp/a") {
		t.Errorf("Auswahl ohne a erwartet:\n%s", m.View())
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
	view := m.View()
	for _, want := range []string{
		"! Warnung: Ungesicherte Arbeit geht beim Entfernen verloren!",
		"uncommittete Änderungen",
		"Branch feature/x: 1 Commit in keinem Remote-Branch (kein Upstream)",
		"Branch main: 1 Commit vor dem Upstream",
		"1 Entfernen · 2 Abbrechen",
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
	if exists(clone) || listDirs(t, f.cfg.WorkDir) != "" {
		t.Error("Ordner und Eintrag sollen entfernt sein")
	}
}

func TestRemoveMissingFolderRemovesOnlyEntry(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "fehlt")
	f.remote(t, "da")
	f.clone(t, "da")

	m := f.openRemove(t)
	if !strings.Contains(m.View(), "grp/da") || !strings.Contains(m.View(), "grp/fehlt  (nicht ausgecheckt)") {
		t.Fatalf("Markierung erwartet:\n%s", m.View())
	}
	m, _ = send(t, m, keyEnter) // der erste Eintrag ist „fehlt“
	if remv(m).repos[remv(m).repo].entry.Dir != "fehlt" {
		t.Fatalf("erster Eintrag sollte fehlt sein: %+v", remv(m).repos)
	}
	view := m.View()
	if remv(m).phase != remConfirm || !strings.Contains(view, "ist nicht vorhanden") || !strings.Contains(view, "? Eintrag grp/fehlt aus der Repo-Liste entfernen?") {
		t.Fatalf("Nachfrage für fehlenden Ordner erwartet:\n%s", view)
	}
	m, _ = send(t, m, runes("1"))
	if got := listDirs(t, f.cfg.WorkDir); got != "da" {
		t.Errorf("Repo-Liste = %q, erwartet \"da\"", got)
	}
	if !exists(filepath.Join(f.cfg.WorkDir, "da")) {
		t.Error("anderer Ordner darf nicht berührt werden")
	}
	if !strings.Contains(m.View(), "Eintrag entfernt (der Ordner war nicht vorhanden).") {
		t.Errorf("Ergebnis erwartet:\n%s", m.View())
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

	if !strings.Contains(m.View(), "! Der Ordner ließ sich nicht löschen:") || !strings.Contains(m.View(), "Der Eintrag bleibt in der Repo-Liste erhalten.") {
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

func TestRemoveFolderWithoutGitIsNotDeleted(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	dir := filepath.Join(f.cfg.WorkDir, "r")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "wichtig.txt", "daten\n")

	m, _ := send(t, f.openRemove(t), keyEnter)
	view := m.View()
	for _, want := range []string{"! Ungesicherte Arbeit lässt sich nicht prüfen: der Ordner ist kein Git-Repo", "Das Repo wird nicht entfernt."} {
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
	if !strings.Contains(m.View(), "Die Repo-Liste ist leer.") {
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
	if !strings.Contains(m.View(), "Die Repo-Liste lässt sich nicht lesen") {
		t.Errorf("Fehler erwartet:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEnter); !inSubview(m) {
		t.Error("nur Esc darf wirken")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll zurückführen")
	}
}
