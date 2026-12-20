package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// checkSize prüft, dass die Ansicht genau w × h Zellen belegt.
func checkSize(t *testing.T, view string, w, h int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) != h {
		t.Errorf("%d Zeilen, erwartet %d:\n%s", len(lines), h, view)
	}
	for i, l := range lines {
		if got := lipgloss.Width(l); got != w {
			t.Errorf("Zeile %d ist %d Zellen breit, erwartet %d: %q", i+1, got, w, l)
		}
	}
}

func TestLayoutRenderFillsTerminal(t *testing.T) {
	keys := []keyHint{{"Enter", "öffnen"}, {"Esc", "zurück"}}
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]
		view := newLayout(w, h).render("Titel", []string{"eins", "zwei"}, keys)
		checkSize(t, view, w, h)
		lines := strings.Split(view, "\n")
		if !strings.HasPrefix(lines[0], "╔") || !strings.Contains(lines[0], " Titel ") {
			t.Errorf("Rahmen mit Titel erwartet: %q", lines[0])
		}
		if !strings.HasPrefix(lines[h-2], "╚") {
			t.Errorf("unterer Rand erwartet: %q", lines[h-2])
		}
		if !strings.Contains(lines[h-1], "Enter öffnen") || !strings.Contains(lines[h-1], "Esc zurück") {
			t.Errorf("Tastenleiste erwartet: %q", lines[h-1])
		}
	}
}

func TestLayoutRenderCutsLongLinesAndBody(t *testing.T) {
	l := newLayout(40, 10)
	body := []string{strings.Repeat("x", 100)}
	for i := 0; i < 20; i++ {
		body = append(body, fmt.Sprint("Zeile ", i))
	}
	checkSize(t, l.render("T", body, []keyHint{{"Esc", strings.Repeat("y", 100)}}), 40, 10)
}

func TestLayoutMinimumSize(t *testing.T) {
	checkSize(t, newLayout(1, 1).render("T", nil, nil), minWidth, minHeight)
}

func sampleTable() tableSpec {
	return tableSpec{
		cols: []string{"Auswahl", "Branch", "Hinweis"},
		rows: []tableRow{
			{cells: []string{"[ ]", "kurz", ""}},
			{cells: []string{"[-]", "ein-langer-branch-name", "gesperrt"}, dim: true},
		},
		cursor: 1,
	}
}

// runeCols liefert die Spalten (in Zellen), in denen r in s steht.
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
		footer := []string{l.text(mcBase, "Status"), l.text(mcDim, "Hinweis")}
		view := l.renderTable("Titel", sampleTable(), footer, []keyHint{{"Esc", "zurück"}})
		checkSize(t, view, w, h)
		lines := strings.Split(view, "\n")

		// Die Trenner stehen in jeder Tabellenzeile an derselben Stelle wie die
		// Anschlüsse im Rahmen und in den Trennlinien.
		seps := runeCols(lines[1], '│')
		if len(seps) != 2 {
			t.Fatalf("zwei Trenner in der Kopfzeile erwartet: %q", lines[1])
		}
		for i, c := range []struct {
			line int
			r    rune
		}{{0, '╤'}, {2, '┼'}} {
			if got := runeCols(lines[c.line], c.r); fmt.Sprint(got) != fmt.Sprint(seps) {
				t.Errorf("Zeile %d (%c): Anschlüsse bei %v, erwartet %v (%d)", c.line, c.r, got, seps, i)
			}
		}
		rows := l.tableRows(len(footer))
		for i := 1; i < 3+rows; i++ {
			if i == 2 {
				continue
			}
			if got := runeCols(lines[i], '│'); fmt.Sprint(got) != fmt.Sprint(seps) {
				t.Errorf("Zeile %d: Trenner bei %v, erwartet %v", i, got, seps)
			}
		}
		if !strings.HasPrefix(lines[2], "╟") || !strings.HasSuffix(lines[2], "╢") {
			t.Errorf("Trennlinie unter der Kopfzeile mit ╟ … ╢ erwartet: %q", lines[2])
		}
		// Trenner zwischen Tabelle und Statusbereich.
		sep := lines[3+rows]
		if !strings.HasPrefix(sep, "╟") || !strings.HasSuffix(sep, "╢") || fmt.Sprint(runeCols(sep, '┴')) != fmt.Sprint(seps) {
			t.Errorf("Trenner mit ╟ ┴ ╢ erwartet: %q", sep)
		}
		if !strings.Contains(lines[4+rows], "Status") || !strings.Contains(lines[5+rows], "Hinweis") || !strings.HasPrefix(lines[6+rows], "╚") {
			t.Errorf("Statusbereich und unterer Rand erwartet:\n%s", view)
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
		t.Errorf("╧ bei %v, erwartet %v: %q", got, seps, lines[22])
	}
	if l.tableRows(0) != 19 || l.tableRows(4) != 14 {
		t.Errorf("tableRows = %d/%d, erwartet 19/14", l.tableRows(0), l.tableRows(4))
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
		// Der Trenner ist im Balken (schwarz auf cyan) gestylt, nicht in der Rahmenfarbe.
		if got := strings.Count(line, "\x1b[30;46m│"); got != 2 {
			t.Errorf("Cursor %d: zwei Trenner im Balken erwartet, %d: %q", cursor, got, line)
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
		t.Errorf("r5 bis r%d erwartet:\n%s", 5+n-1, view)
	}
	if strings.Contains(view, "r4 ") || strings.Contains(view, fmt.Sprint("r", 5+n, " ")) {
		t.Errorf("nur der Ausschnitt erwartet:\n%s", view)
	}
}

