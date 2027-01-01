// Package tui contains the interactive terminal interface.
package tui

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
)

// waiter is the optional interface of a view whose work that has begun must
// still end cleanly after Close. Wait returns notes for the user.
type waiter interface{ Wait() []string }

// Run starts the TUI and blocks until it ends. If the user quits the program
// while work is in progress (Ctrl+C), Run waits until steps that have begun are
// finished: otherwise stashed changes or a half-deleted directory, for example,
// would be left behind.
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
