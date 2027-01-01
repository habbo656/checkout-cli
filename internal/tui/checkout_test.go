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

// checkoutFixture ist ein Startordner mit lokalen "Remotes". Der Provider "p"
// nutzt ssh; per url.insteadOf zeigt git@example.com: auf den Ordner der
// Remotes, sodass nichts ins Netz geht.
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

// gitIn führt git in dir aus und liefert die Ausgabe.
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

// remote legt ein Remote mit einem Commit (a.txt) an und trägt es in die
// Repo-Liste ein. Der Rückgabewert ist der Ordner des Remotes.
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

// list ergänzt die Repo-Liste im Startordner.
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

// clone klont das Remote name in den Startordner (wie das Tool es täte).
func (f *checkoutFixture) clone(t *testing.T, name string) string {
	t.Helper()
	gitIn(t, f.cfg.WorkDir, "clone", filepath.Join(f.remotes, "grp", name+".git"), name)
	gitIn(t, filepath.Join(f.cfg.WorkDir, name), "remote", "set-url", "origin", f.entry(name).SSHURL)
	return filepath.Join(f.cfg.WorkDir, name)
}

// open öffnet die Ansicht über das echte Menü.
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
		t.Fatal("Ansicht erwartet")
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
	t.Fatalf("kein Eintrag %q", dir)
	return checkoutItem{}
}

func TestCheckoutOverviewAndRun(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "neu")
	rb := f.remote(t, "aktuell")
	f.remote(t, "gleich")
	f.remote(t, "feature")
	f.clone(t, "aktuell")
	f.clone(t, "gleich")
	feat := f.clone(t, "feature")
	gitIn(t, feat, "checkout", "-b", "dev", "--track", "origin/main")
	writeTestFile(t, feat, "a.txt", "lokal\n")
	writeTestFile(t, rb, "b.txt", "b\n")
	gitIn(t, rb, "add", ".")
	gitIn(t, rb, "commit", "-m", "b")

	m := f.open(t)
	v := cv(m)
	view := m.View()
	for _, want := range []string{"4 repos in the repo list", "not checked out", "checked out · main", "checked out · dev · local changes", "Enter update all"} {
		if !strings.Contains(view, want) {
			t.Errorf("Übersicht enthält %q nicht:\n%s", want, view)
		}
	}
	if it := v.item(t, "neu"); it.info.exists {
		t.Errorf("neu: Ordner darf nicht existieren: %+v", it.info)
	}

	m, _ = send(t, m, keyEnter)
	v = cv(m)
	want := map[string]outcome{"neu": outCloned, "aktuell": outUpdated, "gleich": outUnchanged, "feature": outUnchanged}
	for dir, out := range want {
		if it := v.item(t, dir); it.state != stateDone || it.out != out || it.err != nil {
			t.Errorf("%s: state=%v out=%v err=%v; erwartet fertig mit %v", dir, it.state, it.out, it.err, out)
		}
	}
	if got := readTestFile(t, filepath.Join(f.cfg.WorkDir, "neu"), "a.txt"); got != "a\n" {
		t.Errorf("neu nicht geklont: %q", got)
	}
	if got := readTestFile(t, filepath.Join(f.cfg.WorkDir, "aktuell"), "b.txt"); got != "b\n" {
		t.Errorf("aktuell nicht aktualisiert: %q", got)
	}
	view = m.View()
	for _, want := range []string{"Done: 1 cloned · 1 updated · 2 unchanged · 0 errors/conflicts", "cloned", "updated", "unchanged"} {
		if !strings.Contains(view, want) {
			t.Errorf("Ergebnis enthält %q nicht:\n%s", want, view)
		}
	}
	// Enter ein zweites Mal startet nichts neu.
	if _, cmd := m.Update(keyEnter); cmd != nil {
		t.Error("zweites Enter darf nichts starten")
	}
}

func TestCheckoutErrorsDoNotStopOthers(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "ok")
	f.clone(t, "ok")
	f.remote(t, "kein-git")
	f.remote(t, "fremd")
	f.remote(t, "ohne-provider")
	other := f.remote(t, "anderes")

	// Ordner ohne Git-Repo
	plain := filepath.Join(f.cfg.WorkDir, "kein-git")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, plain, "x.txt", "x\n")
	// Klon mit anderem Remote
	fremd := f.clone(t, "fremd")
	gitIn(t, fremd, "remote", "set-url", "origin", filepath.Join(f.remotes, "grp", "anderes.git"))
	// Eintrag, dessen Provider nicht in der Config steht
	e := f.entry("ohne-provider")
	e.Provider = "weg"
	if err := config.SaveRepos(f.cfg.WorkDir, nil); err != nil {
		t.Fatal(err)
	}
	f.list(t, f.entry("ok"), f.entry("kein-git"), f.entry("fremd"), e, f.entry("anderes"))
	writeTestFile(t, other, "c.txt", "c\n")
	gitIn(t, other, "add", ".")
	gitIn(t, other, "commit", "-m", "c")

	m := f.open(t)
	m, _ = send(t, m, keyEnter)
	v := cv(m)

	if it := v.item(t, "ok"); it.state != stateDone {
		t.Errorf("ok: %v, %v; erwartet fertig", it.state, it.err)
	}
	if it := v.item(t, "anderes"); it.state != stateDone || it.out != outCloned {
		t.Errorf("anderes: %v, %v, %v; erwartet geklont", it.state, it.out, it.err)
	}
	for dir, msg := range map[string]string{
		"kein-git":      "not a git repo",
		"fremd":         "different remote",
		"ohne-provider": "provider is not",
	} {
		it := v.item(t, dir)
		if it.state != stateFailed || it.err == nil || !strings.Contains(it.err.Error(), msg) {
			t.Errorf("%s: state=%v err=%v; erwartet Fehler mit %q", dir, it.state, it.err, msg)
		}
	}
	// Nichts verändert
	if _, err := os.Stat(filepath.Join(plain, ".git")); err == nil {
		t.Error("kein-git: Ordner darf kein Repo werden")
	}
	if got := readTestFile(t, plain, "x.txt"); got != "x\n" {
		t.Errorf("kein-git: Inhalt geändert: %q", got)
	}
	if _, err := os.Stat(filepath.Join(fremd, "c.txt")); err == nil {
		t.Error("fremd: darf nicht aktualisiert werden")
	}
	if !strings.Contains(m.View(), "Done: 1 cloned · 0 updated · 1 unchanged · 3 errors/conflicts") {
		t.Errorf("Zusammenfassung erwartet:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "Error") {
		t.Errorf("Status Fehler erwartet:\n%s", m.View())
	}
}

