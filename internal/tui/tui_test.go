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

// send sends msg to the model and runs the returned command (recursively
// through batches); results go back into the model, so that BackMsg and the
// like arrive there. The result is the new model and whether tea.QuitMsg
// occurred.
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
	for _, want := range []string{"checkout-cli", "Start directory: /tmp/start", "No. Menu item", "1 Manage repo list", "2 Check out / update", "3 Manage branches", "4 Remove repository", "5 Quit"} {
		if !strings.Contains(v, want) {
			t.Errorf("view does not contain %q:\n%s", want, v)
		}
	}
	// Key bar in its long form, left-aligned.
	for _, want := range []string{"↑↓/jk move", "Enter open", "1–5 choose directly", "q/Esc quit"} {
		if !strings.Contains(v, want) {
			t.Errorf("key bar does not contain %q:\n%s", want, v)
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
	// Without a reported size, 80×24 applies.
	checkSize(t, newTestModel().View(), 80, 24)
	checkSizes(t, newTestModel(), 80, 24)

	// The selection bar follows the cursor, even in a small terminal.
	var m tea.Model = newTestModel()
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 40, Height: 8})
	for range 4 {
		m, _ = send(t, m, keyDown)
	}
	if v := flat(m.View()); !strings.Contains(v, "5 Quit") {
		t.Errorf("the selected item must be visible:\n%s", v)
	}
}

func TestMenuViewWithoutConfig(t *testing.T) {
	v := newModel(nil).View()
	if strings.Contains(v, "Start directory") {
		t.Errorf("without a config, expected no start directory:\n%s", v)
	}
}

func TestNavigation(t *testing.T) {
	last := len(menuItems) - 1
	tests := []struct {
		name string
		keys []tea.KeyMsg
		want int
	}{
		{"down", []tea.KeyMsg{keyDown}, 1},
		{"j", []tea.KeyMsg{runes("j"), runes("j")}, 2},
		{"up at the start stays", []tea.KeyMsg{keyUp}, 0},
		{"k", []tea.KeyMsg{keyDown, keyDown, runes("k")}, 1},
		{"down at the end stays", []tea.KeyMsg{keyDown, keyDown, keyDown, keyDown, keyDown, keyDown}, last},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel()
			for _, k := range tt.keys {
				var quit bool
				m, quit = send(t, m, k)
				if quit {
					t.Fatal("navigation must not quit")
				}
			}
			if got := cursorOf(t, m); got != tt.want {
				t.Errorf("cursor = %d, want %d", got, tt.want)
			}
			if inSubview(m) {
				t.Error("navigation must not open a subview")
			}
		})
	}
}

func TestEnterOpensSubview(t *testing.T) {
	for i, title := range []string{"Manage repo list", "Check out / update", "Manage branches", "Remove repository"} {
		m := newTestModel()
		for range i {
			m, _ = send(t, m, keyDown)
		}
		m, quit := send(t, m, keyEnter)
		if quit || !inSubview(m) {
			t.Fatalf("%s: expected a subview (quit=%v)", title, quit)
		}
		v := m.View()
		wants := []string{title, "Not implemented yet", "Esc: back"}
		if i == 0 { // real view, see repolist_test.go
			wants = []string{title, "Checked: 0 of 0", "Esc back"}
		}
		if i == 1 { // real view, see checkout_test.go
			wants = []string{title, "The repo list is empty", "Esc back"}
		}
		if i == 2 { // real view, see branches_test.go
			wants = []string{title, "No repo in the repo list is checked out", "Esc back"}
		}
		if i == 3 { // real view, see remove_test.go
			wants = []string{title, "The repo list is empty", "Esc back"}
		}
		for _, want := range wants {
			if !strings.Contains(v, want) {
				t.Errorf("%s: view does not contain %q:\n%s", title, want, v)
			}
		}
	}
}

func TestEnterOnQuitQuits(t *testing.T) {
	m := newTestModel()
	for range 4 {
		m, _ = send(t, m, keyDown)
	}
	if _, quit := send(t, m, keyEnter); !quit {
		t.Fatal("Enter on Quit should quit")
	}
}

