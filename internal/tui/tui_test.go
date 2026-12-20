package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
)

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

var (
	keyEnter = tea.KeyMsg{Type: tea.KeyEnter}
	keyEsc   = tea.KeyMsg{Type: tea.KeyEsc}
	keyCtrlC = tea.KeyMsg{Type: tea.KeyCtrlC}
	keyUp    = tea.KeyMsg{Type: tea.KeyUp}
	keyDown  = tea.KeyMsg{Type: tea.KeyDown}
)

// send schickt msg an das Modell und führt den zurückgegebenen Befehl aus
// (rekursiv über Batches); Ergebnisse gehen wieder ins Modell, damit BackMsg &
// Co. dort ankommen. Das Ergebnis ist das neue Modell und ob tea.QuitMsg
// aufgetreten ist.
func send(t *testing.T, m tea.Model, msg tea.Msg) (tea.Model, bool) {
	t.Helper()
	m, cmd := m.Update(msg)
	quit := false
	var run func(tea.Cmd)
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch r := cmd().(type) {
		case nil:
		case tea.QuitMsg:
			quit = true
		case tea.BatchMsg:
			for _, c := range r {
				run(c)
			}
		default:
			var next tea.Cmd
			m, next = m.Update(r)
			run(next)
		}
	}
	run(cmd)
	return m, quit
}

func newTestModel() tea.Model {
	return newModel(&config.Config{WorkDir: "/tmp/start"})
}

func cursorOf(t *testing.T, m tea.Model) int {
	t.Helper()
	return m.(model).cursor
}

func inSubview(m tea.Model) bool { return m.(model).active != nil }

func TestMenuView(t *testing.T) {
	v := flat(newTestModel().View())
	for _, want := range []string{"checkout-cli", "Startordner: /tmp/start", "Nr. Menüpunkt", "1 Repo-Liste pflegen", "2 Auschecken / Aktualisieren", "3 Branches pflegen", "4 Repository entfernen", "5 Beenden"} {
		if !strings.Contains(v, want) {
			t.Errorf("View enthält %q nicht:\n%s", want, v)
		}
	}
	// Tastenleiste in Langform, linksbündig.
	for _, want := range []string{"↑↓/jk bewegen", "Enter öffnen", "1–5 direkt wählen", "q/Esc beenden"} {
		if !strings.Contains(v, want) {
			t.Errorf("Tastenleiste enthält %q nicht:\n%s", want, v)
		}
	}
}

func TestMenuViewFillsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}, {1, 1}} {
		w, h := size[0], size[1]
		var m tea.Model = newTestModel()
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		checkSize(t, m.View(), max(w, minWidth), max(h, minHeight))
	}
	// Ohne Größenmeldung gilt 80×24.
	checkSize(t, newTestModel().View(), 80, 24)

	// Der Auswahlbalken folgt dem Cursor, auch in einem kleinen Terminal.
	var m tea.Model = newTestModel()
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 40, Height: 8})
	for range 4 {
		m, _ = send(t, m, keyDown)
	}
	if v := flat(m.View()); !strings.Contains(v, "5 Beenden") {
		t.Errorf("gewählter Eintrag muss sichtbar sein:\n%s", v)
	}
}

func TestMenuViewWithoutConfig(t *testing.T) {
	v := newModel(nil).View()
	if strings.Contains(v, "Startordner") {
		t.Errorf("ohne Config kein Startordner erwartet:\n%s", v)
	}
}

func TestNavigation(t *testing.T) {
	last := len(menuItems) - 1
	tests := []struct {
		name string
		keys []tea.KeyMsg
		want int
	}{
		{"runter", []tea.KeyMsg{keyDown}, 1},
		{"j", []tea.KeyMsg{runes("j"), runes("j")}, 2},
		{"hoch am Anfang bleibt", []tea.KeyMsg{keyUp}, 0},
		{"k", []tea.KeyMsg{keyDown, keyDown, runes("k")}, 1},
		{"runter am Ende bleibt", []tea.KeyMsg{keyDown, keyDown, keyDown, keyDown, keyDown, keyDown}, last},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel()
			for _, k := range tt.keys {
				var quit bool
				m, quit = send(t, m, k)
				if quit {
					t.Fatal("Navigation darf nicht beenden")
				}
			}
			if got := cursorOf(t, m); got != tt.want {
				t.Errorf("Cursor = %d, erwartet %d", got, tt.want)
			}
			if inSubview(m) {
				t.Error("Navigation darf keine Unteransicht öffnen")
			}
		})
	}
}