func TestCheckoutAutostashKeepsLocalChanges(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	clone := f.clone(t, "r")
	writeTestFile(t, clone, "a.txt", "lokal\n")
	writeTestFile(t, remote, "b.txt", "b\n")
	gitIn(t, remote, "add", ".")
	gitIn(t, remote, "commit", "-m", "b")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
	if got := readTestFile(t, clone, "a.txt"); got != "lokal\n" {
		t.Errorf("lokale Änderung verloren: %q", got)
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("Autostash muss zurückgeholt sein, Stash: %q", out)
	}
}

func TestCheckoutConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	clone := f.clone(t, "r")
	writeTestFile(t, clone, "a.txt", "lokal\n")
	gitIn(t, clone, "commit", "-am", "lokal")
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "remote")

	m, _ := send(t, f.open(t), keyEnter)
	it := cv(m).item(t, "r")
	if it.state != stateFailed || !strings.Contains(it.status(), "Conflict") {
		t.Fatalf("state=%v err=%v; erwartet Konflikt", it.state, it.err)
	}
	if !strings.Contains(m.View(), "Conflict") {
		t.Errorf("View soll Konflikt zeigen:\n%s", m.View())
	}
}

// Der git-Text erscheint nur auf Wunsch (d) und läuft durch safeText.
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
		t.Errorf("kurze Fehlermeldung erwartet:\n%s", view)
	}
	if strings.Contains(view, "boom") {
		t.Errorf("git-Text darf nicht automatisch erscheinen:\n%s", view)
	}
	m, _ = send(t, m, runes("d"))
	view = m.View()
	if !strings.Contains(view, `fatal: \x1b[31mboom`) || strings.Contains(view, "\x1b[31m") {
		t.Errorf("git-Text maskiert erwartet:\n%q", view)
	}
	m, _ = send(t, m, keyEsc)
	if !inSubview(m) || strings.Contains(m.View(), "boom") {
		t.Errorf("Esc schließt nur die Details:\n%s", m.View())
	}
}

func TestCheckoutDetailsOnlyForErrors(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	m := f.open(t)
	m, _ = send(t, m, runes("d"))
	if cv(m).details {
		t.Error("ohne Fehler keine Details")
	}
}

// Es laufen höchstens maxParallel Repos gleichzeitig, die übrigen warten.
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
		t.Fatal("Enter soll Arbeit starten")
	}
	counts := map[itemState]int{}
	for _, it := range v.items {
		counts[it.state]++
	}
	if counts[stateRunning] != maxParallel || counts[stateWaiting] != n-maxParallel {
		t.Errorf("läuft=%d wartet=%d; erwartet %d/%d", counts[stateRunning], counts[stateWaiting], maxParallel, n-maxParallel)
	}
	view := m2.View()
	if !strings.Contains(view, "running…") || !strings.Contains(view, "waiting") || !strings.Contains(view, "0 of 10 done") {
		t.Errorf("Status läuft/wartet erwartet:\n%s", view)
	}
}

// Esc fragt bei laufender Arbeit nach; erst die Bestätigung bricht ab, und die
// Ansicht schließt sich, sobald nichts mehr läuft.
func TestCheckoutLeaveCancelsWork(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	m := f.open(t)
	v := cv(m)
	m, work := m.Update(keyEnter) // Arbeit gestartet, Ergebnis nicht abgeholt
	m, _ = send(t, m, keyEsc)
	if !inSubview(m) || v.ctx.Err() != nil || !strings.Contains(m.View(), "Really abort") {
		t.Fatalf("Nachfrage ohne Abbruch erwartet:\n%s", m.View())
	}
	checkSize(t, m.View(), 100, 30)
	m, _ = send(t, m, runes("1"))
	if v.leaveAsk || v.ctx.Err() != nil {
		t.Fatal("1 soll weiterarbeiten")
	}
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	if !inSubview(m) || !strings.Contains(m.View(), "Aborting") {
		t.Fatalf("Ansicht soll auf laufende Schritte warten:\n%s", m.View())
	}
	m, quit := send(t, m, work())
	if quit || inSubview(m) {
		t.Fatal("Esc soll ins Menü zurückführen")
	}
	if v.ctx.Err() == nil {
		t.Error("Verlassen soll den Context abbrechen")
	}
}

// Ein während des Klonens abgebrochener Lauf hinterlässt keinen Ordner; der
// nächste Lauf klont normal.
func TestCheckoutAbortedCloneIsClonedByNextRun(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	normal := f.g
	dir := t.TempDir()
	mark := filepath.Join(dir, "verbunden")
	ssh := filepath.Join(dir, "ssh")
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\ntouch '"+mark+"'\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Ohne insteadOf: git hängt beim Verbinden per ssh.
	f.g = &git.Runner{Path: "git", Env: append([]string{"GIT_SSH_COMMAND='" + ssh + "'"}, gitTestEnv...)}

	m, work := f.open(t).Update(keyEnter)
	done := make(chan tea.Msg, 1)
	go func() { done <- work() }()
	waitForFile(t, mark)
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	if m, _ = send(t, m, <-done); inSubview(m) {
		t.Fatalf("nach dem Abbruch soll sich die Ansicht schließen:\n%s", m.View())
	}
	if _, err := os.Lstat(filepath.Join(f.cfg.WorkDir, "r")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Ordner des abgebrochenen Klons ist noch da (Lstat: %v)", err)
	}

	f.g = normal
	m, _ = send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.err != nil || it.out != outCloned {
		t.Errorf("nächster Lauf: out = %v, err = %v; erwartet geklont", it.out, it.err)
	}
}

