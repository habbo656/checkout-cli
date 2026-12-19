package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// placeholder ist eine Unteransicht ohne Funktion, bis die echte Ansicht
// umgesetzt ist.
type placeholder struct {
	title string
	id    viewID
}

func newPlaceholder(title string, id viewID) placeholder {
	return placeholder{title: title, id: id}
}

func (p placeholder) Init() tea.Cmd { return nil }

func (p placeholder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && key.String() == "esc" {
		return p, backCmd(p.id)
	}
	return p, nil
}

func (p placeholder) View() string {
	return titleStyle.Render(p.title) + "\n\nNoch nicht umgesetzt.\n\n" +
		hintStyle.Render("Esc: zurück") + "\n"
}