func TestDirectSelection(t *testing.T) {
	for i, title := range []string{"Manage repo list", "Check out / update", "Manage branches", "Remove repository"} {
		m, quit := send(t, newTestModel(), runes(string(rune('1'+i))))
		if quit || !inSubview(m) {
			t.Fatalf("digit %d: expected a subview", i+1)
		}
		if !strings.Contains(m.View(), title) {
			t.Errorf("digit %d: the view should show %q:\n%s", i+1, title, m.View())
		}
	}
	if _, quit := send(t, newTestModel(), runes("5")); !quit {
		t.Error("digit 5 should quit")
	}
	for _, d := range []string{"0", "6", "9"} {
		m, quit := send(t, newTestModel(), runes(d))
		if quit || inSubview(m) || cursorOf(t, m) != 0 {
			t.Errorf("digit %s without an item should be ignored", d)
		}
	}
}

func TestBackToMenuFromEverySubview(t *testing.T) {
	for i := range menuItems[:len(menuItems)-1] {
		m, _ := send(t, newTestModel(), runes(string(rune('1'+i))))
		if !inSubview(m) {
			t.Fatalf("item %d: expected a subview", i+1)
		}
		m, quit := send(t, m, keyEsc)
		if quit {
			t.Errorf("item %d: Esc in a subview must not quit", i+1)
		}
		if inSubview(m) {
			t.Errorf("item %d: Esc should lead back to the menu", i+1)
		}
		if got := cursorOf(t, m); got != i {
			t.Errorf("item %d: selection after going back = %d, want %d", i+1, got, i)
		}
		if !strings.Contains(flat(m.View()), "1 Manage repo list") {
			t.Errorf("item %d: expected the menu:\n%s", i+1, m.View())
		}
	}
}

func TestQuitFromMenu(t *testing.T) {
	for _, k := range []tea.KeyMsg{runes("q"), keyEsc, keyCtrlC} {
		if _, quit := send(t, newTestModel(), k); !quit {
			t.Errorf("%q in the menu should quit", k.String())
		}
	}
}

func TestSubviewKeys(t *testing.T) {
	m, _ := send(t, newTestModel(), runes("1"))

	// q does not quit in subviews (filter input later).
	for _, k := range []tea.KeyMsg{runes("q"), runes("j"), runes("2"), keyDown, keyEnter} {
		var quit bool
		m, quit = send(t, m, k)
		if quit {
			t.Fatalf("%q in a subview must not quit", k.String())
		}
		if !inSubview(m) {
			t.Fatalf("%q in a subview must not lead back to the menu", k.String())
		}
	}
	if got := cursorOf(t, m); got != 0 {
		t.Errorf("the menu selection must not change in a subview, is %d", got)
	}

	// Ctrl+C always quits.
	if _, quit := send(t, m, keyCtrlC); !quit {
		t.Error("Ctrl+C in a subview should quit")
	}
}

// sizeView remembers the window size received last.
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
		t.Errorf("size when opening = %+v, want 80x24", got)
	}
	send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	if got.Width != 100 {
		t.Errorf("the size change did not arrive: %+v", got)
	}
}

func TestWorkDirIsEscapedInView(t *testing.T) {
	dir := "/tmp/\x1b[31mred\n\x1b]0;title\a\r\t\u0085\x7f\xff\u202e"
	v := newModel(&config.Config{WorkDir: dir}).View()
	for _, r := range v {
		if r == '\x1b' || r == '\a' || r == '\r' || r == '\t' || r == '\u0085' || r == '\x7f' || r == '\u202e' || r == utf8.RuneError {
			t.Fatalf("view contains unescaped character %q:\n%q", r, v)
		}
	}
	// The only line breaks come from the layout, not from the path.
	if got, want := strings.Count(v, "\n"), strings.Count(newModel(&config.Config{WorkDir: "/tmp/x"}).View(), "\n"); got != want {
		t.Errorf("line breaks = %d, want %d:\n%q", got, want, v)
	}
	if !strings.Contains(v, `\x1b[31mred\n\x1b]0;title\a\r\t\u0085\x7f\xff\u202e`) {
		t.Errorf("escaped path is missing:\n%q", v)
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
			t.Errorf("safeText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// recView reports received messages and triggers a result on "a".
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
		t.Fatalf("IDs must be unique per opening: %v", *ids)
	}
	*got = nil

	// Late result of the old instance.
	m, _ = send(t, m, viewMsg{id: (*ids)[0], msg: resultMsg("old")})
	if len(*got) != 0 {
		t.Fatalf("a message of the old instance reached the new one: %v", *got)
	}
	// The result of the active instance arrives unwrapped.
	m, _ = send(t, m, viewMsg{id: (*ids)[1], msg: resultMsg("new")})
	if len(*got) != 1 || (*got)[0] != resultMsg("new") {
		t.Fatalf("want the unwrapped result of the active instance, got %v", *got)
	}
	// Messages that are not wrapped (except global ones) do not reach the view.
	*got = nil
	m, _ = send(t, m, resultMsg("loose"))
	if len(*got) != 0 {
		t.Fatalf("a message that is not wrapped reached the view: %v", *got)
	}
	// Global messages pass through.
	m, _ = send(t, m, runes("x"))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 1, Height: 1})
	if len(*got) != 2 {
		t.Fatalf("global messages should arrive: %v", *got)
	}
	if !inSubview(m) {
		t.Fatal("the view should still be active")
	}
}