// Lässt sich der Rest eines abgebrochenen Klons nicht löschen, bleibt die
// Ansicht offen und sagt es.
func TestCheckoutStopShowsPartialClone(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root darf trotz fehlender Rechte löschen")
	}
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	mark := filepath.Join(t.TempDir(), "begonnen")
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
		t.Errorf("Ansicht soll den Rest des Klons melden:\n%s", m.View())
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	t.Fatal("der Klon hat nicht begonnen")
}

func TestCheckoutEmptyAndBlocked(t *testing.T) {
	f := newCheckoutFixture(t)
	m := f.open(t)
	if !strings.Contains(m.View(), "The repo list is empty") {
		t.Errorf("Hinweis auf leere Liste erwartet:\n%s", m.View())
	}
	if _, cmd := m.Update(keyEnter); cmd != nil {
		t.Error("Enter bei leerer Liste startet nichts")
	}

	f = newCheckoutFixture(t)
	dir := filepath.Join(f.cfg.WorkDir, ".checkout-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "config.yaml", "repos:\n  - provider: p\n")
	m = f.open(t)
	if !strings.Contains(m.View(), "cannot be read") {
		t.Errorf("Fehler der Repo-Liste erwartet:\n%s", m.View())
	}
	if _, cmd := m.Update(keyEnter); cmd != nil {
		t.Error("Enter bei ungültiger Liste startet nichts")
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll zurückführen")
	}
}

// Der Schalter ist standardmäßig aus, per w umschaltbar und sichtbar.
func TestCheckoutToggleDefaultBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	m := f.open(t)
	if cv(m).toDefault || !strings.Contains(m.View(), "[ ] Switch to the default branch before updating") {
		t.Errorf("Schalter soll aus sein:\n%s", m.View())
	}
	m, _ = send(t, m, runes("w"))
	if !cv(m).toDefault || !strings.Contains(m.View(), "[x] Switch to the default branch before updating") {
		t.Errorf("Schalter soll an sein:\n%s", m.View())
	}
	m, _ = send(t, m, runes("w"))
	if cv(m).toDefault {
		t.Error("zweites w soll ausschalten")
	}
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	m, _ = send(t, m, runes("w"))
	if !cv(m).toDefault {
		t.Error("nach dem Start lässt sich der Schalter nicht mehr ändern")
	}
}

// Ohne Schalter bleibt jedes Repo auf seinem Branch.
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
		t.Errorf("Branch = %q; erwartet dev", got)
	}
}

// Mit Schalter wechseln Repos auf anderem Branch (auch detached) auf den
// Default-Branch und werden dort aktualisiert; Repos auf dem Default-Branch
// bleiben dort. Repos mit Änderungen siehe die Nachfrage-Tests unten.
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
			t.Errorf("%s: Branch = %q; erwartet main", n, got)
		}
		if got := readTestFile(t, dir, "b.txt"); got != "b\n" {
			t.Errorf("%s: nicht aktualisiert", n)
		}
	}
	if it := v.item(t, "dev"); it.out != outUpdated {
		t.Errorf("dev: out=%v; erwartet aktualisiert", it.out)
	}
}

// dirty legt ein Repo an, das auf dem Branch feature steht und eine
// uncommittete Änderung an a.txt hat. Das Remote hat danach einen neuen Commit
// (b.txt). Der Rückgabewert ist (Remote, Klon).
func (f *checkoutFixture) dirty(t *testing.T, name string) (string, string) {
	t.Helper()
	remote := f.remote(t, name)
	clone := f.clone(t, name)
	gitIn(t, clone, "checkout", "-b", "feature", "--track", "origin/main")
	writeTestFile(t, clone, "a.txt", "lokal\n")
	writeTestFile(t, remote, "b.txt", "b\n")
	gitIn(t, remote, "add", ".")
	gitIn(t, remote, "commit", "-m", "b")
	return remote, clone
}

// asked startet den Lauf mit eingeschaltetem Schalter; die Ansicht wartet dann
// auf die Antwort der Nachfrage.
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

// withoutStash entfernt die nicht vorhersagbaren Stash-Commits.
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
		t.Fatalf("state=%v; erwartet Nachfrage", it.state)
	}
	view := m.View()
	for _, want := range []string{"local changes, currently on “feature” (default branch: “main”)", "1 Skip", "2 Stash", "3 Stash + restore", "4 Update only", "5 Abort run", "waiting for answer", "0 of 1 done"} {
		if !strings.Contains(view, want) {
			t.Errorf("Nachfrage enthält %q nicht:\n%s", want, view)
		}
	}
	// Bis zur Antwort ist nichts verändert; andere Tasten wirken nicht.
	m, _ = send(t, m, runes("x"))
	m, _ = send(t, m, keyEnter)
	if cv(m).item(t, "r").state != stateAsking || branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Error("ohne Antwort darf sich nichts ändern")
	}
	// Esc verlässt die Ansicht auch während der Nachfrage.
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll zurückführen")
	}
}

func TestCheckoutAsksOnlyWhenSwitching(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "main")
	clone := f.clone(t, "main") // steht auf dem Default-Branch
	writeTestFile(t, clone, "a.txt", "lokal\n")
	writeTestFile(t, remote, "b.txt", "b\n")
	gitIn(t, remote, "add", ".")
	gitIn(t, remote, "commit", "-m", "b")

	m := f.asked(t)
	it := cv(m).item(t, "main")
	if it.state != stateDone || it.out != outUpdated || len(it.actions) != 0 {
		t.Fatalf("state=%v out=%v err=%v actions=%v; erwartet aktualisiert ohne Nachfrage", it.state, it.out, it.err, it.actions)
	}
	if readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Error("lokale Änderung verloren")
	}
}

