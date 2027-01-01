package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// checkSize checks that the view takes up exactly w × h cells.
func checkSize(t *testing.T, view string, w, h int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != h {
		t.Errorf("%d lines, want %d:\n%s", len(lines), h, view)
	}
	for i, l := range lines {
		if got := lipgloss.Width(l); got != w {
			t.Errorf("line %d is %d cells wide, want %d: %q", i+1, got, w, l)
		}
	}
}

// checkSizes checks the view like checkSize at w × h and also at all widths
// from 0 to 30 in low and normal terminals. Afterwards w × h applies again.
func checkSizes(t *testing.T, m tea.Model, w, h int) {
	t.Helper()
	for sw := 0; sw <= 30; sw++ {
		for _, sh := range []int{0, 1, minHeight, 12, 24} {
			m = resize(t, m, sw, sh)
			checkSize(t, m.View(), max(sw, minWidth), max(sh, minHeight))
		}
	}
	checkSize(t, resize(t, m, w, h).View(), w, h)
}

func TestLayoutRenderFillsTerminal(t *testing.T) {
	keys := []keyHint{{"Enter", "open"}, {"Esc", "back"}}
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]
		view := newLayout(w, h).render("Title", []string{"one", "two"}, keys)
		checkSize(t, view, w, h)
		lines := strings.Split(view, "\n")
		if !strings.HasPrefix(lines[0], "╔") || !strings.Contains(lines[0], " Title ") {
			t.Errorf("expected a frame with a title: %q", lines[0])
		}
		if !strings.HasPrefix(lines[h-2], "╚") {
			t.Errorf("expected the bottom border: %q", lines[h-2])
		}
		if !strings.Contains(lines[h-1], "Enter open") || !strings.Contains(lines[h-1], "Esc back") {
			t.Errorf("expected the key bar: %q", lines[h-1])
		}
	}
}

func TestLayoutRenderCutsLongLinesAndBody(t *testing.T) {
	l := newLayout(40, 10)
	body := []string{strings.Repeat("x", 100)}
	for i := 0; i < 20; i++ {
		body = append(body, fmt.Sprint("line ", i))
	}
	checkSize(t, l.render("T", body, []keyHint{{"Esc", strings.Repeat("y", 100)}}), 40, 10)
}

func TestLayoutMinimumSize(t *testing.T) {
	checkSize(t, newLayout(1, 1).render("T", nil, nil), minWidth, minHeight)
}

func sampleTable() tableSpec {
	return tableSpec{
		cols: []string{"Select", "Branch", "Note"},
		rows: []tableRow{
			{cells: []string{"[ ]", "short", ""}},
			{cells: []string{"[-]", "a-long-branch-name", "protected"}, dim: true},
		},
		cursor: 1,
	}
}

// runeCols returns the columns (in cells) in which r occurs in s.
func runeCols(s string, r rune) []int {
	var cols []int
	w := 0
	for _, c := range s {
		if c == r {
			cols = append(cols, w)
		}
		w += lipgloss.Width(string(c))
	}
	return cols
}

func TestLayoutTableJoinsFrame(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}} {
		w, h := size[0], size[1]
		l := newLayout(w, h)
		footer := []string{l.text(mcBase, "Status"), l.text(mcDim, "Note")}
		view := l.renderTable("Title", sampleTable(), footer, []keyHint{{"Esc", "back"}})
		checkSize(t, view, w, h)
		lines := strings.Split(view, "\n")

		// The separators are at the same position in every table row as the
		// joints in the frame and in the separator lines.
		seps := runeCols(lines[1], '│')
		if len(seps) != 2 {
			t.Fatalf("expected two separators in the header row: %q", lines[1])
		}
		for i, c := range []struct {
			line int
			r    rune
		}{{0, '╤'}, {2, '┼'}} {
			if got := runeCols(lines[c.line], c.r); fmt.Sprint(got) != fmt.Sprint(seps) {
				t.Errorf("line %d (%c): joints at %v, want %v (%d)", c.line, c.r, got, seps, i)
			}
		}
		rows := l.tableRows(len(footer))
		for i := 1; i < 3+rows; i++ {
			if i == 2 {
				continue
			}
			if got := runeCols(lines[i], '│'); fmt.Sprint(got) != fmt.Sprint(seps) {
				t.Errorf("line %d: separators at %v, want %v", i, got, seps)
			}
		}
		if !strings.HasPrefix(lines[2], "╟") || !strings.HasSuffix(lines[2], "╢") {
			t.Errorf("expected a separator line with ╟ … ╢ below the header row: %q", lines[2])
		}
		// Separator between the table and the status area.
		sep := lines[3+rows]
		if !strings.HasPrefix(sep, "╟") || !strings.HasSuffix(sep, "╢") || fmt.Sprint(runeCols(sep, '┴')) != fmt.Sprint(seps) {
			t.Errorf("expected a separator with ╟ ┴ ╢: %q", sep)
		}
		if !strings.Contains(lines[4+rows], "Status") || !strings.Contains(lines[5+rows], "Note") || !strings.HasPrefix(lines[6+rows], "╚") {
			t.Errorf("expected the status area and the bottom border:\n%s", view)
		}
	}
}

func TestLayoutTableWithoutFooterJoinsBottom(t *testing.T) {
	l := newLayout(80, 24)
	view := l.renderTable("T", sampleTable(), nil, nil)
	checkSize(t, view, 80, 24)
	lines := strings.Split(view, "\n")
	seps := runeCols(lines[1], '│')
	if got := runeCols(lines[22], '╧'); fmt.Sprint(got) != fmt.Sprint(seps) {
		t.Errorf("╧ at %v, want %v: %q", got, seps, lines[22])
	}
	if l.tableRows(0) != 19 || l.tableRows(4) != 14 {
		t.Errorf("tableRows = %d/%d, want 19/14", l.tableRows(0), l.tableRows(4))
	}
}

