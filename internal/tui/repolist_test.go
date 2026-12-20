package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"checkout-cli/internal/config"
	"checkout-cli/internal/provider"
)

type fakeProv struct {
	name  string
	repos []provider.Repo
	err   error
	// block: ListRepos wartet auf den Abbruch des Contexts.
	block   bool
	started chan struct{}
	ctxDone chan struct{}
}

func (f *fakeProv) Info() provider.Info {
	return provider.Info{Name: f.name, Label: f.name, Protocol: "https"}
}

func (f *fakeProv) ListRepos(ctx context.Context) ([]provider.Repo, error) {
	if f.block {
		close(f.started)
		<-ctx.Done()
		close(f.ctxDone)
		return nil, ctx.Err()
	}
	return f.repos, f.err
}

func prepo(owner, name string, flags ...string) provider.Repo {
	r := provider.Repo{
		Name: name, Owner: owner,
		SSHURL:   fmt.Sprintf("git@h:%s/%s.git", owner, name),
		HTTPSURL: fmt.Sprintf("https://h/%s/%s.git", owner, name),
	}
	for _, f := range flags {
		switch f {
		case "archived":
			r.Archived = true
		case "fork":
			r.Fork = true
		case "empty":
			r.Empty = true
		}
	}
	return r
}

func savedEntry(prov, path, dir string) config.Repo {
	return config.Repo{Provider: prov, Path: path, Dir: dir,
		SSHURL: "git@h:" + path + ".git", HTTPSURL: "https://h/" + path + ".git"}
}

// openRepoList öffnet die Ansicht über das echte Menü mit Fake-Providern.
func openRepoList(t *testing.T, cfg *config.Config, ps ...provider.Provider) tea.Model {
	t.Helper()
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	menuItems = []menuItem{{"Repo-Liste pflegen", func(c *config.Config, id viewID) tea.Model {
		return newRepoListView(c, id, ps)
	}}}
	m := tea.Model(newModel(cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, quit := send(t, m, runes("1"))
	if quit || !inSubview(m) {
		t.Fatal("Ansicht erwartet")
	}
	return m
}

func rv(m tea.Model) *repoListView { return m.(model).active.(*repoListView) }

func typeText(t *testing.T, m tea.Model, s string) tea.Model {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			m, _ = send(t, m, tea.KeyMsg{Type: tea.KeySpace})
		} else {
			m, _ = send(t, m, runes(string(r)))
		}
	}
	return m
}

func press(t *testing.T, m tea.Model, keys ...tea.KeyMsg) tea.Model {
	t.Helper()
	for _, k := range keys {
		m, _ = send(t, m, k)
	}
	return m
}

var (
	keySpace     = tea.KeyMsg{Type: tea.KeySpace}
	keyBackspace = tea.KeyMsg{Type: tea.KeyBackspace}
)

func newCfg(t *testing.T) *config.Config { return &config.Config{WorkDir: t.TempDir()} }

func TestRepoListLoadsAndMarks(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("org", "alpha"), prepo("org", "leer", "empty"), prepo("org", "altlast", "archived"), prepo("org", "abzweig", "fork")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("gruppe/unter", "beta")}},
	)
	v := flat(m.View())
	for _, want := range []string{"Repo-Liste pflegen", "Auswahl Repo Provider Hinweis", "Angehakt: 0 von 5 · sichtbar: 3", "[ ] org/alpha gh", "[ ] org/leer gh leer", "[ ] gruppe/unter/beta gl"} {
		if !strings.Contains(v, want) {
			t.Errorf("View enthält %q nicht:\n%s", want, v)
		}
	}
	for _, hidden := range []string{"altlast", "abzweig"} {
		if strings.Contains(v, hidden) {
			t.Errorf("%s sollte ausgeblendet sein:\n%s", hidden, v)
		}
	}
	// A und F blenden ein und aus.
	m = press(t, m, runes("A"))
	if v := flat(m.View()); !strings.Contains(v, "org/altlast gh archiviert") || strings.Contains(v, "abzweig") || !strings.Contains(v, "Archivierte (A): an · Forks (F): aus") {
		t.Errorf("nach A:\n%s", v)
	}
	m = press(t, m, runes("F"))
	if v := flat(m.View()); !strings.Contains(v, "org/abzweig gh Fork") || !strings.Contains(v, "Forks (F): an") {
		t.Errorf("nach F:\n%s", v)
	}
	m = press(t, m, runes("A"), runes("F"))
	if v := m.View(); strings.Contains(v, "altlast") || strings.Contains(v, "abzweig") {
		t.Errorf("nach erneutem A/F:\n%s", v)
	}
}

func TestRepoListShowsLoadingHint(t *testing.T) {
	cfg := newCfg(t)
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, nil) }}}
	m, cmd := newModel(cfg).Update(runes("1"))
	if cmd == nil {
		t.Fatal("Ladebefehl erwartet")
	}
	if v := m.View(); !strings.Contains(v, "lädt…") {
		t.Errorf("Ladehinweis fehlt:\n%s", v)
	}
}

func TestRepoListProviderErrorsDoNotBlockOthers(t *testing.T) {
	cfg := newCfg(t)
	secretErr := errors.New("gh: kaputt \x1b[31mrot\x1b[0m\nzweite Zeile")
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", err: secretErr},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("g", "ok")}},
	)
	v := flat(m.View())
	if !strings.Contains(v, "g/ok gl") {
		t.Errorf("Repos des intakten Providers fehlen:\n%s", v)
	}
	if !strings.Contains(v, `! gh: kaputt \x1b[31mrot\x1b[0m zweite Zeile`) || strings.Contains(v, "\x1b[31m") {
		t.Errorf("Provider-Fehler fehlt oder ist nicht maskiert:\n%q", v)
	}
	// Die Fehlermeldung steht im Statusbereich unter der Tabelle.
	if strings.Index(v, "! gh") < strings.Index(v, "g/ok gl") {
		t.Errorf("Fehler muss unterhalb der Liste stehen:\n%s", v)
	}
}