func TestCheckoutSkip(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("1"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outSkipped || it.status() != "skipped" || len(it.actions) != 0 {
		t.Fatalf("state=%v out=%v actions=%v; erwartet übersprungen", it.state, it.out, it.actions)
	}
	if branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Error("Repo muss unverändert bleiben")
	}
	if _, err := os.Stat(filepath.Join(clone, "b.txt")); err == nil {
		t.Error("Repo darf nicht aktualisiert werden")
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("kein Stash erwartet: %q", out)
	}
	if !strings.Contains(m.View(), "Done: 0 cloned · 0 updated · 0 unchanged · 1 skipped · 0 errors/conflicts") {
		t.Errorf("Zusammenfassung erwartet:\n%s", m.View())
	}
}

func TestCheckoutStash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("2"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outUpdated || it.err != nil {
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "b.txt") != "b\n" || readTestFile(t, clone, "a.txt") != "a\n" {
		t.Error("erwartet: auf main gewechselt, aktualisiert, Änderung gestasht")
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("Stash muss liegen bleiben: %q", out)
	}
	want := []action{{kind: actStashed}, {kind: actSwitched, from: "feature"}}
	if fmt.Sprint(withoutStash(it.actions)) != fmt.Sprint(want) {
		t.Errorf("actions = %v; erwartet %v", it.actions, want)
	}
}

func TestCheckoutStashPop(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("3"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outUpdated || it.err != nil {
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "b.txt") != "b\n" || readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Error("erwartet: auf main gewechselt, aktualisiert, Änderung zurückgeholt")
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("Stash muss zurückgeholt sein: %q", out)
	}
	want := []action{{kind: actStashed}, {kind: actSwitched, from: "feature"}, {kind: actStashPopped}}
	if fmt.Sprint(withoutStash(it.actions)) != fmt.Sprint(want) {
		t.Errorf("actions = %v; erwartet %v", it.actions, want)
	}
}

// Bei detached HEAD ist from der Commit.
func TestCheckoutStashDetached(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "checkout", "--detach")
	head := strings.TrimSpace(gitIn(t, clone, "rev-parse", "HEAD"))
	writeTestFile(t, clone, "a.txt", "lokal\n")

	m, _ := send(t, f.asked(t), runes("3"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.err != nil {
		t.Fatalf("state=%v err=%v", it.state, it.err)
	}
	if len(it.actions) != 3 || it.actions[1] != (action{kind: actSwitched, from: head}) {
		t.Errorf("actions = %v; erwartet Wechsel von %s", it.actions, head)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Error("erwartet: auf main, Änderung zurückgeholt")
	}
}

func TestCheckoutUpdateOnly(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")

	m, _ := send(t, f.asked(t), runes("4"))
	it := cv(m).item(t, "r")
	if it.state != stateDone || it.out != outUpdated || it.err != nil || len(it.actions) != 0 {
		t.Fatalf("state=%v out=%v err=%v actions=%v; erwartet aktualisiert", it.state, it.out, it.err, it.actions)
	}
	if branchOf(t, clone) != "feature" || readTestFile(t, clone, "b.txt") != "b\n" || readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Error("erwartet: auf feature geblieben, aktualisiert, Änderung erhalten")
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" {
		t.Errorf("Autostash muss zurückgeholt sein: %q", out)
	}
}

// conflicted legt ein Repo an (siehe dirty), bei dem „Stashen + zurückholen“
// zu einem Konflikt führt: Das Remote ändert a.txt ebenfalls. Die Ansicht
// wartet auf die Antwort zum Konflikt.
func (f *checkoutFixture) conflicted(t *testing.T, name string) (m tea.Model, clone string) {
	t.Helper()
	remote, clone := f.dirty(t, name)
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "a")
	m = answerFor(t, f.asked(t), name, "3")
	return m, clone
}

// Ein Konflikt beim Zurückholen wird erst nach Rückfrage beendet; bis dahin
// ist der Stash erhalten und die Aktion „zurückgeholt“ steht nicht im
// Protokoll.
func TestCheckoutStashPopConflictAsks(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clone := f.conflicted(t, "r")
	it := cv(m).item(t, "r")
	if it.state != stateAsking || it.ask == nil || it.ask.conflict == nil {
		t.Fatalf("state=%v ask=%v; erwartet Frage zum Konflikt", it.state, it.ask)
	}
	view := m.View()
	for _, want := range []string{"conflict while restoring the stash", "1 Report only", "2 Discard + report", "The stash is kept in both cases", "0 of 1 done"} {
		if !strings.Contains(view, want) {
			t.Errorf("Frage enthält %q nicht:\n%s", want, view)
		}
	}
	// Andere Tasten wirken nicht.
	m, _ = send(t, m, runes("3"))
	m, _ = send(t, m, keyEnter)
	if cv(m).item(t, "r").state != stateAsking {
		t.Error("Frage muss offen bleiben")
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("Stash muss erhalten bleiben: %q", out)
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
		t.Fatalf("state=%v status=%q err=%v; erwartet Konflikt", it.state, it.status(), it.err)
	}
	// Der Konfliktzustand bleibt, der Stash auch.
	if out := gitIn(t, clone, "diff", "--name-only", "--diff-filter=U"); strings.TrimSpace(out) != "a.txt" {
		t.Errorf("Konflikt muss bleiben: %q", out)
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("Stash muss erhalten bleiben: %q", out)
	}
	if !strings.Contains(m.View(), "1 errors/conflicts") || !strings.Contains(m.View(), "restoring the stash") {
		t.Errorf("Zusammenfassung und Meldung erwartet:\n%s", m.View())
	}
	// Der Text von git steht in den Details.
	if m, _ = send(t, m, runes("d")); !cv(m).details {
		t.Error("d soll die Details öffnen")
	}
}

