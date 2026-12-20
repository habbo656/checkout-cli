// Package tui enthält die interaktive Terminal-Oberfläche.
package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
)

// Run startet die TUI und blockiert, bis sie beendet wird.
func Run(cfg *config.Config) error {
	_, err := tea.NewProgram(newModel(cfg), tea.WithAltScreen()).Run()
	return err
}
