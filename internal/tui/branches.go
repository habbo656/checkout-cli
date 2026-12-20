package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

// branchPhase ist der Schritt der Ansicht „Branches pflegen“.
type branchPhase int

const (
	phaseRepos    branchPhase = iota // Repo aus der Repo-Liste wählen
	phaseLoading                     // Branches des Repos werden geladen
	phaseBranches                    // Branches ankreuzen
	phaseConfirm                     // Nachfrage vor dem Löschen
	phaseDeleting                    // Löschen läuft
	phaseResult                      // Ergebnis pro Branch
)

// branchRepo ist ein ausgechecktes Repo der Repo-Liste.
type branchRepo struct {
	entry config.Repo
	label string // Bezeichnung des Providers

	counted  bool  // die Branch-Anzahl ist geladen (oder gescheitert)
	count    int   // lokale Branches ohne geschützte
	countErr error // die Anzahl ließ sich nicht ermitteln
}

// branchItem ist ein lokaler Branch. protect nennt den Grund, warum er
// gesperrt ist ("" = löschbar).
type branchItem struct {
	name    string
	protect string
	checked bool
}

// branchResult ist das Ergebnis des Löschens eines Branches.
type branchResult struct {
	name string
	err  error
}

// branchesLoadedMsg trägt die Branches von Repo idx. detached ist gesetzt,
// wenn das Repo auf keinem Branch steht.
type branchesLoadedMsg struct {
	idx      int
	items    []branchItem
	detached bool
	err      error
}

// branchCountMsg trägt die Zahl der löschbaren Branches von Repo idx. refresh
// ist gesetzt, wenn nur dieses Repo neu geladen wurde (nach dem Löschen).
type branchCountMsg struct {
	idx     int
	count   int
	err     error
	refresh bool
}

// branchesDeletedMsg meldet das Ende des Löschens.
type branchesDeletedMsg struct{ results []branchResult }

// branchesView ist die Ansicht „Branches pflegen“: Repo wählen, gemergte
// lokale Branches ankreuzen und mit `git branch -d` löschen.
type branchesView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	ctx    context.Context
	cancel context.CancelFunc

	blocked error // LoadRepos ist gescheitert: nur Esc
	repos   []branchRepo
	phase   branchPhase
	repo    int // gewähltes Repo (Index in repos)

	items    []branchItem   // Branches des gewählten Repos
	detached bool           // das Repo steht auf keinem Branch
	loadErr  error          // Branches ließen sich nicht laden
	results  []branchResult // Ergebnis des Löschens

	cursor     int
	offset     int
	repoCursor int // gemerkter Cursor der Repo-Auswahl

	width, height int
}

func newBranchesView(cfg *config.Config, id viewID) *branchesView {
	ctx, cancel := context.WithCancel(context.Background())
	v := &branchesView{id: id, cfg: cfg, git: git.New(), ctx: ctx, cancel: cancel, width: 80, height: 24}
	repos, err := config.LoadRepos(cfg.WorkDir)
	if err != nil {
		v.blocked = err
		return v
	}
	labels := map[string]string{}
	for i, p := range cfg.Providers {
		labels[p.Name] = p.Label(i + 1)
	}
	for _, r := range repos {
		// Ohne eigenes .git würde git ein Repo weiter oben finden.
		if _, err := os.Stat(filepath.Join(cfg.WorkDir, r.Dir, ".git")); err != nil {
			continue
		}
		label, ok := labels[r.Provider]
		if !ok {
			label = "(unbekannter Provider)"
		}
		v.repos = append(v.repos, branchRepo{entry: r, label: label})
	}
	return v
}

// Init lädt die Branch-Anzahlen der Repos nacheinander im Hintergrund.
func (v *branchesView) Init() tea.Cmd { return v.countCmd(0, false) }

// countCmd lädt die Branch-Anzahl von Repo idx; nil, wenn es keines mehr gibt.
// Mit refresh stößt das Ergebnis kein weiteres Repo an.
func (v *branchesView) countCmd(idx int, refresh bool) tea.Cmd {
	if v.blocked != nil || idx >= len(v.repos) {
		return nil
	}
	path, ctx, g := filepath.Join(v.cfg.WorkDir, v.repos[idx].entry.Dir), v.ctx, v.git
	return wrapCmd(v.id, func() tea.Msg {
		loaded := loadBranches(ctx, g, idx, path)
		msg := branchCountMsg{idx: idx, err: loaded.err, refresh: refresh}
		for _, it := range loaded.items {
			if it.protect == "" {
				msg.count++
			}
		}
		return msg
	})
}