func TestCheckoutStashPopConflictDiscard(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clone := f.conflicted(t, "r")

	m, _ = send(t, m, runes("2"))
	it := cv(m).item(t, "r")
	if it.state != stateFailed || it.status() != "Conflict" || !errors.Is(it.err, git.ErrConflict) || !strings.Contains(it.err.Error(), "conflict discarded") {
		t.Fatalf("state=%v status=%q err=%v; erwartet markierten Konflikt", it.state, it.status(), it.err)
	}
	// Der Konflikt ist verworfen: sauberes Arbeitsverzeichnis auf main, Stash erhalten.
	if out := gitIn(t, clone, "status", "--porcelain", "--untracked-files=no"); out != "" {
		t.Errorf("Arbeitsverzeichnis muss sauber sein: %q", out)
	}
	if branchOf(t, clone) != "main" || readTestFile(t, clone, "a.txt") != "remote\n" {
		t.Error("erwartet: auf main, aktualisiert")
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("Stash muss erhalten bleiben: %q", out)
	}
}

// Die Fragen zum Konflikt kommen nacheinander, jedes Repo wird einzeln
// beantwortet.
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
		t.Errorf("zweite Frage erwartet:\n%s", m.View())
	}
	m = answerFor(t, m, "r2", "2")
	v := cv(m)
	for _, n := range []string{"r1", "r2"} {
		if it := v.item(t, n); it.state != stateFailed || it.status() != "Conflict" {
			t.Errorf("%s: state=%v", n, it.state)
		}
	}
	if out := gitIn(t, filepath.Join(f.cfg.WorkDir, "r1"), "diff", "--name-only", "--diff-filter=U"); strings.TrimSpace(out) != "a.txt" {
		t.Errorf("r1: Konflikt muss bleiben: %q", out)
	}
	if out := gitIn(t, filepath.Join(f.cfg.WorkDir, "r2"), "diff", "--name-only", "--diff-filter=U"); out != "" {
		t.Errorf("r2: Konflikt muss verworfen sein: %q", out)
	}
}

// Abbrechen: Die offene Frage zum Konflikt entfällt wie „Nur melden“; das Repo
// bleibt markiert. Die Frage Belassen / Zurücksetzen kommt erst danach.
func TestCheckoutAbortWithConflictAsk(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, c1 := f.dirty(t, "r1")
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "a")
	f.dirty(t, "r2")

	m := f.asked(t)
	m = answerFor(t, m, "r1", "3") // Konflikt: Frage steht hinter r2
	if v := cv(m); len(v.queue) != 2 || v.resetAsk {
		t.Fatalf("queue=%v resetAsk=%v", v.queue, v.resetAsk)
	}
	m = answerFor(t, m, "r2", "5")
	v := cv(m)
	if it := v.item(t, "r1"); it.state != stateFailed || it.status() != "Conflict" {
		t.Errorf("r1: state=%v err=%v; erwartet Konflikt", it.state, it.err)
	}
	if it := v.item(t, "r2"); it.out != outAborted {
		t.Errorf("r2: out=%v", it.out)
	}
	if !v.resetAsk {
		t.Fatal("Frage Belassen / Zurücksetzen erwartet")
	}
	if out := gitIn(t, c1, "diff", "--name-only", "--diff-filter=U"); strings.TrimSpace(out) != "a.txt" {
		t.Errorf("Konflikt muss bleiben: %q", out)
	}
}

// Zusammenspiel mit dem Zurücksetzen nach Abbruch (resetEntry): Nach „Zurücksetzen
// + melden“ ist das Repo sauber, das Zurücksetzen gelingt (zurück auf den
// ursprünglichen Branch, Stash zurückgeholt). Nach „Nur melden“ scheitert es
// am Konfliktzustand, nichts geht verloren.
func TestCheckoutResetAfterStashPopConflict(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		ok        bool
	}{{"verworfen", "2", true}, {"gemeldet", "1", false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			m, clone := f.conflicted(t, "r")
			m, _ = send(t, m, runes(tc.key))
			v := cv(m)
			it := v.item(t, "r")
			err := resetEntry(context.Background(), v.git, clone, it.actions)
			if (err == nil) != tc.ok {
				t.Fatalf("resetEntry: err=%v; erwartet Erfolg=%v", err, tc.ok)
			}
			if tc.ok {
				if branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "lokal\n" {
					t.Error("erwartet: auf feature mit lokaler Änderung")
				}
				if out := gitIn(t, clone, "stash", "list"); out != "" {
					t.Errorf("Stash muss zurückgeholt sein: %q", out)
				}
				return
			}
			if !strings.Contains(err.Error(), "reset (") {
				t.Errorf("Fehler = %v", err)
			}
			if branchOf(t, clone) != "main" {
				t.Error("Branch bleibt unverändert")
			}
			if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
				t.Errorf("Stash muss erhalten bleiben: %q", out)
			}
		})
	}
}

// Abbrechen: gefragte Repos bleiben unverändert, die übrigen in der
// Warteschlange und die noch nicht gestarteten werden nicht bearbeitet,
// bereits fertige bleiben erhalten.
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
			t.Errorf("%s: state=%v out=%v; erwartet abgebrochen", n, it.state, it.out)
		}
	}
	if it := v.item(t, "ok"); it.state != stateDone || it.err != nil {
		t.Errorf("ok: state=%v err=%v; erwartet fertig", it.state, it.err)
	}
	for _, c := range []string{c1, c2} {
		if branchOf(t, c) != "feature" || readTestFile(t, c, "a.txt") != "lokal\n" {
			t.Errorf("%s muss unverändert bleiben", c)
		}
	}
	if !v.aborted || len(v.queue) != 0 {
		t.Errorf("aborted=%v queue=%v", v.aborted, v.queue)
	}
	if !strings.Contains(m.View(), "Aborted: 0 cloned · 0 updated · 1 unchanged · 2 not processed · 0 errors/conflicts") {
		t.Errorf("Zusammenfassung erwartet:\n%s", m.View())
	}
}

