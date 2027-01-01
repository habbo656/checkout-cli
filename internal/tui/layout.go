package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Shared layout building blocks in the style of Midnight Commander: frame with
// a title, table with a header row, selection bar, key bar at the bottom, blue
// colour scheme. The building blocks fill the whole terminal (width × height)
// and adapt to the current size on every call.
//
// All texts that go in here are plain text (no ANSI) and have gone through
// safeText before. Each line is styled in one piece, so that the blue
// background is never interrupted by a colour reset.

var (
	mcBase  = lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Background(lipgloss.Color("4"))
	mcFrame = mcBase.Foreground(lipgloss.Color("15"))
	mcTitle = mcBase.Foreground(lipgloss.Color("11")).Bold(true) // title and table header
	mcDim   = mcBase.Foreground(lipgloss.Color("6"))             // secondary text, disabled rows
	mcWarn  = mcBase.Foreground(lipgloss.Color("11"))            // prompts
	mcErr   = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("1"))
	mcBar   = lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(lipgloss.Color("6"))             // selection bar
	mcKey   = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("0")).Bold(true) // key in the key bar
	mcLabel = mcBar                                                                                           // label in the key bar
)

// Minimum size, so that the building blocks do not have to work out what fits
// into nothing.
const (
	minWidth  = 20
	minHeight = 8
)

// layout is a screen of the size w × h. The frame takes up all lines except the
// last one, which holds the key bar.
type layout struct{ w, h int }

func newLayout(w, h int) layout {
	return layout{max(w, minWidth), max(h, minHeight)}
}

// inner is the width inside the frame.
func (l layout) inner() int { return l.w - 2 }

// bodyHeight is the number of lines inside the frame.
func (l layout) bodyHeight() int { return l.h - 3 }

// keyHint is an entry of the key bar.
type keyHint struct{ key, label string }

// tableRow is a row of a table; dim shows it dimmed (disabled).
type tableRow struct {
	cells []string
	dim   bool
}

// fitPlain shortens s to w cells (with "…") and pads it with spaces.
func fitPlain(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", w-lipgloss.Width(s))
}

// fit shortens the already styled line s to w cells and pads it with st.
func fit(st lipgloss.Style, s string, w int) string {
	s = ansi.Truncate(s, w, "")
	if pad := w - lipgloss.Width(s); pad > 0 {
		s += st.Render(strings.Repeat(" ", pad))
	}
	return s
}

// text is a line of text in the width of the frame (with a margin of one
// character).
func (l layout) text(st lipgloss.Style, s string) string {
	return st.Render(fitPlain(" "+s, l.inner()))
}

// textLines wraps s to the width of the frame and returns one line of text
// (like text) per wrapped line.
func (l layout) textLines(st lipgloss.Style, s string) []string {
	var out []string
	for _, line := range strings.Split(ansi.Wrap(s, l.inner()-1, ""), "\n") {
		out = append(out, l.text(st, line))
	}
	return out
}

// tableSpec describes a table: column headers, all rows, the row under the
// cursor (selection bar) and the first visible row.
type tableSpec struct {
	cols           []string
	rows           []tableRow
	cursor, offset int
}

// maxFooter is the largest number of lines below the table; any more are cut
// off, so that at least three table rows remain.
func (l layout) maxFooter() int { return max(l.h-9, 0) }

// tableRows is the number of table rows that fit on the screen with footer
// lines below the table. Always subtracted are the top and bottom of the frame,
// the header row, the separator line and the key bar (and, if footer > 0, the
// separator below the table).
func (l layout) tableRows(footer int) int {
	footer = min(footer, l.maxFooter())
	if footer == 0 {
		return l.h - 5
	}
	return l.h - 6 - footer
}

// columns calculates the column widths and the positions of the column
// separators (index inside the frame). The widths depend on all rows (not only
// the visible ones), so that the columns stay in place when scrolling; if the
// table does not fit, the widest columns are shortened, if need be down to one
// character; this way up to four columns fit at minWidth. The last column gets
// the rest of the width.
func (l layout) columns(t tableSpec) (widths, seps []int) {
	n := len(t.cols)
	widths = make([]int, n)
	for i, c := range t.cols {
		widths[i] = lipgloss.Width(c)
	}
	for _, r := range t.rows {
		for i, c := range r.cells {
			widths[i] = max(widths[i], lipgloss.Width(c))
		}
	}
	// One character of margin on the left and right of each column, one
	// separator between the columns.
	avail := l.inner() - 3*n + 1
	for {
		sum, widest := 0, 0
		for i, w := range widths {
			sum += w
			if w >= widths[widest] {
				widest = i
			}
		}
		if sum <= avail || widths[widest] <= 1 {
			break
		}
		widths[widest]--
	}
	used := 0
	for _, w := range widths[:n-1] {
		used += w
	}
	widths[n-1] = max(avail-used, 1)
	pos := 0
	for _, w := range widths[:n-1] {
		pos += w + 2
		seps = append(seps, pos)
		pos++
	}
	return widths, seps
}