// Close bricht laufende Arbeit ab. Das Menü ruft es beim Verlassen der Ansicht
// und vor dem Beenden auf.
func (v *branchesView) Close() { v.cancel() }

func (v *branchesView) leave() (tea.Model, tea.Cmd) { return v, backCmd(v.id) }

func (v *branchesView) path() string {
	return filepath.Join(v.cfg.WorkDir, v.repos[v.repo].entry.Dir)
}

func (v *branchesView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.scroll()
	case branchCountMsg:
		r := &v.repos[msg.idx]
		r.counted, r.count, r.countErr = true, msg.count, msg.err
		if msg.refresh {
			return v, nil
		}
		return v, v.countCmd(msg.idx+1, false)
	case branchesLoadedMsg:
		// Ergebnis eines Repos, das der Nutzer inzwischen verlassen hat.
		if v.phase != phaseLoading || msg.idx != v.repo {
			return v, nil
		}
		v.items, v.detached, v.loadErr = msg.items, msg.detached, msg.err
		v.phase = phaseBranches
	case branchesDeletedMsg:
		v.results = msg.results
		v.phase = phaseResult
		v.cursor, v.offset = 0, 0
		// Nur das Repo, in dem gelöscht wurde, bekommt eine neue Anzahl.
		return v, v.countCmd(v.repo, true)
	case tea.KeyMsg:
		return v.key(msg.String())
	}
	return v, nil
}

func (v *branchesView) key(s string) (tea.Model, tea.Cmd) {
	if v.blocked != nil {
		if s == "esc" {
			return v.leave()
		}
		return v, nil
	}
	switch v.phase {
	case phaseRepos:
		return v.keyRepos(s)
	case phaseLoading:
		if s == "esc" {
			v.toRepos()
		}
	case phaseBranches:
		return v.keyBranches(s)
	case phaseConfirm:
		switch s {
		case "esc", "2":
			v.phase = phaseBranches
		case "1":
			return v, v.deleteChecked()
		}
	case phaseResult:
		switch s {
		case "esc":
			v.toRepos()
		default:
			v.move(s, len(v.results))
		}
	}
	return v, nil
}

// move bewegt den Cursor in einer Liste mit n Zeilen.
func (v *branchesView) move(s string, n int) {
	switch s {
	case "up", "k":
		if v.cursor > 0 {
			v.cursor--
		}
	case "down", "j":
		if v.cursor < n-1 {
			v.cursor++
		}
	}
	v.scroll()
}

// toRepos kehrt zur Repo-Auswahl zurück.
func (v *branchesView) toRepos() {
	v.phase = phaseRepos
	v.items, v.results, v.loadErr = nil, nil, nil
	v.cursor, v.offset = v.repoCursor, 0
	v.scroll()
}

func (v *branchesView) keyRepos(s string) (tea.Model, tea.Cmd) {
	switch s {
	case "esc":
		return v.leave()
	case "enter":
		if len(v.repos) == 0 {
			return v, nil
		}
		v.repo, v.repoCursor = v.cursor, v.cursor
		v.phase = phaseLoading
		v.cursor, v.offset = 0, 0
		idx, path, ctx, g := v.repo, v.path(), v.ctx, v.git
		return v, wrapCmd(v.id, func() tea.Msg { return loadBranches(ctx, g, idx, path) })
	default:
		v.move(s, len(v.repos))
	}
	return v, nil
}

func (v *branchesView) keyBranches(s string) (tea.Model, tea.Cmd) {
	switch s {
	case "esc":
		v.toRepos()
	case " ":
		if v.cursor < len(v.items) && v.items[v.cursor].protect == "" {
			v.items[v.cursor].checked = !v.items[v.cursor].checked
		}
	case "enter":
		if v.checked() > 0 {
			v.phase = phaseConfirm
		}
	default:
		v.move(s, len(v.items))
	}
	return v, nil
}

// checked ist die Zahl der angekreuzten Branches.
func (v *branchesView) checked() int {
	n := 0
	for _, it := range v.items {
		if it.checked {
			n++
		}
	}
	return n
}