// Beim Abbrechen starten wartende Einträge nicht mehr, laufende werden
// fertig bearbeitet.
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
	// Nur die Arbeit an r00 ausführen: Danach läuft r08, r09 wartet.
	m, _ = m.Update(cmd().(tea.BatchMsg)[0]())
	if v.item(t, "r00").state != stateAsking || v.item(t, "r08").state != stateRunning || v.item(t, "r09").state != stateWaiting {
		t.Fatalf("Ausgangslage: %v %v %v", v.item(t, "r00").state, v.item(t, "r08").state, v.item(t, "r09").state)
	}
	m.Update(runes("5"))
	if it := v.item(t, "r09"); it.state != stateDone || it.out != outAborted {
		t.Errorf("r09: state=%v out=%v; erwartet abgebrochen", it.state, it.out)
	}
	if it := v.item(t, "r08"); it.state != stateRunning {
		t.Errorf("r08 läuft weiter: state=%v", it.state)
	}
	if v.next != len(v.items) {
		t.Error("es darf nichts Neues starten")
	}
}

// answerFor beantwortet die Nachfrage, die gerade ansteht; sie muss zu name
// gehören.
func answerFor(t *testing.T, m tea.Model, name, key string) tea.Model {
	t.Helper()
	v := cv(m)
	if len(v.queue) == 0 || v.items[v.queue[0]].entry.Dir != name {
		t.Fatalf("Nachfrage zu %q erwartet, Warteschlange: %v", name, v.queue)
	}
	m, _ = send(t, m, runes(key))
	return m
}

// abortedWithWork bearbeitet r1 (Stashen), r2 (Stashen + zurückholen) und
// d (detached HEAD, Stashen + zurückholen) und bricht bei r3 ab. Die Ansicht
// wartet dann auf Belassen / Zurücksetzen.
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
	writeTestFile(t, clones["d"], "a.txt", "lokal\n")
	_, clones["r3"] = f.dirty(t, "r3")

	m = f.asked(t)
	m = answerFor(t, m, "r1", "2")
	m = answerFor(t, m, "r2", "3")
	m = answerFor(t, m, "d", "3")
	m = answerFor(t, m, "r3", "5")
	if v := cv(m); !v.resetAsk || v.resetting {
		t.Fatalf("resetAsk=%v resetting=%v; erwartet Frage", v.resetAsk, v.resetting)
	}
	return m, clones, head
}

func TestCheckoutAbortAsksKeepOrReset(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clones, _ := abortedWithWork(t, f)
	view := m.View()
	for _, want := range []string{"Run aborted", "1 Keep", "2 Reset", "Clones and pulled commits stay"} {
		if !strings.Contains(view, want) {
			t.Errorf("Frage enthält %q nicht:\n%s", want, view)
		}
	}
	// Andere Tasten wirken nicht.
	m, _ = send(t, m, runes("x"))
	m, _ = send(t, m, keyEnter)
	if !cv(m).resetAsk {
		t.Fatal("Frage muss offen bleiben")
	}

	m, _ = send(t, m, runes("1"))
	v := cv(m)
	if v.resetAsk || v.resetting || v.resetDone {
		t.Errorf("resetAsk=%v resetting=%v resetDone=%v", v.resetAsk, v.resetting, v.resetDone)
	}
	if !strings.Contains(m.View(), "Aborted: 0 cloned · 3 updated") {
		t.Errorf("Zusammenfassung erwartet:\n%s", m.View())
	}
	// Belassen: nichts wird zurückgesetzt.
	for _, n := range []string{"r1", "r2", "d"} {
		if branchOf(t, clones[n]) != "main" {
			t.Errorf("%s: Branch muss main bleiben", n)
		}
		if it := v.item(t, n); it.reset || it.resetErr != nil {
			t.Errorf("%s: reset=%v err=%v", n, it.reset, it.resetErr)
		}
	}
	if out := gitIn(t, clones["r1"], "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("Stash von r1 muss liegen bleiben: %q", out)
	}
}

func TestCheckoutAbortEscKeeps(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clones, _ := abortedWithWork(t, f)
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll zurückführen")
	}
	if branchOf(t, clones["r1"]) != "main" {
		t.Error("Esc setzt nicht zurück")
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
		if branchOf(t, c) != "feature" || readTestFile(t, c, "a.txt") != "lokal\n" {
			t.Errorf("%s: erwartet feature mit lokaler Änderung, Branch %q", n, branchOf(t, c))
		}
		if out := gitIn(t, c, "stash", "list"); out != "" {
			t.Errorf("%s: kein Stash erwartet: %q", n, out)
		}
		// Das Update auf main bleibt erhalten.
		if main := gitIn(t, c, "show", "main:b.txt"); main != "b\n" {
			t.Errorf("%s: main muss aktualisiert bleiben: %q", n, main)
		}
		if it := v.item(t, n); !it.reset || it.resetErr != nil || !strings.HasSuffix(it.status(), "· reset") {
			t.Errorf("%s: reset=%v err=%v status=%q", n, it.reset, it.resetErr, it.status())
		}
	}
	// Detached HEAD: zurück auf den ursprünglichen Commit.
	d := clones["d"]
	if branchOf(t, d) != "" || strings.TrimSpace(gitIn(t, d, "rev-parse", "HEAD")) != head || readTestFile(t, d, "a.txt") != "lokal\n" {
		t.Errorf("d: erwartet detached auf %s mit lokaler Änderung", head)
	}
	// r3 wurde nicht bearbeitet.
	if it := v.item(t, "r3"); it.reset || it.resetErr != nil || branchOf(t, clones["r3"]) != "feature" {
		t.Errorf("r3: reset=%v err=%v", it.reset, it.resetErr)
	}
	if !strings.Contains(m.View(), "Aborted and reset: 3 repos reset · 0 errors while resetting") {
		t.Errorf("Zusammenfassung erwartet:\n%s", m.View())
	}
}

