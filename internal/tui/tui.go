// Package tui enthält die interaktive Terminal-Oberfläche.
package tui

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
)

// waiter ist die optionale Schnittstelle einer Ansicht, deren begonnene Arbeit
// nach Close noch sauber enden muss. Wait liefert Hinweise für den Nutzer.
type waiter interface{ Wait() []string }

// Run startet die TUI und blockiert, bis sie beendet wird. Beendet der Nutzer
// das Programm bei laufender Arbeit (Ctrl+C), wartet Run, bis begonnene
// Schritte beendet sind: Sonst blieben z. B. gestashte Änderungen liegen.
func Run(cfg *config.Config) error {
	m, err := tea.NewProgram(newModel(cfg), tea.WithAltScreen()).Run()
	if last, ok := m.(model); ok {
		last.closeActive()
		if w, ok := last.active.(waiter); ok {
			for _, note := range w.Wait() {
				fmt.Fprintln(os.Stderr, note)
			}
		}
	}
	return err
}