// rowLine builds a table row from the cells. The separator is styled with
// sepSt, so that it stays visible in the selection bar.
func rowLine(st, sepSt lipgloss.Style, cells []string, widths []int) string {
	var b strings.Builder
	for i, w := range widths {
		if i > 0 {
			b.WriteString(sepSt.Render("│"))
		}
		c := ""
		if i < len(cells) {
			c = cells[i]
		}
		b.WriteString(st.Render(" " + fitPlain(c, w) + " "))
	}
	return b.String()
}

// hline is a horizontal line of the frame: left, fill characters with cross at
// the positions seps, right. A title is placed in the middle of the line.
func (l layout) hline(left, fill, cross, right string, seps []int, title string) string {
	in := l.inner()
	cells := make([]string, in)
	for i := range cells {
		cells[i] = fill
	}
	for _, p := range seps {
		cells[p] = cross
	}
	if title == "" {
		return mcFrame.Render(left + strings.Join(cells, "") + right)
	}
	t := " " + ansi.Truncate(title, in-2, "…") + " "
	start := (in - lipgloss.Width(t)) / 2
	end := start + lipgloss.Width(t)
	return mcFrame.Render(left+strings.Join(cells[:start], "")) + mcTitle.Render(t) +
		mcFrame.Render(strings.Join(cells[end:], "")+right)
}

// wrap puts the line s between the vertical lines of the frame.
func (l layout) wrap(s string) string {
	return mcFrame.Render("║") + fit(mcBase, s, l.inner()) + mcFrame.Render("║")
}

// keyBar is the key bar on the last line, outside the frame: the fields are
// packed together from the left, the rest of the line is cyan. The key is
// bright on a dark background, the label on a cyan background.
func (l layout) keyBar(keys []keyHint) string {
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(mcKey.Render(" "+k.key) + mcLabel.Render(" "+k.label+" "))
	}
	return fit(mcLabel, b.String(), l.w)
}

// render builds a screen without a table: a frame with a title, the lines of
// body inside it (padded if there are too few, cut off if there are too many),
// and the key bar below. The result has exactly h lines and does not end with a
// line break.
func (l layout) render(title string, body []string, keys []keyHint) string {
	lines := []string{l.hline("╔", "═", "", "╗", nil, title)}
	for i := 0; i < l.bodyHeight(); i++ {
		s := ""
		if i < len(body) {
			s = body[i]
		}
		lines = append(lines, l.wrap(s))
	}
	lines = append(lines, l.hline("╚", "═", "", "╝", nil, ""), l.keyBar(keys))
	return strings.Join(lines, "\n")
}

// renderTable builds a screen with a table, as in Midnight Commander: the
// column separators join the frame at the top (╤) and bottom (╧), and the
// separator line below the header row crosses them (┼). With footer lines
// (status, prompt), a separator (┴) follows below the table, and the frame
// closes at the bottom without a joint. The row cursor is a bar across the
// whole width. The result has exactly h lines. tableRows gives the number of
// visible table rows.
func (l layout) renderTable(title string, t tableSpec, footer []string, keys []keyHint) string {
	widths, seps := l.columns(t)
	footer = footer[:min(len(footer), l.maxFooter())]

	lines := []string{
		l.hline("╔", "═", "╤", "╗", seps, title),
		l.wrap(rowLine(mcTitle, mcFrame, t.cols, widths)),
		l.hline("╟", "─", "┼", "╢", seps, ""),
	}
	for i := t.offset; len(lines) < 3+l.tableRows(len(footer)); i++ {
		switch {
		case i >= len(t.rows):
			lines = append(lines, l.wrap(rowLine(mcBase, mcFrame, nil, widths)))
		case i == t.cursor:
			lines = append(lines, l.wrap(rowLine(mcBar, mcBar, t.rows[i].cells, widths)))
		case t.rows[i].dim:
			lines = append(lines, l.wrap(rowLine(mcDim, mcFrame, t.rows[i].cells, widths)))
		default:
			lines = append(lines, l.wrap(rowLine(mcBase, mcFrame, t.rows[i].cells, widths)))
		}
	}
	if len(footer) > 0 {
		lines = append(lines, l.hline("╟", "─", "┴", "╢", seps, ""))
		for _, f := range footer {
			lines = append(lines, l.wrap(f))
		}
		lines = append(lines, l.hline("╚", "═", "", "╝", nil, ""))
	} else {
		lines = append(lines, l.hline("╚", "═", "╧", "╝", seps, ""))
	}
	lines = append(lines, l.keyBar(keys))
	return strings.Join(lines, "\n")
}