func TestStaleBackMsgDoesNotCloseNewView(t *testing.T) {
	_, ids := withRecView(t)

	m, _ := send(t, newTestModel(), runes("1"))
	m, _ = send(t, m, BackMsg{ID: (*ids)[0]})
	if inSubview(m) {
		t.Fatal("BackMsg of the active instance should close it")
	}
	m, _ = send(t, m, runes("1"))

	for _, msg := range []tea.Msg{
		BackMsg{ID: (*ids)[0]},
		viewMsg{id: (*ids)[0], msg: BackMsg{ID: (*ids)[0]}},
		BackMsg{},
	} {
		m, _ = send(t, m, msg)
		if !inSubview(m) {
			t.Fatalf("%#v closed the new instance", msg)
		}
	}
	// An old BackMsg has no effect in the menu either.
	m, _ = send(t, m, BackMsg{ID: (*ids)[1]})
	m, _ = send(t, m, BackMsg{ID: (*ids)[1]})
	if inSubview(m) {
		t.Fatal("BackMsg of the active instance should close it")
	}
}

func TestWrapCmd(t *testing.T) {
	if wrapCmd(1, nil) != nil {
		t.Error("a nil command must stay nil")
	}
	msg := func() tea.Msg { return resultMsg("x") }
	if got := wrapCmd(7, msg)(); got != (viewMsg{id: 7, msg: resultMsg("x")}) {
		t.Errorf("result not wrapped: %#v", got)
	}
	if _, ok := wrapCmd(7, tea.Quit)().(tea.QuitMsg); !ok {
		t.Error("QuitMsg should stay unwrapped")
	}
	if got := wrapCmd(7, backCmd(7))(); got != (BackMsg{ID: 7}) {
		t.Errorf("BackMsg should stay unwrapped: %#v", got)
	}
	batch, ok := wrapCmd(7, tea.Batch(msg, msg))().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("a batch should stay a batch: %#v", batch)
	}
	for _, c := range batch {
		if got := c(); got != (viewMsg{id: 7, msg: resultMsg("x")}) {
			t.Errorf("part of the batch not wrapped: %#v", got)
		}
	}
}

// closeView counts calls to Close.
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
	// A BackMsg with a wrong ID does not close the view and does not call
	// Close.
	m, _ = send(t, m, BackMsg{ID: ids[0] + 100})
	if closed != 0 || !inSubview(m) {
		t.Fatalf("wrong ID: closed = %d", closed)
	}
	m, _ = send(t, m, BackMsg{ID: ids[0]})
	if closed != 1 || inSubview(m) {
		t.Fatalf("back: closed = %d", closed)
	}
	// Ctrl+C in the menu calls nothing, in the view it does.
	if _, quit := send(t, m, keyCtrlC); !quit || closed != 1 {
		t.Fatalf("Ctrl+C in the menu: closed = %d", closed)
	}
	m, _ = send(t, m, runes("1"))
	if _, quit := send(t, m, keyCtrlC); !quit || closed != 2 {
		t.Fatalf("Ctrl+C in the view: closed = %d", closed)
	}
}
