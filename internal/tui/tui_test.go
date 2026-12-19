package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestQuitKeys(t *testing.T) {
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("q")},
		{Type: tea.KeyCtrlC},
		{Type: tea.KeyEsc},
	} {
		_, cmd := model{}.Update(key)
		if cmd == nil {
			t.Fatalf("%q: erwartet Quit-Befehl, bekam nil", key.String())
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatalf("%q: erwartet tea.QuitMsg", key.String())
		}
	}
}