func TestRepoListFilter(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("Sample", "Alpha"), prepo("sample", "beta"), prepo("andere", "gamma")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("team", "delta")}},
	)
	m = press(t, m, runes("/"))
	if !strings.Contains(m.View(), "Suche: █") {
		t.Errorf("Suchfeld erwartet:\n%s", m.View())
	}
	// Sonst Einzeltasten: "a" ist hier Text, hakt nichts an.
	m = typeText(t, m, "SAMP")
	v := flat(m.View())
	if !strings.Contains(v, "Sample/Alpha") || !strings.Contains(v, "sample/beta") || strings.Contains(v, "gamma") || strings.Contains(v, "delta") {
		t.Errorf("Filter nach Pfad (ohne Groß-/Kleinschreibung):\n%s", v)
	}
	if strings.Contains(v, "[x]") {
		t.Errorf("Eingabe darf nichts anhaken:\n%s", v)
	}
	m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace)
	m = typeText(t, m, "GL")
	if v := flat(m.View()); !strings.Contains(v, "team/delta gl") || strings.Contains(v, "alpha") {
		t.Errorf("Filter nach Provider:\n%s", v)
	}
	// Enter übernimmt den Filter und schließt das Feld; Einzeltasten wirken wieder.
	m = press(t, m, keyEnter)
	if v := m.View(); !strings.Contains(v, "Filter: „GL“") || strings.Contains(v, "Suche:") {
		t.Errorf("nach Enter:\n%s", v)
	}
	m = press(t, m, keySpace)
	if v := flat(m.View()); !strings.Contains(v, "[x] team/delta gl") {
		t.Errorf("Leertaste soll anhaken:\n%s", v)
	}
	// Esc im Suchfeld leert und schließt; die Ansicht bleibt offen.
	m = press(t, m, runes("/"), keyEsc)
	if !inSubview(m) {
		t.Fatal("Esc im Suchfeld darf die Ansicht nicht verlassen")
	}
	if v := m.View(); strings.Contains(v, "Filter:") || strings.Contains(v, "Suche:") || !strings.Contains(v, "alpha") && !strings.Contains(v, "Alpha") {
		t.Errorf("nach Esc in der Suche:\n%s", v)
	}
	// Teiltext im Namen.
	m = press(t, m, runes("/"))
	m = typeText(t, m, "lph")
	if v := m.View(); !strings.Contains(v, "Alpha") || strings.Contains(v, "beta") {
		t.Errorf("Filter nach Namensteil:\n%s", v)
	}
	// Kein Treffer.
	m = typeText(t, m, "zzz")
	if v := m.View(); !strings.Contains(v, "(keine Treffer)") {
		t.Errorf("keine Treffer erwartet:\n%s", v)
	}
	// Leerzeichen im Filter.
	m = press(t, m, keyEsc, runes("/"))
	m = typeText(t, m, "a b")
	if v := m.View(); !strings.Contains(v, "(keine Treffer)") || !strings.Contains(v, "Suche: a b█") {
		t.Errorf("Leerzeichen:\n%s", v)
	}
}

func TestRepoListCheckAllAndNoneOnlyVisible(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{
		prepo("a", "one"), prepo("a", "two"), prepo("b", "three"), prepo("b", "old", "archived"),
	}})
	m = press(t, m, runes("/"))
	m = typeText(t, m, "a/")
	m = press(t, m, keyEnter, runes("a"))
	if v := m.View(); !strings.Contains(v, "Angehakt: 2 von 4") {
		t.Errorf("a soll nur gefilterte Einträge anhaken:\n%s", v)
	}
	// Filter leeren: das nicht sichtbare archivierte Repo bleibt unangetastet.
	m = press(t, m, runes("/"), keyEsc, runes("a"))
	if v := m.View(); !strings.Contains(v, "Angehakt: 3 von 4") {
		t.Errorf("a ohne Filter (archivierte bleiben aus):\n%s", v)
	}
	m = press(t, m, runes("/"))
	m = typeText(t, m, "three")
	m = press(t, m, keyEnter, runes("n"))
	if v := m.View(); !strings.Contains(v, "Angehakt: 2 von 4") {
		t.Errorf("n soll nur sichtbare abwählen:\n%s", v)
	}
	m = press(t, m, runes("/"), keyEsc, runes("n"))
	if v := m.View(); !strings.Contains(v, "Angehakt: 0 von 4") {
		t.Errorf("n ohne Filter:\n%s", v)
	}
}

func TestRepoListMovingAndToggling(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b"), prepo("o", "c")}})
	m = press(t, m, keyDown, keySpace, runes("j"), keySpace, runes("k"), keySpace) // b an, c an, b ab
	v := flat(m.View())
	if !strings.Contains(v, "[ ] o/a gh") || !strings.Contains(v, "[ ] o/b gh") || !strings.Contains(v, "[x] o/c gh") {
		t.Errorf("Auswahl:\n%s", v)
	}
	if got := rv(m).cursor; got != 1 {
		t.Errorf("Cursor sollte auf b stehen, steht auf %d", got)
	}
	if !strings.Contains(v, "ungespeicherte Änderungen") {
		t.Errorf("Änderungsanzeige fehlt:\n%s", v)
	}
	// Am Anfang/Ende bleibt der Cursor stehen.
	m = press(t, m, keyUp, keyUp, keyUp, keyDown, keyDown, keyDown, keyDown)
	if got := rv(m).cursor; got != 2 {
		t.Errorf("Cursor am Ende: %d", got)
	}
}