// deleteChecked löscht die angekreuzten Branches nacheinander mit
// `git branch -d`; ein Fehler stoppt die übrigen nicht.
func (v *branchesView) deleteChecked() tea.Cmd {
	v.phase = phaseDeleting
	var names []string
	for _, it := range v.items {
		if it.checked && it.protect == "" {
			names = append(names, it.name)
		}
	}
	path, ctx, g := v.path(), v.ctx, v.git
	return wrapCmd(v.id, func() tea.Msg {
		res := make([]branchResult, len(names))
		for i, name := range names {
			res[i] = branchResult{name: name, err: g.DeleteBranch(ctx, path, name)}
		}
		return branchesDeletedMsg{res}
	})
}

// loadBranches liest die Branches von path und markiert den aktuellen und den
// Default-Branch als gesperrt. Lässt sich der Default-Branch nicht ermitteln,
// ist das ein Fehler: Ohne ihn wäre dessen Schutz nicht möglich.
func loadBranches(ctx context.Context, g *git.Runner, idx int, path string) branchesLoadedMsg {
	msg := branchesLoadedMsg{idx: idx}
	names, err := g.Branches(ctx, path)
	if err != nil {
		msg.err = err
		return msg
	}
	def, err := g.DefaultBranch(ctx, path)
	if err != nil {
		msg.err = err
		return msg
	}
	cur, err := g.CurrentBranch(ctx, path)
	if errors.Is(err, git.ErrDetachedHEAD) {
		msg.detached = true
	} else if err != nil {
		msg.err = err
		return msg
	}
	for _, name := range names {
		it := branchItem{name: name}
		switch {
		case name == def && name == cur:
			it.protect = "Default-Branch, aktueller Branch"
		case name == def:
			it.protect = "Default-Branch"
		case name == cur:
			it.protect = "aktueller Branch"
		}
		msg.items = append(msg.items, it)
	}
	return msg
}

// countText ist die Anzeige der Branch-Anzahl in der Repo-Auswahl.
func (r branchRepo) countText() string {
	switch {
	case !r.counted:
		return "(…)"
	case r.countErr != nil:
		return "(Anzahl unbekannt: " + errText(r.countErr) + ")"
	case r.count == 1:
		return "(1 Branch)"
	}
	return fmt.Sprintf("(%d Branches)", r.count)
}

// listHeight ist die Zahl der Listenzeilen, die auf den Bildschirm passen.
func (v *branchesView) listHeight() int {
	h := v.height - 7
	if h < 3 {
		h = 3
	}
	return h
}

func (v *branchesView) scroll() {
	lh := v.listHeight()
	if v.cursor < v.offset {
		v.offset = v.cursor
	}
	if v.cursor >= v.offset+lh {
		v.offset = v.cursor - lh + 1
	}
	if v.offset < 0 {
		v.offset = 0
	}
}

