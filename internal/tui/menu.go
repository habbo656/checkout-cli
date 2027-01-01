package tui

import (
	"fmt"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
	"checkout-cli/internal/provider"
)

// Contract for subviews:
//
// Each subview is a tea.Model of its own in a file of its own. Every time the
// menu opens one, it assigns a unique instance ID (viewID, never reused, not
// even when the same view is opened again) and passes it to the view's
// constructor. So that late results of a closed view never end up in a new one,
// these rules apply:
//
//   - Global messages (tea.KeyMsg, tea.WindowSizeMsg) go to the active view
//     unchanged. The menu handles Ctrl+C itself and always quits.
//   - Everything a view triggers itself (results of goroutines, git and HTTP
//     calls, ticks, cursor blinking ...) must be wrapped with the view's ID: a
//     command is wrapped with wrapCmd(id, cmd), and its result arrives as
//     viewMsg{id, msg}. tea.Batch may be wrapped (each part is wrapped),
//     tea.Sequence may not; wrap each step on its own there.
//   - The menu drops every viewMsg whose ID does not match the active instance,
//     and delivers only the unwrapped message to the active view. Messages that
//     are not wrapped, except the global ones, do not reach the view.
//   - backCmd(id) leads back to the menu. BackMsg carries the ID too and is
//     dropped if it does not match the active instance.
//
// Stopping work in progress (context.Context, ending processes) is up to the
// view. The menu only drops the results, it does not stop any goroutines. A
// view with work in progress implements `Close()` for this (interface closer):
// the menu calls it when the view is left through BackMsg and before Ctrl+C
// ends the program. It must be possible to call Close more than once. The view
// must not report anything back outside of wrapCmd.
//
// viewID identifies an open instance of a subview. 0 means "no view".
type viewID int

// closer is the optional interface of a view that has to clean up when it is
// left or the program quits (e.g. cancel a context).
type closer interface{ Close() }

// closeActive calls Close on the active view if it has it.
func (m model) closeActive() {
	if c, ok := m.active.(closer); ok {
		c.Close()
	}
}

// viewMsg wraps a message that comes from the view with the ID id.
type viewMsg struct {
	id  viewID
	msg tea.Msg
}

// BackMsg tells the main menu that the view with the ID ID should be left. If
// the ID does not match the active view, the message is dropped.
type BackMsg struct{ ID viewID }

// backCmd returns the command with which the view id returns to the menu.
func backCmd(id viewID) tea.Cmd {
	return func() tea.Msg { return BackMsg{ID: id} }
}

// wrapCmd wraps cmd so that its result arrives as viewMsg{id, ...}. A nil
// command stays nil. Results of the types tea.QuitMsg and BackMsg stay
// unwrapped (they are meant for the program or already carry an ID), and a
// tea.BatchMsg is wrapped part by part, so that Bubble Tea still runs it in
// parallel.
func wrapCmd(id viewID, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		switch msg := cmd().(type) {
		case nil:
			return nil
		case tea.QuitMsg, BackMsg:
			return msg
		case tea.BatchMsg:
			wrapped := make(tea.BatchMsg, len(msg))
			for i, c := range msg {
				wrapped[i] = wrapCmd(id, c)
			}
			return wrapped
		default:
			return viewMsg{id: id, msg: msg}
		}
	}
}

// menuItem is an item in the main menu. open creates the matching subview with
// the ID assigned to it; if open is nil, the item quits the program.
type menuItem struct {
	label string
	open  func(cfg *config.Config, id viewID) tea.Model
}

// menuItems is the order of the items; the position also determines the number
// key (1-based).
var menuItems = []menuItem{
	{"Manage repo list", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newRepoListView(cfg, id, provider.FromConfig(cfg))
	}},
	{"Check out / update", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newCheckoutView(cfg, id)
	}},
	{"Manage branches", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newBranchesView(cfg, id)
	}},
	{"Remove repository", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newRemoveView(cfg, id)
	}},
	{"Quit", nil},
}

type model struct {
	cfg    *config.Config
	cursor int
	// active is the open subview, nil in the main menu; activeID is its
	// instance ID. lastID is the ID assigned last.
	active   tea.Model
	activeID viewID
	lastID   viewID
	// size is the window size reported last, for newly opened views.
	size *tea.WindowSizeMsg
}

func newModel(cfg *config.Config) model {
	return model{cfg: cfg}
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.size = &msg
		return m.forward(msg)
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.closeActive()
			return m, tea.Quit
		}
		if m.active != nil {
			return m.forward(msg)
		}
		return m.updateMenu(msg)
	case BackMsg:
		if m.active != nil && msg.ID == m.activeID {
			m.closeActive()
			m.active, m.activeID = nil, 0
		}
		return m, nil
	case viewMsg:
		if m.active == nil || msg.id != m.activeID {
			return m, nil
		}
		if back, ok := msg.msg.(BackMsg); ok {
			return m.Update(back)
		}
		return m.forward(msg.msg)
	}
	return m, nil
}

// forward delivers msg to the active view (if there is one).
func (m model) forward(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.active == nil {
		return m, nil
	}
	var cmd tea.Cmd
	m.active, cmd = m.active.Update(msg)
	return m, cmd
}

func (m model) updateMenu(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch s := key.String(); s {
	case "q", "esc":
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(menuItems)-1 {
			m.cursor++
		}
	case "enter":
		return m.choose(m.cursor)
	default:
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(menuItems) {
			m.cursor = n - 1
			return m.choose(m.cursor)
		}
	}
	return m, nil
}

// choose opens the subview of item i or quits the program.
func (m model) choose(i int) (tea.Model, tea.Cmd) {
	item := menuItems[i]
	if item.open == nil {
		return m, tea.Quit
	}
	m.lastID++
	m.activeID = m.lastID
	m.active = item.open(m.cfg, m.activeID)
	cmds := []tea.Cmd{m.active.Init()}
	if m.size != nil {
		var cmd tea.Cmd
		m.active, cmd = m.active.Update(*m.size)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

func (m model) View() string {
	if m.active != nil {
		return m.active.View()
	}

	w, h := 80, 24
	if m.size != nil {
		w, h = m.size.Width, m.size.Height
	}
	l := newLayout(w, h)

	var footer []string
	if m.cfg != nil && m.cfg.WorkDir != "" {
		footer = []string{l.text(mcDim, "Start directory: "+safeText(m.cfg.WorkDir))}
	}
	rows := make([]tableRow, len(menuItems))
	for i, item := range menuItems {
		rows[i] = tableRow{cells: []string{strconv.Itoa(i + 1), item.label}}
	}
	// On very small terminals the cursor stays visible.
	offset := max(m.cursor-l.tableRows(len(footer))+1, 0)
	keys := []keyHint{
		{"↑↓/jk", "move"},
		{"Enter", "open"},
		{fmt.Sprintf("1–%d", len(menuItems)), "choose directly"},
		{"q/Esc", "quit"},
	}
	return l.renderTable("checkout-cli", tableSpec{[]string{"No.", "Menu item"}, rows, m.cursor, offset}, footer, keys)
}