func TestRepoListSavedEntriesAndMissing(t *testing.T) {
	cfg := newCfg(t)
	saved := []config.Repo{
		savedEntry("gh", "org/alpha", "alpha-lokal"), // gefunden, eigener dir
		savedEntry("gh", "org/weg", "weg"),           // nicht mehr gefunden
		savedEntry("gibts-nicht", "x/y", "y"),        // Provider unbekannt
		savedEntry("gl-down", "g/z", "z"),            // Provider fiel aus
	}
	if err := config.SaveRepos(cfg.WorkDir, saved); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("org", "alpha"), prepo("org", "neu")}},
		&fakeProv{name: "gl-down", err: errors.New("gl-down: Server nicht erreichbar.")},
	)
	v := flat(m.View())
	for _, want := range []string{
		"Angehakt: 4 von 5",
		"[x] org/alpha gh\n",
		"[ ] org/neu gh",
		"[x] org/weg gh nicht gefunden",
		"[x] x/y (unbekannter Provider) nicht gefunden",
		"[x] g/z gl-down\n", // Ausfall: kein "nicht gefunden"
		"! gl-down: Server nicht erreichbar.",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("View enthält %q nicht:\n%s", want, v)
		}
	}
	if strings.Contains(v, "ungespeicherte") {
		t.Errorf("ohne Änderung keine Änderungsanzeige:\n%s", v)
	}
	// Nicht gefundene Einträge lassen sich abwählen; Speichern entfernt sie, der
	// eigene dir bleibt für gefundene Einträge erhalten.
	m = press(t, m, keyDown, keyDown) // org/alpha, org/neu überspringen: org/weg
	if got := rv(m).items[rv(m).current()].entry.Path; got != "org/weg" {
		t.Fatalf("Cursor auf org/weg erwartet, steht auf %s:\n%s", got, m.View())
	}
	m = press(t, m, keySpace, runes("s"))
	if v := m.View(); !strings.Contains(v, "gespeichert (3 Repos)") {
		t.Errorf("Meldung fehlt:\n%s", v)
	}
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil || len(got) != 3 {
		t.Fatalf("LoadRepos = %v, %v", got, err)
	}
	if got[0].Path != "org/alpha" || got[0].Dir != "alpha-lokal" {
		t.Errorf("dir nicht erhalten: %+v", got[0])
	}
}

func TestRepoListSaveWritesEntriesSorted(t *testing.T) {
	cfg := newCfg(t)
	path := filepath.Join(cfg.WorkDir, config.LocalFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# mein Kommentar\nproviders: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg,
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("gruppe/unter", "zzz"), prepo("gruppe", "aaa")}},
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("org", "b"), prepo("org", "a")}},
	)
	m = press(t, m, runes("a"), runes("s")) // alle anhaken und speichern
	if !inSubview(m) {
		t.Fatal("Speichern muss in der Ansicht bleiben")
	}
	if v := m.View(); !strings.Contains(v, "gespeichert (4 Repos)") || strings.Contains(v, "ungespeicherte") {
		t.Errorf("View:\n%s", v)
	}
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []config.Repo{
		savedEntry("gh", "org/a", "a"), savedEntry("gh", "org/b", "b"),
		savedEntry("gl", "gruppe/aaa", "aaa"), savedEntry("gl", "gruppe/unter/zzz", "zzz"),
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Einträge = %+v\nerwartet %+v", got, want)
	}
	if out, _ := os.ReadFile(path); !strings.HasPrefix(string(out), "# mein Kommentar\nproviders: []\n") {
		t.Errorf("übriger Inhalt verändert:\n%s", out)
	}
	// Esc ohne Änderung seit dem Speichern verlässt die Ansicht ohne Rückfrage.
	m = press(t, m, keyEsc)
	if inSubview(m) {
		t.Error("Esc ohne Änderungen soll zurück ins Menü führen")
	}
}

