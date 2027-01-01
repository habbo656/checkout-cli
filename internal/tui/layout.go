package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Gemeinsame Layout-Bausteine im Stil des Midnight Commander: Rahmen mit
// Titel, Tabelle mit Kopfzeile, Auswahlbalken, Tastenleiste unten, blaues
// Farbschema. Die Bausteine füllen das ganze Terminal (Breite × Höhe) und
// passen sich bei jedem Aufruf der aktuellen Größe an.
//
// Alle Texte, die hier hineingehen, sind schlichter Text (kein ANSI) und
// laufen vorher durch safeText. Jede Zeile wird in einem Stück gestylt, damit
// der blaue Hintergrund nie durch ein Zurücksetzen der Farben unterbrochen wird.

var (
	mcBase  = lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Background(lipgloss.Color("4"))
	mcFrame = mcBase.Foreground(lipgloss.Color("15"))
	mcTitle = mcBase.Foreground(lipgloss.Color("11")).Bold(true) // Titel und Tabellenkopf
	mcDim   = mcBase.Foreground(lipgloss.Color("6"))             // Nebensächliches, gesperrte Zeilen
	mcWarn  = mcBase.Foreground(lipgloss.Color("11"))            // Nachfragen
	mcErr   = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("1"))
	mcBar   = lipgloss.NewStyle().Foreground(lipgloss.Color("0")).Background(lipgloss.Color("6"))             // Auswahlbalken
	mcKey   = lipgloss.NewStyle().Foreground(lipgloss.Color("15")).Background(lipgloss.Color("0")).Bold(true) // Taste in der Tastenleiste
	mcLabel = mcBar                                                                                           // Beschriftung in der Tastenleiste
)

// Mindestgröße, damit die Bausteine nicht rechnen müssen, was in nichts passt.
const (
	minWidth  = 20
	minHeight = 8
)

// layout ist ein Bildschirm der Größe w × h. Der Rahmen belegt alle Zeilen bis
// auf die letzte, dort steht die Tastenleiste.
type layout struct{ w, h int }

func newLayout(w, h int) layout {
	return layout{max(w, minWidth), max(h, minHeight)}
}

// inner ist die Breite innerhalb des Rahmens.
func (l layout) inner() int { return l.w - 2 }

// bodyHeight ist die Zahl der Zeilen innerhalb des Rahmens.
func (l layout) bodyHeight() int { return l.h - 3 }

// keyHint ist ein Eintrag der Tastenleiste.
type keyHint struct{ key, label string }

// tableRow ist eine Zeile einer Tabelle; dim stellt sie blass dar (gesperrt).
type tableRow struct {
	cells []string
	dim   bool
}

// fitPlain kürzt s auf w Zellen (mit „…“) und füllt mit Leerzeichen auf.
func fitPlain(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", w-lipgloss.Width(s))
}

// fit kürzt die schon gestylte Zeile s auf w Zellen und füllt mit st auf.
func fit(st lipgloss.Style, s string, w int) string {
	s = ansi.Truncate(s, w, "")
	if pad := w - lipgloss.Width(s); pad > 0 {
		s += st.Render(strings.Repeat(" ", pad))
	}
	return s
}

// text ist eine Textzeile in der Breite des Rahmens (mit einem Zeichen Rand).
func (l layout) text(st lipgloss.Style, s string) string {
	return st.Render(fitPlain(" "+s, l.inner()))
}

// textLines bricht s auf die Breite des Rahmens um und liefert eine Textzeile
// (wie text) pro Umbruch.
func (l layout) textLines(st lipgloss.Style, s string) []string {
	var out []string
	for _, line := range strings.Split(ansi.Wrap(s, l.inner()-1, ""), "\n") {
		out = append(out, l.text(st, line))
	}
	return out
}

// tableSpec beschreibt eine Tabelle: Spaltenköpfe, alle Zeilen, die Zeile unter
// dem Cursor (Auswahlbalken) und die erste sichtbare Zeile.
type tableSpec struct {
	cols           []string
	rows           []tableRow
	cursor, offset int
}

// maxFooter ist die größte Zahl an Zeilen unter der Tabelle; mehr werden
// abgeschnitten, damit mindestens drei Tabellenzeilen bleiben.
func (l layout) maxFooter() int { return max(l.h-9, 0) }

// tableRows ist die Zahl der Tabellenzeilen, die bei footer Zeilen unter der
// Tabelle auf den Bildschirm passen. Fest abgezogen sind Rahmen oben und unten,
// Kopfzeile, Trennlinie und Tastenleiste (und bei footer > 0 der Trenner unter
// der Tabelle).
func (l layout) tableRows(footer int) int {
	footer = min(footer, l.maxFooter())
	if footer == 0 {
		return l.h - 5
	}
	return l.h - 6 - footer
}

// columns berechnet die Spaltenbreiten und die Lage der Spaltentrenner (Index
// innerhalb des Rahmens). Die Breiten richten sich nach allen Zeilen (nicht nur
// den sichtbaren), damit die Spalten beim Scrollen stehen bleiben; passt die
// Tabelle nicht, werden die breitesten Spalten gekürzt, notfalls bis auf ein
// Zeichen; so passen bei minWidth bis zu vier Spalten. Die letzte Spalte bekommt
// den Rest der Breite.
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
	// Pro Spalte ein Zeichen Rand links und rechts, zwischen den Spalten ein Trenner.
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

// rowLine setzt eine Tabellenzeile aus den Zellen zusammen. Der Trenner wird
// mit sepSt gestylt, damit er im Auswahlbalken sichtbar bleibt.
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

// hline ist eine waagerechte Linie des Rahmens: left, fill-Zeichen mit cross an
// den Stellen seps, right. Mit title wird er mittig in die Linie gesetzt.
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

// wrap setzt die Zeile s zwischen die senkrechten Rahmenlinien.
func (l layout) wrap(s string) string {
	return mcFrame.Render("║") + fit(mcBase, s, l.inner()) + mcFrame.Render("║")
}

// keyBar ist die Tastenleiste auf der letzten Zeile, außerhalb des Rahmens:
// Die Felder stehen kompakt von links aneinander, der Rest der Zeile ist
// cyanfarben. Die Taste steht hell auf dunklem Grund, die Beschriftung auf
// cyanfarbenem Grund.
func (l layout) keyBar(keys []keyHint) string {
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(mcKey.Render(" "+k.key) + mcLabel.Render(" "+k.label+" "))
	}
	return fit(mcLabel, b.String(), l.w)
}

// render setzt einen Bildschirm ohne Tabelle zusammen: Rahmen mit Titel, darin
// die Zeilen von body (zu kurze werden aufgefüllt, überzählige abgeschnitten),
// darunter die Tastenleiste. Das Ergebnis hat genau h Zeilen und endet nicht
// mit einem Zeilenumbruch.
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

// renderTable setzt einen Bildschirm mit Tabelle zusammen, wie im Midnight
// Commander: Die Spaltentrenner münden oben (╤) und unten (╧) in den Rahmen,
// die Trennlinie unter der Kopfzeile kreuzt sie (┼). Bei footer-Zeilen (Status,
// Nachfrage) folgt unter der Tabelle ein Trenner (┴), und der Rahmen schließt
// unten ohne Anschluss. Die Zeile cursor ist ein Balken über die ganze Breite.
// Das Ergebnis hat genau h Zeilen. tableRows nennt die Zahl der sichtbaren
// Tabellenzeilen.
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