func TestCheckoutAbortResetErrorsPerRepo(t *testing.T) {
	f := newCheckoutFixture(t)
	m, clones, _ := abortedWithWork(t, f)
	// Der ursprüngliche Branch von r1 ist weg: Zurücksetzen scheitert dort.
	gitIn(t, clones["r1"], "branch", "-D", "feature")

	m, _ = send(t, m, runes("2"))
	v := cv(m)
	it := v.item(t, "r1")
	if it.reset || it.resetErr == nil || !strings.HasSuffix(it.status(), "· reset failed") {
		t.Fatalf("r1: reset=%v err=%v status=%q", it.reset, it.resetErr, it.status())
	}
	var ee *git.ExitError
	if !errors.As(it.resetErr, &ee) || !strings.Contains(it.resetErr.Error(), "reset (") {
		t.Errorf("Fehler = %v", it.resetErr)
	}
	// Der Stash geht nicht verloren.
	if out := gitIn(t, clones["r1"], "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("Stash von r1 muss erhalten bleiben: %q", out)
	}
	// Die übrigen Repos werden trotzdem zurückgesetzt.
	for _, n := range []string{"r2", "d"} {
		if it := v.item(t, n); !it.reset || it.resetErr != nil {
			t.Errorf("%s: reset=%v err=%v", n, it.reset, it.resetErr)
		}
	}
	if !strings.Contains(m.View(), "Aborted and reset: 2 repos reset · 1 errors while resetting") {
		t.Errorf("Zusammenfassung erwartet:\n%s", m.View())
	}
	// Die Meldung steht unter der Liste, der git-Text auf Wunsch in den Details.
	v.cursor = 0
	if view := m.View(); !strings.Contains(view, "! reset (switching back to “feature”)") {
		t.Errorf("Fehlermeldung erwartet:\n%s", view)
	}
	m, _ = send(t, m, runes("d"))
	if !cv(m).details {
		t.Error("d soll die Details öffnen")
	}
}

// Die Frage kommt erst, wenn kein Eintrag mehr läuft.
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
	pending := append(batch[1:], cmd) // r01 bis r07 und r08
	m, _ = m.Update(runes("5"))
	if v.resetAsk {
		t.Fatal("andere Einträge laufen noch: keine Frage")
	}
	// Die laufenden Einträge enden (hier: Fehler, da es keine Remotes gibt).
	for _, c := range pending {
		m, _ = m.Update(c())
	}
	if !v.resetAsk {
		t.Error("nach dem Ende aller laufenden Einträge soll die Frage kommen")
	}
}

// resize meldet dem Menü eine neue Fenstergröße.
func resize(t *testing.T, m tea.Model, w, h int) tea.Model {
	t.Helper()
	m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// Jeder Zustand der Ansicht füllt das Terminal genau (Breite × Höhe).
func TestCheckoutLayoutFillsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]

		f := newCheckoutFixture(t)
		m := resize(t, f.open(t), w, h)
		checkSizes(t, m, w, h) // leere Liste

		f = newCheckoutFixture(t)
		for i := range 40 {
			f.list(t, f.entry(fmt.Sprintf("r%02d", i)))
		}
		m = resize(t, f.open(t), w, h)
		checkSizes(t, m, w, h) // Übersicht, Liste länger als der Bildschirm

		f = newCheckoutFixture(t)
		f.dirty(t, "r")
		m = resize(t, f.asked(t), w, h)
		checkSizes(t, m, w, h) // Nachfrage

		f = newCheckoutFixture(t)
		m, _ = f.conflicted(t, "r")
		m = resize(t, m, w, h)
		checkSizes(t, m, w, h) // Frage zum Konflikt
		m = answerFor(t, m, "r", "1")
		checkSizes(t, m, w, h) // Ergebnis mit Fehler
		m, _ = send(t, m, runes("d"))
		checkSizes(t, m, w, h) // Details

		f = newCheckoutFixture(t)
		m, _, _ = abortedWithWork(t, f)
		m = resize(t, m, w, h)
		checkSizes(t, m, w, h) // Frage Belassen / Zurücksetzen
	}

	// Fehleransicht.
	f := newCheckoutFixture(t)
	dir := filepath.Join(f.cfg.WorkDir, ".checkout-cli")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "config.yaml", "repos:\n  - provider: p\n")
	checkSizes(t, f.open(t), 100, 30)
}

// Die Tastenleisten der Ansicht passen bei 80 Spalten vollständig.
func TestCheckoutKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"Übersicht": keysCheckOverview, "Lauf": keysCheckRun, "Ergebnis": keysCheckDone, "Nachfrage": keysCheckAsk,
		"Konflikt": keysCheckConflict, "Abbruch": keysCheckReset, "Details": keysCheckDetails,
		"Laden": keysCheckLoad, "Verlassen": keysCheckLeave, "Zurück": keysCheckBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q fehlt in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

// Die Tastenleiste folgt dem Zustand der Ansicht.
func TestCheckoutKeyBarFollowsState(t *testing.T) {
	f := newCheckoutFixture(t)
	f.dirty(t, "r")
	m := f.open(t)
	if !strings.Contains(m.View(), "Enter update all") || !strings.Contains(m.View(), "w default branch") {
		t.Errorf("Leiste der Übersicht erwartet:\n%s", m.View())
	}
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	if !strings.Contains(m.View(), "1-5 choose an answer") {
		t.Errorf("Leiste der Nachfrage erwartet:\n%s", m.View())
	}
	m = answerFor(t, m, "r", "2")
	if view := m.View(); !strings.Contains(view, "d error text") || !strings.Contains(view, "Esc back") {
		t.Errorf("Leiste nach dem Lauf erwartet:\n%s", view)
	}
}