func TestRepoListLeavePrompt(t *testing.T) {
	setup := func(t *testing.T) (tea.Model, *config.Config) {
		cfg := newCfg(t)
		m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b")}})
		return press(t, m, keySpace), cfg // a anhaken
	}

	t.Run("ohne Änderungen sofort zurück", func(t *testing.T) {
		m := openRepoList(t, newCfg(t), &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a")}})
		if m = press(t, m, keyEsc); inSubview(m) {
			t.Error("Esc soll zurück ins Menü führen")
		}
	})
	t.Run("abbrechen", func(t *testing.T) {
		m, _ := setup(t)
		m = press(t, m, keyEsc)
		if v := flat(m.View()); !inSubview(m) || !strings.Contains(v, "Ungespeicherte Änderungen: speichern oder verwerfen?") || !strings.Contains(v, "s speichern v verwerfen Esc abbrechen") {
			t.Fatalf("Rückfrage erwartet:\n%s", m.View())
		}
		// Andere Tasten tun in der Rückfrage nichts.
		m = press(t, m, keySpace, runes("a"), runes("q"))
		if !strings.Contains(m.View(), "Angehakt: 1 von 2") {
			t.Errorf("Auswahl darf sich nicht ändern:\n%s", m.View())
		}
		m = press(t, m, keyEsc)
		if !inSubview(m) || strings.Contains(m.View(), "v verwerfen") || strings.Contains(m.View(), "Ungespeicherte Änderungen:") {
			t.Errorf("Esc in der Rückfrage bricht ab, die Liste bleibt:\n%s", m.View())
		}
	})
	t.Run("verwerfen", func(t *testing.T) {
		m, cfg := setup(t)
		m = press(t, m, keyEsc, runes("v"))
		if inSubview(m) {
			t.Error("verwerfen soll zurück ins Menü führen")
		}
		if got, _ := config.LoadRepos(cfg.WorkDir); len(got) != 0 {
			t.Errorf("verworfene Änderungen wurden gespeichert: %v", got)
		}
	})
	t.Run("speichern", func(t *testing.T) {
		m, cfg := setup(t)
		m = press(t, m, keyEsc, runes("s"))
		if inSubview(m) {
			t.Error("speichern soll danach zurück ins Menü führen")
		}
		if got, _ := config.LoadRepos(cfg.WorkDir); len(got) != 1 || got[0].Path != "o/a" {
			t.Errorf("gespeichert = %v", got)
		}
	})
	t.Run("Speichern scheitert", func(t *testing.T) {
		m, cfg := setup(t)
		if err := os.MkdirAll(filepath.Join(cfg.WorkDir, ".checkout-cli"), 0o755); err != nil {
			t.Fatal(err)
		}
		// Kaputte Config: Speichern schlägt fehl, die Ansicht bleibt.
		if err := os.WriteFile(filepath.Join(cfg.WorkDir, config.LocalFile), []byte("providers: [\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		m = press(t, m, keyEsc, runes("s"))
		if !inSubview(m) || !strings.Contains(m.View(), "Speichern fehlgeschlagen") {
			t.Errorf("Fehlermeldung und offene Ansicht erwartet:\n%s", m.View())
		}
	})
}

func TestRepoListLeavingCancelsLoading(t *testing.T) {
	cfg := newCfg(t)
	slow := &fakeProv{name: "slow", block: true, started: make(chan struct{}), ctxDone: make(chan struct{})}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, []provider.Provider{slow}) }}}

	m, cmd := newModel(cfg).Update(runes("1"))
	if cmd == nil {
		t.Fatal("Ladebefehl erwartet")
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- runCmd(cmd) }()
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Laden startete nicht")
	}

	m, quit := send(t, m, keyEsc) // während des Ladens: abbrechen und zurück
	if quit || inSubview(m) {
		t.Fatal("Esc beim Laden soll zurück ins Menü führen")
	}
	select {
	case <-slow.ctxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Context des Ladens wurde nicht abgebrochen")
	}
	// Das verspätete Ergebnis erreicht das Menü und wird verworfen.
	var late tea.Msg
	select {
	case late = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("Ladebefehl kehrte nicht zurück")
	}
	m, _ = send(t, m, late)
	if inSubview(m) {
		t.Error("verspätetes Ergebnis darf keine Ansicht öffnen")
	}
}

// runCmd führt cmd aus und liefert die erste Nachricht (ggf. aus einem Batch).
func runCmd(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if m := runCmd(c); m != nil {
				return m
			}
		}
		return nil
	}
	return msg
}

// gitInit legt in dir ein Git-Repo an, mit origin = origin (leer: ohne origin).
func gitInit(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmds := [][]string{{"init", "-q"}}
	if origin != "" {
		cmds = append(cmds, []string{"remote", "add", "origin", origin})
	}
	for _, args := range cmds {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestRepoListDirCollisionAsksForOtherName(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("a", "tool"), prepo("b", "TOOL")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("g", "tool")}},
	)
	m = press(t, m, keySpace) // gh a/tool
	if !strings.Contains(flat(m.View()), "[x] a/tool gh") {
		t.Fatalf("erster Eintrag sollte angehakt sein:\n%s", m.View())
	}
	m = press(t, m, keyDown, keySpace) // gh b/TOOL: gleicher dir (ohne Groß-/Kleinschreibung)
	v := flat(m.View())
	for _, want := range []string{"[ ] b/TOOL gh", "Anderer Verzeichnisname für b/TOOL: █", "Verzeichnisname „TOOL“ ist schon vergeben", "Esc abbrechen, Repo wird nicht angehakt"} {
		if !strings.Contains(v, want) {
			t.Errorf("Rückfrage erwartet, %q fehlt:\n%s", want, v)
		}
	}
	// In der Rückfrage sind alle Tasten Texteingabe (q, a, s, Leertaste, /).
	m = typeText(t, m, "q a")
	m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace) // leer, ein Backspace zu viel
	m = typeText(t, m, "tool")                                              // wieder derselbe Name
	if v := m.View(); !strings.Contains(v, "Anderer Verzeichnisname für b/TOOL: tool█") {
		t.Errorf("Eingabe:\n%s", v)
	}
	// Der Name wird erneut geprüft: weiter vergeben, Rückfrage bleibt.
	m = press(t, m, keyEnter)
	if v := flat(m.View()); !strings.Contains(v, "Verzeichnisname „tool“ ist schon vergeben") || !strings.Contains(v, "[ ] b/TOOL gh") || rv(m).rename == nil {
		t.Errorf("zweite Prüfung:\n%s", v)
	}
	// Ungültige Namen werden ebenfalls abgelehnt (leer, mit Schrägstrich, „..“).
	for _, bad := range []string{"", "x/y", ".."} {
		m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace, keyBackspace)
		m = typeText(t, m, bad)
		m = press(t, m, keyEnter)
		if v := m.View(); !strings.Contains(v, "Kein gültiger Ordnername") || rv(m).rename == nil {
			t.Errorf("%q muss abgelehnt werden:\n%s", bad, v)
		}
	}
	// Ein freier Name wird übernommen, das Repo angehakt und der Name gespeichert.
	m = press(t, m, keyBackspace, keyBackspace)
	m = typeText(t, m, "tool-b")
	m = press(t, m, keyEnter, runes("s"))
	if v := flat(m.View()); !strings.Contains(v, "[x] b/TOOL gh") || strings.Contains(v, "Anderer Verzeichnisname") || !strings.Contains(v, "gespeichert (2 Repos)") {
		t.Errorf("nach Übernahme:\n%s", v)
	}
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil || len(got) != 2 || got[0].Dir != "tool" || got[1].Path != "b/TOOL" || got[1].Dir != "tool-b" {
		t.Errorf("gespeichert = %+v, %v", got, err)
	}
}

