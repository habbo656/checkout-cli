package tui

import (
	"strings"

	"checkout-cli/internal/config"
)

// Building blocks that the views share.

// blockedScreen is the screen of a view that cannot work because
// config.LoadRepos failed with err.
func (l layout) blockedScreen(title string, err error) string {
	body := []string{"", l.text(mcErr, "The repo list cannot be read:")}
	for _, s := range strings.Split(err.Error(), "\n") {
		body = append(body, l.textLines(mcBase, "  "+safeText(s))...)
	}
	body = append(body, "", l.text(mcDim, "Fix the config file and open this view again."))
	return l.render(title, body, keysBack)
}

// scrollOffset moves offset, the first visible row of a list, just far enough
// that the row cursor is among the height visible rows. It is never negative.
func scrollOffset(cursor, offset, height int) int {
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+height {
		offset = cursor - height + 1
	}
	return max(offset, 0)
}

// providerLabels maps the name of a provider to its label.
type providerLabels map[string]string

// configLabels returns the labels of the providers in cfg.
func configLabels(cfg *config.Config) providerLabels {
	labels := providerLabels{}
	for i, p := range cfg.Providers {
		labels[p.Name] = p.Label(i + 1)
	}
	return labels
}

// of returns the label of the provider name, also if there is no such provider
// (any more).
func (p providerLabels) of(name string) string {
	if label, ok := p[name]; ok {
		return label
	}
	return "(unknown provider)"
}