// Der Cursor bleibt sichtbar, auch wenn eine Nachfrage den Statusbereich
// vergrößert; die Zeile unter dem Cursor ist der Balken.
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
		t.Fatalf("cursor=%d; erwartet letzte Zeile", v.cursor)
	}
	if view := m.View(); !strings.Contains(view, "grp/zz") {
		t.Errorf("Cursorzeile fehlt:\n%s", view)
	}
	// Mit Nachfrage ist der Statusbereich größer: Cursor bleibt sichtbar.
	m, _ = send(t, m, runes("w"))
	m, _ = send(t, m, keyEnter)
	m = answerFor(t, m, "zz", "1")
	checkSize(t, m.View(), 80, 24)
	if view := m.View(); !strings.Contains(view, "grp/zz") {
		t.Errorf("Cursorzeile fehlt nach dem Lauf:\n%s", view)
	}
}

// Die Zeile unter dem Cursor ist der Auswahlbalken.
func TestCheckoutCursorRowIsBar(t *testing.T) {
	orig := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(orig)

	f := newCheckoutFixture(t)
	f.list(t, f.entry("a"), f.entry("b"))
	m := f.open(t)
	lines := strings.Split(m.View(), "\n")
	if !strings.Contains(lines[3], "\x1b[30;46m") || strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("Balken nur in der ersten Zeile erwartet:\n%q\n%q", lines[3], lines[4])
	}
	m, _ = send(t, m, keyDown)
	lines = strings.Split(m.View(), "\n")
	if strings.Contains(lines[3], "\x1b[30;46m") || !strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("Balken nach ↓ in der zweiten Zeile erwartet:\n%q\n%q", lines[3], lines[4])
	}
}

// script ersetzt git durch ein Skript, das vor dem echten Aufruf body ausführt.
func (f *checkoutFixture) script(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\nexec git \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.g.Path = path
}

const failPull = `for a in "$@"; do [ "$a" = pull ] && exit 1; done`

// Scheitert der Pull nach „Stashen + zurückholen“, hat der Nutzer seine
// Änderungen wieder auf dem ursprünglichen Branch.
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
	if branchOf(t, clone) != "feature" || readTestFile(t, clone, "a.txt") != "lokal\n" || gitIn(t, clone, "stash", "list") != "" {
		t.Error("erwartet: feature mit lokaler Änderung, kein Stash")
	}
}

// Bei „Stashen“ bleibt der Stash wie gewünscht liegen, die Meldung sagt es.
func TestCheckoutPullFailureMentionsStash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m := f.asked(t)
	f.script(t, failPull)
	m, _ = send(t, m, runes("2"))
	if it := cv(m).item(t, "r"); !errors.Is(it.err, errStashLeft) {
		t.Errorf("err=%v; erwartet Hinweis auf den Stash", it.err)
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("Stash muss liegen bleiben: %q", out)
	}
}

// Lokale Änderungen nur in einem Submodul legt git nicht in den Stash; ein
// älterer Stash des Nutzers bleibt unberührt.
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
	writeTestFile(t, clone, "a.txt", "alter Stash\n")
	gitIn(t, clone, "stash")
	writeTestFile(t, sub, "s.txt", "lokal\n")

	m, _ := send(t, f.asked(t), runes("3"))
	if it := cv(m).item(t, "r"); it.state == stateAsking {
		t.Fatalf("unerwartete Frage: %+v", it.ask)
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("fremder Stash muss erhalten bleiben: %q", out)
	}
	if readTestFile(t, clone, "a.txt") != "a\n" || readTestFile(t, sub, "s.txt") != "lokal\n" {
		t.Error("Dateien dürfen sich nicht ändern")
	}
}

// startStashPop beginnt „Stashen + zurückholen“ und kehrt zurück, sobald der
// Branch-Wechsel läuft (er dauert dann noch etwas). done liefert das Ergebnis.
func startStashPop(t *testing.T, f *checkoutFixture) (m tea.Model, done chan tea.Msg) {
	t.Helper()
	m = f.asked(t)
	mark := filepath.Join(t.TempDir(), "wechsel")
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
	t.Fatal("der Wechsel hat nicht begonnen")
	return nil, nil
}

// Abbruch mitten im Ablauf: Der Schritt endet sauber, kein Stash bleibt liegen.
func TestCheckoutStopDoesNotStrandStash(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m, done := startStashPop(t, f)
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	if !inSubview(m) {
		t.Fatal("Ansicht muss auf den laufenden Schritt warten")
	}
	if m, _ = send(t, m, <-done); inSubview(m) {
		t.Errorf("danach soll sich die Ansicht schließen:\n%s", m.View())
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" || readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Errorf("Änderung muss zurückgeholt sein, Stash: %q", out)
	}
}

// Ctrl+C: Wait kehrt erst zurück, wenn der begonnene Schritt beendet ist.
func TestCheckoutWaitFinishesWork(t *testing.T) {
	f := newCheckoutFixture(t)
	_, clone := f.dirty(t, "r")
	m, _ := startStashPop(t, f)
	v := cv(m)
	v.Close()
	if notes := v.Wait(); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
	if out := gitIn(t, clone, "stash", "list"); out != "" || readTestFile(t, clone, "a.txt") != "lokal\n" {
		t.Errorf("Änderung muss zurückgeholt sein, Stash: %q", out)
	}
}

// Bleibt beim Abbrechen etwas zurück, bleibt die Ansicht offen und zeigt es.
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
		t.Fatalf("Ansicht soll den Konflikt zeigen:\n%s", m.View())
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("das nächste Esc verlässt die Ansicht")
	}
}