func TestRepoListCancelingRenameDoesNotCheck(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("a", "tool"), prepo("b", "tool")}})
	m = press(t, m, keySpace, keyDown, keySpace) // zweites kollidiert
	m = typeText(t, m, "anders")
	m = press(t, m, keyEsc)
	v := flat(m.View())
	if !inSubview(m) || rv(m).rename != nil || strings.Contains(v, "Anderer Verzeichnisname") || !strings.Contains(v, "[ ] b/tool gh") || !strings.Contains(v, "Angehakt: 1 von 2") {
		t.Errorf("Esc bricht nur die Rückfrage ab, das Repo bleibt abgehakt:\n%s", v)
	}
	if rv(m).items[1].entry.Dir != "tool" {
		t.Errorf("dir darf sich nicht ändern: %q", rv(m).items[1].entry.Dir)
	}
	// Erneutes Anhaken fragt wieder, und Abbrechen ändert nichts am Speicherstand.
	m = press(t, m, keySpace, keyEsc, runes("s"))
	got, _ := config.LoadRepos(cfg.WorkDir)
	if len(got) != 1 || got[0].Path != "a/tool" {
		t.Errorf("gespeichert = %+v", got)
	}
}

func TestRepoListExistingFolderCollision(t *testing.T) {
	cfg := newCfg(t)
	// Klone dieses Repos: origin = SSH-URL, HTTPS-URL ohne .git, mit Schrägstrich.
	gitInit(t, filepath.Join(cfg.WorkDir, "klon-ssh"), "git@h:o/klon-ssh.git")
	gitInit(t, filepath.Join(cfg.WorkDir, "klon-https"), "https://h/o/klon-https")
	gitInit(t, filepath.Join(cfg.WorkDir, "klon-slash"), "https://h/o/klon-slash.git/")
	// Kein Klon dieses Repos.
	gitInit(t, filepath.Join(cfg.WorkDir, "fremd"), "git@h:andere/fremd.git")
	gitInit(t, filepath.Join(cfg.WorkDir, "ohne-origin"), "")
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "kein-repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.WorkDir, "datei"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var repos []provider.Repo
	for _, n := range []string{"klon-ssh", "klon-https", "klon-slash", "fremd", "ohne-origin", "kein-repo", "datei", "neu"} {
		repos = append(repos, prepo("o", n))
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: repos})

	// Reihenfolge der Liste ist alphabetisch nach Pfad.
	want := map[string]string{ // Pfad -> Rückfrage?
		"o/datei": "ask", "o/fremd": "ask", "o/klon-https": "", "o/klon-slash": "", "o/klon-ssh": "",
		"o/kein-repo": "ask", "o/neu": "", "o/ohne-origin": "ask",
	}
	for range repos {
		it := rv(m).items[rv(m).current()]
		m = press(t, m, keySpace)
		asks := rv(m).rename != nil
		if asks != (want[it.entry.Path] == "ask") {
			t.Errorf("%s: Rückfrage = %v\n%s", it.entry.Path, asks, m.View())
		}
		if asks {
			if v := m.View(); !strings.Contains(v, "existiert im Startordner und gehört nicht zu diesem Repo") {
				t.Errorf("%s: Grund fehlt:\n%s", it.entry.Path, v)
			}
			m = press(t, m, keyEsc)
		}
		m = press(t, m, keyDown)
	}
	if v := m.View(); !strings.Contains(v, "Angehakt: 4 von 8") {
		t.Errorf("vier Repos ohne Kollision:\n%s", v)
	}
}

func TestRepoListRenameIsCheckedAgainstFolders(t *testing.T) {
	cfg := newCfg(t)
	gitInit(t, filepath.Join(cfg.WorkDir, "fremd"), "git@h:andere/fremd.git")
	gitInit(t, filepath.Join(cfg.WorkDir, "mein-klon"), "git@h:o/fremd.git")
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "fremd")}})
	m = press(t, m, keySpace)
	if rv(m).rename == nil {
		t.Fatalf("Rückfrage erwartet:\n%s", m.View())
	}
	// Ein anderer Ordner, der nicht zum Repo gehört, wird erneut abgelehnt.
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "belegt"), 0o755); err != nil {
		t.Fatal(err)
	}
	m = typeText(t, m, "belegt")
	m = press(t, m, keyEnter)
	if v := m.View(); rv(m).rename == nil || !strings.Contains(v, "Ordner „belegt“ existiert") {
		t.Errorf("belegter Ordner:\n%s", v)
	}
	// Ein vorhandener Klon dieses Repos ist als Name erlaubt.
	m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace, keyBackspace, keyBackspace)
	m = typeText(t, m, "mein-klon")
	m = press(t, m, keyEnter)
	if v := flat(m.View()); rv(m).rename != nil || !strings.Contains(v, "[x] o/fremd gh") {
		t.Errorf("Klon als Name:\n%s", v)
	}
	if got := rv(m).items[0].entry.Dir; got != "mein-klon" {
		t.Errorf("dir = %q", got)
	}
}