func TestLayoutTableSelectionKeepsSeparators(t *testing.T) {
	orig := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(orig)

	l := newLayout(80, 24)
	spec := sampleTable()
	for _, cursor := range []int{0, 1} {
		spec.cursor = cursor
		line := strings.Split(l.renderTable("T", spec, nil, nil), "\n")[3+cursor]
		// The separator is styled as part of the bar (black on cyan), not in
		// the frame colour.
		if got := strings.Count(line, "\x1b[30;46m│"); got != 2 {
			t.Errorf("cursor %d: expected two separators in the bar, got %d: %q", cursor, got, line)
		}
	}
}

func TestLayoutTableShrinksWideColumns(t *testing.T) {
	l := newLayout(40, 10)
	spec := tableSpec{cols: []string{"A", "B"}, rows: []tableRow{{cells: []string{strings.Repeat("a", 60), strings.Repeat("b", 60)}}}}
	checkSize(t, l.renderTable("T", spec, []string{"x"}, nil), 40, 10)
}

func TestLayoutTableScrolls(t *testing.T) {
	var rows []tableRow
	for i := 0; i < 30; i++ {
		rows = append(rows, tableRow{cells: []string{fmt.Sprint("r", i)}})
	}
	l := newLayout(80, 24)
	n := l.tableRows(0)
	view := l.renderTable("T", tableSpec{cols: []string{"X"}, rows: rows, cursor: 5, offset: 5}, nil, nil)
	if !strings.Contains(view, "r5") || !strings.Contains(view, fmt.Sprint("r", 5+n-1)) {
		t.Errorf("expected r5 to r%d:\n%s", 5+n-1, view)
	}
	if strings.Contains(view, "r4 ") || strings.Contains(view, fmt.Sprint("r", 5+n, " ")) {
		t.Errorf("expected only the visible part:\n%s", view)
	}
}

func TestLayoutTableSmallTerminalKeepsSize(t *testing.T) {
	l := newLayout(1, 1)
	footer := []string{"a", "b", "c", "d"}
	checkSize(t, l.renderTable("T", sampleTable(), footer, []keyHint{{"Esc", "back"}}), minWidth, minHeight)
}

// Even in very narrow terminals the table keeps its size and all columns; the
// separators still join the frame.
func TestLayoutTableFitsNarrowTerminals(t *testing.T) {
	cols := []string{"Select", "Repo", "Provider", "Note"}
	rows := []tableRow{
		{cells: []string{"[x]", "group/some-long-repo-name", "gitlab", "archived, fork"}},
		{cells: []string{"[ ]", "漢字漢字漢字", "漢字漢字", "漢字漢字"}},
		{cells: []string{"", "a", "", ""}},
	}
	for n := 1; n <= len(cols); n++ {
		spec := tableSpec{cols: cols[:n]}
		for _, r := range rows {
			spec.rows = append(spec.rows, tableRow{cells: r.cells[:n]})
		}
		for w := 0; w <= 30; w++ {
			for _, footer := range [][]string{nil, {"Status"}} {
				view := newLayout(w, 24).renderTable("Title", spec, footer, []keyHint{{"Esc", "back"}})
				checkSize(t, view, max(w, minWidth), 24)
				lines := strings.Split(view, "\n")
				seps := runeCols(lines[2], '┼')
				if len(seps) != n-1 {
					t.Errorf("%d columns, width %d: expected %d separators: %q", n, w, n-1, lines[2])
				}
				for _, i := range []int{1, 3, 4, 5} {
					if got := runeCols(lines[i], '│'); fmt.Sprint(got) != fmt.Sprint(seps) {
						t.Errorf("%d columns, width %d, line %d: separators at %v, want %v", n, w, i, got, seps)
					}
				}
			}
		}
	}
}

func TestLayoutKeyBarIsLeftAligned(t *testing.T) {
	l := newLayout(80, 24)
	keys := []keyHint{{"1", "Delete"}, {"2", "Cancel"}, {"Esc", "Cancel"}}
	bar := l.keyBar(keys)
	if got := lipgloss.Width(bar); got != 80 {
		t.Errorf("width %d, want 80", got)
	}
	if want := " 1 Delete  2 Cancel  Esc Cancel "; !strings.HasPrefix(bar, want) {
		t.Errorf("expected the fields packed together from the left: %q", bar)
	}
	if got := lipgloss.Width(l.keyBar(nil)); got != 80 {
		t.Errorf("empty bar: width %d, want 80", got)
	}
	// Bars that are too long are cut off.
	if got := lipgloss.Width(newLayout(20, 24).keyBar(keys)); got != 20 {
		t.Errorf("narrow bar: width %d, want 20", got)
	}
}

// The key bars of the view "Manage branches" fit completely into 80 columns
// (nothing cut off).
func TestBranchesKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"repos": keysRepos, "load": keysLoad, "list": keysList, "prompt": keysAsk, "result": keysResult, "back": keysBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q is missing in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

func TestLayoutTextLinesWraps(t *testing.T) {
	l := newLayout(40, 24)
	lines := l.textLines(mcBase, "! "+strings.Repeat("long ", 20))
	if len(lines) < 3 {
		t.Fatalf("expected a line wrap: %q", lines)
	}
	for _, s := range lines {
		if got := lipgloss.Width(s); got != l.inner() {
			t.Errorf("line %q is %d cells wide, want %d", s, got, l.inner())
		}
	}
	if got := l.textLines(mcBase, ""); len(got) != 1 {
		t.Errorf("empty text: expected one line, got %d", len(got))
	}
}