func TestLayoutTableSmallTerminalKeepsSize(t *testing.T) {
	l := newLayout(1, 1)
	footer := []string{"a", "b", "c", "d"}
	checkSize(t, l.renderTable("T", sampleTable(), footer, []keyHint{{"Esc", "zurück"}}), minWidth, minHeight)
}

func TestLayoutKeyBarIsLeftAligned(t *testing.T) {
	l := newLayout(80, 24)
	keys := []keyHint{{"1", "Löschen"}, {"2", "Abbrechen"}, {"Esc", "Abbrechen"}}
	bar := l.keyBar(keys)
	if got := lipgloss.Width(bar); got != 80 {
		t.Errorf("Breite %d, erwartet 80", got)
	}
	if want := " 1 Löschen  2 Abbrechen  Esc Abbrechen "; !strings.HasPrefix(bar, want) {
		t.Errorf("Felder kompakt von links erwartet: %q", bar)
	}
	if got := lipgloss.Width(l.keyBar(nil)); got != 80 {
		t.Errorf("leere Leiste: Breite %d, erwartet 80", got)
	}
	// Zu lange Leisten werden abgeschnitten.
	if got := lipgloss.Width(newLayout(20, 24).keyBar(keys)); got != 20 {
		t.Errorf("schmale Leiste: Breite %d, erwartet 20", got)
	}
}

// Die Tastenleisten der Ansicht „Branches pflegen“ passen bei 80 Spalten
// vollständig (nichts abgeschnitten).
func TestBranchesKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"Repos": keysRepos, "Laden": keysLoad, "Liste": keysList, "Nachfrage": keysAsk, "Ergebnis": keysResult, "Zurück": keysBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q fehlt in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

func TestLayoutTextLinesWraps(t *testing.T) {
	l := newLayout(40, 24)
	lines := l.textLines(mcBase, "! "+strings.Repeat("lang ", 20))
	if len(lines) < 3 {
		t.Fatalf("Umbruch erwartet: %q", lines)
	}
	for _, s := range lines {
		if got := lipgloss.Width(s); got != l.inner() {
			t.Errorf("Zeile %q ist %d Zellen breit, erwartet %d", s, got, l.inner())
		}
	}
	if got := l.textLines(mcBase, ""); len(got) != 1 {
		t.Errorf("leerer Text: eine Zeile erwartet, %d", len(got))
	}
}