// Liegt der Startordner selbst in einem Git-Repo, zählt ein Unterordner ohne
// eigenes .git nicht als Klon.
func TestRepoListFolderInsideOtherRepoIsForeign(t *testing.T) {
	cfg := newCfg(t)
	gitInit(t, cfg.WorkDir, "git@h:o/x.git")
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "x")}})
	if m = press(t, m, keySpace); rv(m).rename == nil {
		t.Errorf("Rückfrage erwartet:\n%s", m.View())
	}
}

func TestRepoListCheckAllSkipsCollisions(t *testing.T) {
	cfg := newCfg(t)
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "belegt"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("a", "tool"), prepo("b", "TOOL"), prepo("c", "eigen"), prepo("d", "belegt")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("g", "tool")}},
	)
	m = press(t, m, runes("a"))
	v := m.View()
	if !strings.Contains(v, "3 nicht angehakt (Namenskollision") || !strings.Contains(v, "Angehakt: 2 von 5") || rv(m).rename != nil {
		t.Errorf("a mit Kollisionen (keine Rückfrage):\n%s", v)
	}
	// Nach dem Abwählen ist der Name wieder frei.
	m = press(t, m, runes("n"), keyDown, keySpace)
	if rv(m).rename != nil || !strings.Contains(flat(m.View()), "[x] b/TOOL gh") {
		t.Errorf("nach Abwählen sollte der Name frei sein:\n%s", m.View())
	}
}

func TestRepoListUnsavableEntryIsRefused(t *testing.T) {
	cfg := newCfg(t)
	bad := prepo("a", "x")
	bad.HTTPSURL = "" // keine Klon-URL
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{bad}})
	m = press(t, m, keySpace)
	v := flat(m.View())
	if !strings.Contains(v, "[ ] a/x gh") || !strings.Contains(v, "nicht speicherbar") {
		t.Errorf("View:\n%s", v)
	}
}

func TestRepoListBlockedByBrokenSavedList(t *testing.T) {
	cfg := newCfg(t)
	path := filepath.Join(cfg.WorkDir, config.LocalFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "repos:\n  - {provider: gh, path: a/x, dir: '../x', ssh_url: 'git@h:a/x.git', https_url: 'https://h/a/x.git'}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	p := &countingProv{n: &calls}
	m := openRepoList(t, cfg, p)
	v := m.View()
	if !strings.Contains(v, "Die Repo-Liste lässt sich nicht lesen") || !strings.Contains(v, "dir ist kein einfacher Ordnername") || !strings.Contains(v, "Esc zurück") {
		t.Errorf("Fehleransicht erwartet:\n%s", v)
	}
	if calls.Load() != 0 {
		t.Error("bei kaputter Liste darf nichts geladen werden")
	}
	// Bearbeiten ist nicht möglich: nur Esc wirkt.
	m = press(t, m, keySpace, runes("a"), runes("s"), runes("/"), runes("q"))
	if !inSubview(m) {
		t.Fatal("nur Esc darf die Ansicht verlassen")
	}
	if out, _ := os.ReadFile(path); string(out) != body {
		t.Errorf("Datei verändert:\n%s", out)
	}
	if m = press(t, m, keyEsc); inSubview(m) {
		t.Error("Esc soll zurück ins Menü führen")
	}
}

type countingProv struct{ n *atomic.Int32 }

func (c *countingProv) Info() provider.Info { return provider.Info{Name: "gh", Label: "gh"} }
func (c *countingProv) ListRepos(context.Context) ([]provider.Repo, error) {
	c.n.Add(1)
	return nil, nil
}

func TestRepoListScrolls(t *testing.T) {
	cfg := newCfg(t)
	var repos []provider.Repo
	for i := 0; i < 30; i++ {
		repos = append(repos, prepo("o", fmt.Sprintf("r%02d", i)))
	}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model {
		return newRepoListView(c, id, []provider.Provider{&fakeProv{name: "gh", repos: repos}})
	}}}
	m := tea.Model(newModel(cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 14})
	m, _ = send(t, m, runes("1"))

	v := m.View()
	if !strings.Contains(v, "o/r00") || strings.Contains(v, "o/r29") {
		t.Errorf("Anfang der Liste:\n%s", v)
	}
	checkSize(t, v, 80, 14)
	for range 29 {
		m = press(t, m, keyDown)
	}
	v = m.View()
	if !strings.Contains(v, "o/r29") || strings.Contains(v, "o/r00") || rv(m).cursor != 29 {
		t.Errorf("Ende der Liste:\n%s", v)
	}
	for range 29 {
		m = press(t, m, keyUp)
	}
	if v := m.View(); !strings.Contains(v, "o/r00") || strings.Contains(v, "o/r29") || rv(m).cursor != 0 {
		t.Errorf("wieder am Anfang:\n%s", v)
	}
	// Kleine Fenster: mindestens drei Zeilen.
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 5})
	if v := m.View(); !strings.Contains(v, "o/r00") {
		t.Errorf("kleines Fenster:\n%s", v)
	}
}