func (v *branchesView) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Branches pflegen") + "\n")
	line := func(s string) { b.WriteString(lipgloss.NewStyle().MaxWidth(v.width).Render(s) + "\n") }

	if v.blocked != nil {
		b.WriteString("\n")
		b.WriteString(errStyle.Render("Die Repo-Liste lässt sich nicht lesen:") + "\n")
		for _, l := range strings.Split(v.blocked.Error(), "\n") {
			b.WriteString("  " + safeText(l) + "\n")
		}
		b.WriteString("\n" + hintStyle.Render("Config-Datei korrigieren und neu öffnen. Esc: zurück") + "\n")
		return b.String()
	}

	switch v.phase {
	case phaseRepos:
		if len(v.repos) == 0 {
			b.WriteString("\n")
			line("Kein Repo der Repo-Liste ist ausgecheckt. Checke zuerst unter „Auschecken / Aktualisieren“ Repos aus.")
			b.WriteString("\n")
			line(hintStyle.Render("Esc: zurück"))
			return b.String()
		}
		line(hintStyle.Render(fmt.Sprintf("Repo wählen (%d ausgecheckt)", len(v.repos))))
		rows := make([]string, len(v.repos))
		for i, r := range v.repos {
			rows[i] = safeText(r.label) + "  " + safeText(r.entry.Path) + "  " + r.countText()
		}
		v.writeList(&b, line, len(rows), func(i int) (string, bool) { return rows[i], false })
		b.WriteString("\n\n")
		line(hintStyle.Render("↑/↓ j/k: bewegen · Enter: Branches anzeigen · Esc: zurück"))
		return b.String()
	case phaseLoading:
		b.WriteString("\n")
		line("Branches laden…")
		b.WriteString("\n")
		line(hintStyle.Render("Esc: abbrechen und zurück"))
		return b.String()
	case phaseResult:
		return v.resultView(&b, line)
	}

	// Branches ankreuzen, Nachfrage und Löschen (die Liste bleibt sichtbar).
	r := v.repos[v.repo]
	line(hintStyle.Render(safeText(r.label) + " " + safeText(r.entry.Path)))
	if v.loadErr != nil {
		b.WriteString("\n")
		line(errStyle.Render("! " + errText(v.loadErr)))
		if errors.Is(v.loadErr, git.ErrNoDefaultBranch) {
			line("Aktualisiere das Repo zuerst unter „Auschecken / Aktualisieren“.")
		}
		b.WriteString("\n")
		line(hintStyle.Render("Esc: zurück"))
		return b.String()
	}
	head := fmt.Sprintf("%d von %d Branches ausgewählt", v.checked(), len(v.items))
	if v.detached {
		head += " · kein Branch ausgecheckt (detached HEAD)"
	}
	line(head)
	v.writeList(&b, line, len(v.items), func(i int) (string, bool) {
		it := v.items[i]
		switch {
		case it.protect != "":
			return "[-] " + safeText(it.name) + "  (gesperrt: " + it.protect + ")", true
		case it.checked:
			return "[x] " + safeText(it.name), false
		}
		return "[ ] " + safeText(it.name), false
	})
	b.WriteString("\n")
	switch v.phase {
	case phaseConfirm:
		line(fmt.Sprintf("? %d Branches in %s mit `git branch -d` löschen?", v.checked(), safeText(r.entry.Path)))
		line("1 Löschen · 2 Abbrechen")
		line(hintStyle.Render("Nur gemergte Branches lassen sich löschen · Esc: abbrechen"))
	case phaseDeleting:
		line("Löschen läuft…")
		line("")
	default:
		line("")
		line(hintStyle.Render("↑/↓ j/k: bewegen · Leertaste: an-/abhaken · Enter: ausgewählte löschen · Esc: zurück"))
	}
	return b.String()
}

// writeList schreibt den sichtbaren Teil einer Liste mit n Zeilen und füllt
// auf die Listenhöhe auf. row liefert den Text einer Zeile und ob sie gesperrt
// (blass) dargestellt wird.
func (v *branchesView) writeList(b *strings.Builder, line func(string), n int, row func(int) (string, bool)) {
	lh := v.listHeight()
	end := v.offset + lh
	if end > n {
		end = n
	}
	rows := 0
	for pos := v.offset; pos < end; pos++ {
		text, locked := row(pos)
		switch {
		case pos == v.cursor:
			line(selectedStyle.Render("> " + text))
		case locked:
			line(hintStyle.Render("  " + text))
		default:
			line("  " + text)
		}
		rows++
	}
	for ; rows < lh; rows++ {
		b.WriteString("\n")
	}
}

// resultView zeigt das Ergebnis pro Branch.
func (v *branchesView) resultView(b *strings.Builder, line func(string)) string {
	r := v.repos[v.repo]
	var deleted, notMerged, failed int
	for _, res := range v.results {
		switch {
		case res.err == nil:
			deleted++
		case errors.Is(res.err, git.ErrNotMerged):
			notMerged++
		default:
			failed++
		}
	}
	line(hintStyle.Render(safeText(r.label) + " " + safeText(r.entry.Path)))
	line(fmt.Sprintf("%d gelöscht · %d nicht gemergt (nicht gelöscht) · %d Fehler", deleted, notMerged, failed))
	v.writeList(b, line, len(v.results), func(i int) (string, bool) {
		res := v.results[i]
		switch {
		case res.err == nil:
			return safeText(res.name) + "  gelöscht", false
		case errors.Is(res.err, git.ErrNotMerged):
			return safeText(res.name) + "  nicht gelöscht: nicht gemergt", false
		}
		return safeText(res.name) + "  Fehler: " + errText(res.err), false
	})
	b.WriteString("\n\n")
	line(hintStyle.Render("↑/↓ j/k: bewegen · Esc: zurück zur Repo-Auswahl"))
	return b.String()
}
