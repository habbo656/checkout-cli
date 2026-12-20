package tui

import (
	"fmt"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"checkout-cli/internal/config"
	"checkout-cli/internal/provider"
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true)
	selectedStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	hintStyle     = lipgloss.NewStyle().Faint(true)
)

// Vertrag für Unteransichten:
//
// Jede Unteransicht ist ein eigenes tea.Model in einer eigenen Datei. Das Menü
// vergibt bei jedem Öffnen eine eindeutige Instanz-ID (viewID, nie
// wiederverwendet, auch nicht beim erneuten Öffnen derselben Ansicht) und
// reicht sie an den Konstruktor der Ansicht. Damit verspätete Ergebnisse einer
// geschlossenen Ansicht nie in einer neuen landen, gilt:
//
//   - Globale Nachrichten (tea.KeyMsg, tea.WindowSizeMsg) gehen unverändert an
//     die aktive Ansicht. Ctrl+C behandelt das Menü selbst und beendet immer.
//   - Alles, was eine Ansicht selbst auslöst (Ergebnisse von Goroutinen, git-
//     und HTTP-Aufrufen, Ticks, Cursor-Blinken ...), muss mit der ID der
//     Ansicht gekapselt sein: Ein Befehl wird mit wrapCmd(id, cmd) umhüllt,
//     sein Ergebnis kommt als viewMsg{id, msg} an. tea.Batch darf umhüllt
//     werden (jeder Teilbefehl wird gekapselt), tea.Sequence nicht; dort
//     jeden Schritt einzeln umhüllen.
//   - Das Menü verwirft jede viewMsg, deren ID nicht zur aktiven Instanz
//     passt, und stellt der aktiven Ansicht nur die ausgepackte Nachricht zu.
//     Nicht gekapselte Nachrichten außer den globalen erreichen die Ansicht
//     nicht.
//   - Zurück ins Menü geht mit backCmd(id). Auch BackMsg trägt die ID und wird
//     verworfen, wenn sie nicht zur aktiven Instanz passt.
//
// Abbruch laufender Arbeit (context.Context, Prozesse beenden) ist Aufgabe der
// jeweiligen Ansicht. Das Menü verwirft nur die Ergebnisse, es stoppt keine
// Goroutinen. Eine Ansicht mit laufender Arbeit implementiert dafür `Close()`
// (Interface closer): Das Menü ruft es auf, wenn die Ansicht per BackMsg
// verlassen wird und bevor Ctrl+C das Programm beendet. Close muss mehrfach
// aufrufbar sein. Die Ansicht darf nichts außerhalb von wrapCmd zurückmelden.
//
// viewID identifiziert eine geöffnete Instanz einer Unteransicht. 0 bedeutet
// "keine Ansicht".
type viewID int

// closer ist die optionale Schnittstelle einer Ansicht, die beim Verlassen
// oder Beenden aufräumen muss (z. B. einen Context abbrechen).
type closer interface{ Close() }

// closeActive ruft Close der aktiven Ansicht auf, falls sie es hat.
func (m model) closeActive() {
	if c, ok := m.active.(closer); ok {
		c.Close()
	}
}

// viewMsg kapselt eine Nachricht, die von der Ansicht mit der ID id stammt.
type viewMsg struct {
	id  viewID
	msg tea.Msg
}

// BackMsg meldet dem Hauptmenü, dass die Ansicht mit der ID ID verlassen
// werden soll. Passt die ID nicht zur aktiven Ansicht, wird sie verworfen.
type BackMsg struct{ ID viewID }

// backCmd liefert den Befehl, mit dem die Ansicht id ins Menü zurückkehrt.
func backCmd(id viewID) tea.Cmd {
	return func() tea.Msg { return BackMsg{ID: id} }
}

// wrapCmd umhüllt cmd so, dass sein Ergebnis als viewMsg{id, ...} ankommt.
// Ein nil-Befehl bleibt nil. Ergebnisse vom Typ tea.QuitMsg und BackMsg bleiben
// ungekapselt (sie gelten dem Programm bzw. tragen schon eine ID), und ein
// tea.BatchMsg wird Teilbefehl für Teilbefehl umhüllt, damit Bubble Tea ihn
// weiter parallel ausführt.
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

// menuItem ist ein Eintrag im Hauptmenü. open erzeugt die zugehörige
// Unteransicht mit der ihr zugeteilten ID; ist open nil, beendet der Eintrag
// das Programm.
type menuItem struct {
	label string
	open  func(cfg *config.Config, id viewID) tea.Model
}

// menuItems ist die Reihenfolge der Einträge; die Position bestimmt auch die
// Zifferntaste (1-basiert).
var menuItems = []menuItem{
	{"Repo-Liste pflegen", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newRepoListView(cfg, id, provider.FromConfig(cfg))
	}},
	{"Auschecken / Aktualisieren", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newCheckoutView(cfg, id)
	}},
	{"Branches pflegen", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newBranchesView(cfg, id)
	}},
	{"Repository entfernen", func(cfg *config.Config, id viewID) tea.Model {
		if cfg == nil {
			cfg = &config.Config{}
		}
		return newRemoveView(cfg, id)
	}},
	{"Beenden", nil},
}

type model struct {
	cfg    *config.Config
	cursor int
	// active ist die geöffnete Unteransicht, nil im Hauptmenü; activeID ihre
	// Instanz-ID. lastID ist die zuletzt vergebene ID.
	active   tea.Model
	activeID viewID
	lastID   viewID
	// size ist die zuletzt gemeldete Fenstergröße, für neu geöffnete Ansichten.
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

// forward stellt msg der aktiven Ansicht zu (falls es eine gibt).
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

// choose öffnet die Unteransicht des Eintrags i bzw. beendet das Programm.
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
		footer = []string{l.text(mcDim, "Startordner: "+safeText(m.cfg.WorkDir))}
	}
	rows := make([]tableRow, len(menuItems))
	for i, item := range menuItems {
		rows[i] = tableRow{cells: []string{strconv.Itoa(i + 1), item.label}}
	}
	// Bei sehr kleinen Terminals bleibt der Cursor sichtbar.
	offset := max(m.cursor-l.tableRows(len(footer))+1, 0)
	keys := []keyHint{
		{"↑↓/jk", "bewegen"},
		{"Enter", "öffnen"},
		{fmt.Sprintf("1–%d", len(menuItems)), "direkt wählen"},
		{"q/Esc", "beenden"},
	}
	return l.renderTable("checkout-cli", tableSpec{[]string{"Nr.", "Menüpunkt"}, rows, m.cursor, offset}, footer, keys)
}