func TestRepoListMasksForeignText(t *testing.T) {
	cfg := newCfg(t)
	evil := prepo("o\x1b[31m", "n\x07ame")
	m := openRepoList(t, cfg, &fakeProv{name: "g\x1b]0;x\ah", repos: []provider.Repo{evil}})
	m = press(t, m, runes("/"))
	m = typeText(t, m, "a")
	v := m.View()
	if strings.ContainsAny(v, "\x1b\x07") {
		t.Errorf("unmaskierte Steuerzeichen:\n%q", v)
	}
	if !strings.Contains(v, `o\x1b[31m/n\aame`) {
		t.Errorf("maskierter Pfad fehlt:\n%q", v)
	}
}

func TestRepoListLongProviderErrorWrapsWithinHeight(t *testing.T) {
	cfg := newCfg(t)
	long := "gh: " + strings.Repeat("sehr lange Meldung ", 15)
	var repos []provider.Repo
	for i := 0; i < 20; i++ {
		repos = append(repos, prepo("o", fmt.Sprintf("r%02d", i)))
	}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model {
		return newRepoListView(c, id, []provider.Provider{&fakeProv{name: "gh", err: errors.New(long)}, &fakeProv{name: "gl", repos: repos}})
	}}}
	m := tea.Model(newModel(cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 60, Height: 20})
	m, _ = send(t, m, runes("1"))
	v := m.View()
	if !strings.Contains(v, "! gh: sehr lange Meldung") || !strings.Contains(v, "sehr lange Meldung") {
		t.Errorf("Fehler fehlt:\n%s", v)
	}
	if lines := strings.Count(v, "\n"); lines > 20 {
		t.Errorf("Ansicht hat %d Zeilen bei Höhe 20:\n%s", lines, v)
	}
}

// Angezeigt wird Info.Label, nie der rohe Providername (der ein Token sein könnte).
func TestRepoListShowsLabelNotName(t *testing.T) {
	const tokenName = "ghp_SYNTHETISCHERTOKENNAME"
	cfg := newCfg(t)
	p := &labelProv{fakeProv{name: tokenName, repos: []provider.Repo{prepo("o", "x")}}, "#2"}
	m := openRepoList(t, cfg, p)
	v := flat(m.View())
	if strings.Contains(v, tokenName) || !strings.Contains(v, "[ ] o/x #2") {
		t.Errorf("Label erwartet, Name verboten:\n%s", v)
	}
	// Auch die Suche arbeitet mit dem Label, nicht mit dem Namen.
	m = press(t, m, runes("/"))
	m = typeText(t, m, "ghp_")
	if v := m.View(); !strings.Contains(v, "(keine Treffer)") || strings.Contains(v, tokenName) {
		t.Errorf("Suche nach dem Namen darf nichts finden:\n%s", v)
	}
	// Ein gespeicherter Eintrag eines Providers, der nicht im Ergebnis steht,
	// zeigt nie den rohen Namen aus der Datei.
	if err := config.SaveRepos(cfg.WorkDir, []config.Repo{savedEntry(tokenName+"x", "a/b", "b")}); err != nil {
		t.Fatal(err)
	}
	m = openRepoList(t, cfg, p)
	if v := flat(m.View()); strings.Contains(v, tokenName) || !strings.Contains(v, "a/b (unbekannter Provider) nicht gefunden") {
		t.Errorf("unbekannter Provider:\n%s", v)
	}
}

type labelProv struct {
	fakeProv
	label string
}

func (l *labelProv) Info() provider.Info {
	return provider.Info{Name: l.name, Label: l.label, Protocol: "https"}
}

func TestRepoListMergeKeepsSavedURLsWhenNewOnesAreInvalid(t *testing.T) {
	cfg := newCfg(t)
	saved := config.Repo{Provider: "gh", Path: "o/a", Dir: "mein-dir", SSHURL: "git@alt:o/a.git", HTTPSURL: "https://alt/o/a.git"}
	if err := config.SaveRepos(cfg.WorkDir, []config.Repo{saved}); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*provider.Repo){
		"beide ungültig": func(r *provider.Repo) {
			r.SSHURL, r.HTTPSURL = "ext::sh -c boese", "https://tok:en@h/o/a.git"
		},
		"leer": func(r *provider.Repo) { r.SSHURL, r.HTTPSURL = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			r := prepo("o", "a")
			mut(&r)
			m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{r}})
			m = press(t, m, runes("s"))
			got, err := config.LoadRepos(cfg.WorkDir)
			if err != nil || len(got) != 1 || got[0] != saved {
				t.Fatalf("gespeicherte URLs müssen bleiben: %+v, %v", got, err)
			}
		})
	}
	t.Run("gültige neue URLs werden übernommen", func(t *testing.T) {
		r := prepo("o", "a")
		r.SSHURL, r.HTTPSURL = "git@neu:o/a.git", "https://neu/o/a.git"
		m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{r}})
		press(t, m, runes("s"))
		got, _ := config.LoadRepos(cfg.WorkDir)
		if len(got) != 1 || got[0].SSHURL != "git@neu:o/a.git" || got[0].HTTPSURL != "https://neu/o/a.git" || got[0].Dir != "mein-dir" {
			t.Errorf("gespeichert = %+v", got)
		}
	})
	t.Run("ein ungültiges Feld", func(t *testing.T) {
		r := prepo("o", "a")
		r.SSHURL, r.HTTPSURL = "git@neu2:o/a.git", "https://u:p@neu2/o/a.git"
		m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{r}})
		press(t, m, runes("s"))
		got, _ := config.LoadRepos(cfg.WorkDir)
		if len(got) != 1 || got[0].SSHURL != "git@neu2:o/a.git" || got[0].HTTPSURL != "https://neu/o/a.git" {
			t.Errorf("je Feld entscheiden: %+v", got)
		}
	})
}