func TestEnterOpensSubview(t *testing.T) {
	for i, title := range []string{"Repo-Liste pflegen", "Auschecken / Aktualisieren", "Branches pflegen", "Repository entfernen"} {
		m := newTestModel()
		for range i {
			m, _ = send(t, m, keyDown)
		}
		m, quit := send(t, m, keyEnter)
		if quit || !inSubview(m) {
			t.Fatalf("%s: Unteransicht erwartet (quit=%v)", title, quit)
		}
		v := m.View()
		wants := []string{title, "Noch nicht umgesetzt", "Esc: zurück"}
		if i == 0 { // echte Ansicht, siehe repolist_test.go
			wants = []string{title, "Angehakt: 0 von 0", "Esc: zurück"}
		}
		if i == 1 { // echte Ansicht, siehe checkout_test.go
			wants = []string{title, "Die Repo-Liste ist leer", "Esc: zurück"}
		}
		if i == 2 { // echte Ansicht, siehe branches_test.go
			wants = []string{title, "Kein Repo der Repo-Liste ist ausgecheckt", "Esc zurück"}
		}
		if i == 3 { // echte Ansicht, siehe remove_test.go
			wants = []string{title, "Die Repo-Liste ist leer", "Esc: zurück"}
		}
		for _, want := range wants {
			if !strings.Contains(v, want) {
				t.Errorf("%s: View enthält %q nicht:\n%s", title, want, v)
			}
		}
	}
}

func TestEnterOnBeendenQuits(t *testing.T) {
	m := newTestModel()
	for range 4 {
		m, _ = send(t, m, keyDown)
	}
	if _, quit := send(t, m, keyEnter); !quit {
		t.Fatal("Enter auf Beenden soll beenden")
	}
}

func TestDirectSelection(t *testing.T) {
	for i, title := range []string{"Repo-Liste pflegen", "Auschecken / Aktualisieren", "Branches pflegen", "Repository entfernen"} {
		m, quit := send(t, newTestModel(), runes(string(rune('1'+i))))
		if quit || !inSubview(m) {
			t.Fatalf("Ziffer %d: Unteransicht erwartet", i+1)
		}
		if !strings.Contains(m.View(), title) {
			t.Errorf("Ziffer %d: View soll %q zeigen:\n%s", i+1, title, m.View())
		}
	}
	if _, quit := send(t, newTestModel(), runes("5")); !quit {
		t.Error("Ziffer 5 soll beenden")
	}
	for _, d := range []string{"0", "6", "9"} {
		m, quit := send(t, newTestModel(), runes(d))
		if quit || inSubview(m) || cursorOf(t, m) != 0 {
			t.Errorf("Ziffer %s ohne Eintrag soll ignoriert werden", d)
		}
	}
}

func TestBackToMenuFromEverySubview(t *testing.T) {
	for i := range menuItems[:len(menuItems)-1] {
		m, _ := send(t, newTestModel(), runes(string(rune('1'+i))))
		if !inSubview(m) {
			t.Fatalf("Eintrag %d: Unteransicht erwartet", i+1)
		}
		m, quit := send(t, m, keyEsc)
		if quit {
			t.Errorf("Eintrag %d: Esc in Unteransicht darf nicht beenden", i+1)
		}
		if inSubview(m) {
			t.Errorf("Eintrag %d: Esc soll ins Menü zurückführen", i+1)
		}
		if got := cursorOf(t, m); got != i {
			t.Errorf("Eintrag %d: Auswahl nach Zurück = %d, erwartet %d", i+1, got, i)
		}
		if !strings.Contains(flat(m.View()), "1 Repo-Liste pflegen") {
			t.Errorf("Eintrag %d: Menü erwartet:\n%s", i+1, m.View())
		}
	}
}

func TestQuitFromMenu(t *testing.T) {
	for _, k := range []tea.KeyMsg{runes("q"), keyEsc, keyCtrlC} {
		if _, quit := send(t, newTestModel(), k); !quit {
			t.Errorf("%q im Menü soll beenden", k.String())
		}
	}
}

func TestSubviewKeys(t *testing.T) {
	m, _ := send(t, newTestModel(), runes("1"))

	// q beendet in Unteransichten nicht (später Filtereingaben).
	for _, k := range []tea.KeyMsg{runes("q"), runes("j"), runes("2"), keyDown, keyEnter} {
		var quit bool
		m, quit = send(t, m, k)
		if quit {
			t.Fatalf("%q in Unteransicht darf nicht beenden", k.String())
		}
		if !inSubview(m) {
			t.Fatalf("%q in Unteransicht darf nicht zurück ins Menü führen", k.String())
		}
	}
	if got := cursorOf(t, m); got != 0 {
		t.Errorf("Menüauswahl darf sich in Unteransicht nicht ändern, ist %d", got)
	}

	// Ctrl+C beendet immer.
	if _, quit := send(t, m, keyCtrlC); !quit {
		t.Error("Ctrl+C in Unteransicht soll beenden")
	}
}

