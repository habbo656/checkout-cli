// Package tui enthält die interaktive Terminal-Oberfläche.
package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var titleStyle = lipgloss.NewStyle().Bold(true)

type model struct{}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "q", "ctrl+c", "esc":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m model) View() string {
	return titleStyle.Render("checkout-cli") + "\n\nq: Beenden\n"
}

// Run startet die TUI und blockiert, bis sie beendet wird.
func Run() error {
	_, err := tea.NewProgram(model{}).Run()
	return err
}