func TestRepoListKeepsSeveralSavedEntriesOfOneRepo(t *testing.T) {
	cfg := newCfg(t)
	saved := []config.Repo{savedEntry("gh", "o/a", "a-eins"), savedEntry("gh", "o/a", "a-zwei"), savedEntry("gh", "o/gone", "g1"), savedEntry("gh", "o/gone", "g2")}
	if err := config.SaveRepos(cfg.WorkDir, saved); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b")}})
	v := flat(m.View())
	if strings.Count(v, "[x] o/a gh\n") != 2 || !strings.Contains(v, "Angehakt: 4 von 5") || strings.Count(v, "o/gone gh nicht gefunden") != 2 {
		t.Errorf("beide Einträge je Repo erwartet:\n%s", v)
	}
	if strings.Contains(v, "ungespeicherte") {
		t.Errorf("keine Änderung erwartet:\n%s", v)
	}
	press(t, m, runes("s"))
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil || fmt.Sprint(got) != fmt.Sprint(saved) {
		t.Fatalf("gespeichert = %+v, %v\nerwartet %+v", got, err, saved)
	}
}

// Ctrl+C beendet das Programm und bricht vorher das Laden der Ansicht ab.
func TestRepoListCtrlCCancelsLoading(t *testing.T) {
	cfg := newCfg(t)
	slow := &fakeProv{name: "slow", block: true, started: make(chan struct{}), ctxDone: make(chan struct{})}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, []provider.Provider{slow}) }}}
	m, cmd := newModel(cfg).Update(runes("1"))
	go runCmd(cmd)
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Laden startete nicht")
	}
	if _, quit := send(t, m, keyCtrlC); !quit {
		t.Fatal("Ctrl+C soll beenden")
	}
	select {
	case <-slow.ctxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+C hat das Laden nicht abgebrochen")
	}
}

// Jeder Zustand der Ansicht füllt das Terminal genau (Breite × Höhe).
func TestRepoListLayoutFillsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]
		cfg := newCfg(t)
		gitInit(t, filepath.Join(cfg.WorkDir, "tool"), "git@h:fremd/tool.git")
		m := openRepoList(t, cfg,
			&fakeProv{name: "gh", err: errors.New("gh: " + strings.Repeat("sehr lange Meldung ", 10))},
			&fakeProv{name: "gl", repos: []provider.Repo{prepo("o", "tool"), prepo("o", "a", "archived", "fork", "empty")}},
		)
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		checkSize(t, m.View(), w, h) // Liste mit Provider-Fehler
		m = press(t, m, keySpace)    // Namenskollision: Rückfrage
		checkSize(t, m.View(), w, h)
		m = press(t, m, keyEsc, runes("/"))
		m = typeText(t, m, "zzz")
		checkSize(t, m.View(), w, h) // Suche ohne Treffer
		m = press(t, m, keyEnter)
		checkSize(t, m.View(), w, h) // Filter ohne Treffer übernommen
	}

	// Laden und Fehleransicht.
	cfg := newCfg(t)
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, nil) }}}
	m, _ := newModel(cfg).Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(runes("1"))
	checkSize(t, m.View(), 80, 24)
}

func TestRepoListLeavePromptFillsTerminal(t *testing.T) {
	m := openRepoList(t, newCfg(t), &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a")}})
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = press(t, m, keySpace, keyEsc)
	if !rv(m).confirm {
		t.Fatal("Rückfrage erwartet")
	}
	checkSize(t, m.View(), 80, 24)
}

// Die Tastenleisten der Ansicht passen bei 80 Spalten vollständig.
func TestRepoListKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"Liste": keysRepoList, "Suche": keysRepoSearch, "Namensrückfrage": keysRepoRename,
		"Verlassen": keysRepoLeave, "Laden": keysRepoLoad, "Zurück": keysRepoBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q fehlt in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

// Die Zeile unter dem Cursor ist der Auswahlbalken; ohne Treffer gibt es keinen.
func TestRepoListCursorRowIsBar(t *testing.T) {
	orig := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(orig)

	m := openRepoList(t, newCfg(t), &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b")}})
	lines := strings.Split(m.View(), "\n")
	if !strings.Contains(lines[3], "\x1b[30;46m") || strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("Balken nur in der ersten Zeile erwartet:\n%q\n%q", lines[3], lines[4])
	}
	m = press(t, m, keyDown)
	lines = strings.Split(m.View(), "\n")
	if strings.Contains(lines[3], "\x1b[30;46m") || !strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("Balken nach ↓ in der zweiten Zeile erwartet:\n%q\n%q", lines[3], lines[4])
	}
	m = press(t, m, runes("/"))
	m = typeText(t, m, "zzz")
	if v := m.View(); !strings.Contains(v, "(keine Treffer)") || strings.Contains(strings.Split(v, "\n")[3], "\x1b[30;46m") {
		t.Errorf("ohne Treffer kein Balken:\n%q", v)
	}
}

// Kommt eine Nachfrage dazu, bleibt der Cursor sichtbar (der
// Statusbereich hat immer dieselbe Höhe).
func TestRepoListStatusAreaKeepsCursorVisible(t *testing.T) {
	cfg := newCfg(t)
	var repos []provider.Repo
	for i := 0; i < 30; i++ {
		repos = append(repos, prepo("o", fmt.Sprintf("r%02d", i)))
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: repos})
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	for range 29 {
		m = press(t, m, keyDown)
	}
	for _, k := range []tea.KeyMsg{keySpace, keyEsc, keyEsc} {
		m = press(t, m, k)
		if v := m.View(); !strings.Contains(v, "o/r29") {
			t.Errorf("Cursor nicht sichtbar:\n%s", v)
		}
	}
}