// sizeView merkt sich die zuletzt empfangene Fenstergröße.
type sizeView struct{ got *tea.WindowSizeMsg }

func (sizeView) Init() tea.Cmd { return nil }
func (v sizeView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if s, ok := msg.(tea.WindowSizeMsg); ok {
		*v.got = s
	}
	return v, nil
}
func (sizeView) View() string { return "" }

func TestWindowSizeReachesSubview(t *testing.T) {
	orig := menuItems
	defer func() { menuItems = orig }()
	var got tea.WindowSizeMsg
	menuItems = []menuItem{{"Test", func(*config.Config, viewID) tea.Model { return sizeView{&got} }}}

	m, _ := send(t, newTestModel(), tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = send(t, m, runes("1"))
	if got.Width != 80 || got.Height != 24 {
		t.Errorf("Größe bei Öffnen = %+v, erwartet 80x24", got)
	}
	send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	if got.Width != 100 {
		t.Errorf("Größenänderung kam nicht an: %+v", got)
	}
}

func TestWorkDirIsEscapedInView(t *testing.T) {
	dir := "/tmp/\x1b[31mrot\n\x1b]0;titel\a\r\t\u0085\x7f\xff\u202e"
	v := newModel(&config.Config{WorkDir: dir}).View()
	for _, r := range v {
		if r == '\x1b' || r == '\a' || r == '\r' || r == '\t' || r == '\u0085' || r == '\x7f' || r == '\u202e' || r == utf8.RuneError {
			t.Fatalf("View enthält unmaskiertes Zeichen %q:\n%q", r, v)
		}
	}
	// Die einzigen Zeilenumbrüche stammen vom Layout, nicht vom Pfad.
	if got, want := strings.Count(v, "\n"), strings.Count(newModel(&config.Config{WorkDir: "/tmp/x"}).View(), "\n"); got != want {
		t.Errorf("Zeilenumbrüche = %d, erwartet %d:\n%q", got, want, v)
	}
	if !strings.Contains(v, `\x1b[31mrot\n\x1b]0;titel\a\r\t\u0085\x7f\xff\u202e`) {
		t.Errorf("maskierter Pfad fehlt:\n%q", v)
	}
}

func TestSafeText(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"feature/ünï-コード 1", "feature/ünï-コード 1"},
		{"a\x1bb", `a\x1bb`},
		{"a\nb\r\tc", `a\nb\r\tc`},
		{"\x00\x7f", `\x00\x7f`},
		{"\u0080\u009b", `\u0080\u009b`},
		{"a\xffb\xc3", `a\xffb\xc3`},
		{"a\u2028b\u200bc", `a\u2028b\u200bc`},
	}
	for _, tt := range tests {
		if got := safeText(tt.in); got != tt.want {
			t.Errorf("safeText(%q) = %q, erwartet %q", tt.in, got, tt.want)
		}
	}
}

// recView meldet empfangene Nachrichten und löst auf "a" ein Ergebnis aus.
type recView struct {
	id  viewID
	got *[]tea.Msg
}

type resultMsg string

func (recView) Init() tea.Cmd { return nil }
func (v recView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	*v.got = append(*v.got, msg)
	return v, nil
}
func (recView) View() string { return "" }

func withRecView(t *testing.T) (*[]tea.Msg, *[]viewID) {
	t.Helper()
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	var got []tea.Msg
	var ids []viewID
	menuItems = []menuItem{{"Test", func(_ *config.Config, id viewID) tea.Model {
		ids = append(ids, id)
		return recView{id, &got}
	}}}
	return &got, &ids
}

func TestStaleViewMsgIsDropped(t *testing.T) {
	got, ids := withRecView(t)

	m, _ := send(t, newTestModel(), runes("1"))
	m, _ = send(t, m, BackMsg{ID: (*ids)[0]})
	m, _ = send(t, m, runes("1"))
	if len(*ids) != 2 || (*ids)[0] == (*ids)[1] {
		t.Fatalf("IDs müssen je Öffnen eindeutig sein: %v", *ids)
	}
	*got = nil

	// Verspätetes Ergebnis der alten Instanz.
	m, _ = send(t, m, viewMsg{id: (*ids)[0], msg: resultMsg("alt")})
	if len(*got) != 0 {
		t.Fatalf("Nachricht der alten Instanz erreichte die neue: %v", *got)
	}
	// Ergebnis der aktiven Instanz kommt ausgepackt an.
	m, _ = send(t, m, viewMsg{id: (*ids)[1], msg: resultMsg("neu")})
	if len(*got) != 1 || (*got)[0] != resultMsg("neu") {
		t.Fatalf("erwartet ausgepacktes Ergebnis der aktiven Instanz, bekam %v", *got)
	}
	// Ungekapselte Nachrichten (außer globalen) erreichen die Ansicht nicht.
	*got = nil
	m, _ = send(t, m, resultMsg("lose"))
	if len(*got) != 0 {
		t.Fatalf("ungekapselte Nachricht erreichte die Ansicht: %v", *got)
	}
	// Globale Nachrichten gehen durch.
	m, _ = send(t, m, runes("x"))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 1, Height: 1})
	if len(*got) != 2 {
		t.Fatalf("globale Nachrichten sollten ankommen: %v", *got)
	}
	if !inSubview(m) {
		t.Fatal("Ansicht sollte noch aktiv sein")
	}
}

