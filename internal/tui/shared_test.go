package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
)

// With a config path longer than the terminal is wide, the line number and the
// reason at the end of the error must still be visible.
func TestLongConfigErrorIsShownInFull(t *testing.T) {
	for title, open := range map[string]func(*checkoutFixture, *testing.T) tea.Model{
		"Manage repo list":   func(f *checkoutFixture, t *testing.T) tea.Model { return openRepoList(t, f.cfg) },
		"Check out / update": (*checkoutFixture).open,
		"Manage branches":    (*checkoutFixture).openBranches,
		"Remove repository":  (*checkoutFixture).openRemove,
	} {
		t.Run(title, func(t *testing.T) {
			f := newCheckoutFixture(t)
			f.cfg.WorkDir = filepath.Join(f.cfg.WorkDir, strings.Repeat("long-directory/", 6))
			path := filepath.Join(f.cfg.WorkDir, config.LocalFile)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("repos: 5\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			view := resize(t, open(f, t), 80, 24).View()
			checkSize(t, view, 80, 24)
			// Wrapping may break the text anywhere, so compare without spaces.
			squeeze := strings.NewReplacer(" ", "", "\n", "", "║", "").Replace
			for _, want := range []string{
				title,
				"The repo list cannot be read:",
				"config " + path + ": line 1: field repos does not have the expected type (expected a list)",
				"Fix the config file and open this view again.",
				"Esc back",
			} {
				if !strings.Contains(squeeze(view), squeeze(want)) {
					t.Errorf("%q is missing:\n%s", want, view)
				}
			}
		})
	}
}