func TestStaleBackMsgDoesNotCloseNewView(t *testing.T) {
	_, ids := withRecView(t)

	m, _ := send(t, newTestModel(), runes("1"))
	m, _ = send(t, m, BackMsg{ID: (*ids)[0]})
	if inSubview(m) {
		t.Fatal("BackMsg der aktiven Instanz soll schließen")
	}
	m, _ = send(t, m, runes("1"))

	for _, msg := range []tea.Msg{
		BackMsg{ID: (*ids)[0]},
		viewMsg{id: (*ids)[0], msg: BackMsg{ID: (*ids)[0]}},
		BackMsg{},
	} {
		m, _ = send(t, m, msg)
		if !inSubview(m) {
			t.Fatalf("%#v schloss die neue Instanz", msg)
		}
	}
	// Auch im Menü hat ein altes BackMsg keine Wirkung.
	m, _ = send(t, m, BackMsg{ID: (*ids)[1]})
	m, _ = send(t, m, BackMsg{ID: (*ids)[1]})
	if inSubview(m) {
		t.Fatal("BackMsg der aktiven Instanz soll schließen")
	}
}

func TestWrapCmd(t *testing.T) {
	if wrapCmd(1, nil) != nil {
		t.Error("nil-Befehl muss nil bleiben")
	}
	msg := func() tea.Msg { return resultMsg("x") }
	if got := wrapCmd(7, msg)(); got != (viewMsg{id: 7, msg: resultMsg("x")}) {
		t.Errorf("Ergebnis nicht gekapselt: %#v", got)
	}
	if _, ok := wrapCmd(7, tea.Quit)().(tea.QuitMsg); !ok {
		t.Error("QuitMsg soll ungekapselt bleiben")
	}
	if got := wrapCmd(7, backCmd(7))(); got != (BackMsg{ID: 7}) {
		t.Errorf("BackMsg soll ungekapselt bleiben: %#v", got)
	}
	batch, ok := wrapCmd(7, tea.Batch(msg, msg))().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("Batch soll Batch bleiben: %#v", batch)
	}
	for _, c := range batch {
		if got := c(); got != (viewMsg{id: 7, msg: resultMsg("x")}) {
			t.Errorf("Teilbefehl nicht gekapselt: %#v", got)
		}
	}
}

// closeView zählt Close-Aufrufe.
type closeView struct{ closed *int }

func (closeView) Init() tea.Cmd                         { return nil }
func (c closeView) Update(tea.Msg) (tea.Model, tea.Cmd) { return c, nil }
func (closeView) View() string                          { return "" }
func (c closeView) Close()                              { *c.closed++ }

func TestCloseIsCalledOnBackAndCtrlC(t *testing.T) {
	orig := menuItems
	defer func() { menuItems = orig }()
	var closed int
	var ids []viewID
	menuItems = []menuItem{{"x", func(_ *config.Config, id viewID) tea.Model { ids = append(ids, id); return closeView{&closed} }}}

	m, _ := send(t, newTestModel(), runes("1"))
	// Ein BackMsg mit falscher ID schließt nicht und ruft Close nicht auf.
	m, _ = send(t, m, BackMsg{ID: ids[0] + 100})
	if closed != 0 || !inSubview(m) {
		t.Fatalf("falsche ID: closed = %d", closed)
	}
	m, _ = send(t, m, BackMsg{ID: ids[0]})
	if closed != 1 || inSubview(m) {
		t.Fatalf("Zurück: closed = %d", closed)
	}
	// Ctrl+C im Menü ruft nichts auf, in der Ansicht schon.
	if _, quit := send(t, m, keyCtrlC); !quit || closed != 1 {
		t.Fatalf("Ctrl+C im Menü: closed = %d", closed)
	}
	m, _ = send(t, m, runes("1"))
	if _, quit := send(t, m, keyCtrlC); !quit || closed != 2 {
		t.Fatalf("Ctrl+C in der Ansicht: closed = %d", closed)
	}
}
