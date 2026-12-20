package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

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
		return "…"
	case r.countErr != nil:
		return "Anzahl unbekannt: " + errText(r.countErr)
	}
	return strconv.Itoa(r.count)
}

// Zeilen unter der Tabelle in den Phasen (siehe View).
const (
	reposFooter    = 1 // „Repo wählen …“
	branchesFooter = 4 // Repo, Zähler, Nachfrage, Hinweis
	resultFooter   = 2 // Repo, Zusammenfassung
)

// listHeight ist die Zahl der Tabellenzeilen, die auf den Bildschirm passen.
func (v *branchesView) listHeight() int {
	footer := branchesFooter
	switch v.phase {
	case phaseRepos:
		footer = reposFooter
	case phaseResult:
		footer = resultFooter
	}
	return newLayout(v.width, v.height).tableRows(footer)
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

var (
	keysBack   = []keyHint{{"Esc", "zurück"}}
	keysMove   = keyHint{"↑↓/jk", "bewegen"}
	keysRepos  = []keyHint{keysMove, {"Enter", "Branches anzeigen"}, {"Esc", "zurück"}}
	keysLoad   = []keyHint{{"Esc", "abbrechen und zurück"}}
	keysList   = []keyHint{keysMove, {"Leertaste", "an-/abhaken"}, {"Enter", "ausgewählte löschen"}, {"Esc", "zurück"}}
	keysAsk    = []keyHint{{"1", "Löschen"}, {"2", "Abbrechen"}, {"Esc", "Abbrechen"}}
	keysResult = []keyHint{keysMove, {"Esc", "zurück zur Repo-Auswahl"}}
)

func (v *branchesView) View() string {
	const title = "Branches pflegen"
	l := newLayout(v.width, v.height)

	if v.blocked != nil {
		body := []string{"", l.text(mcErr, "Die Repo-Liste lässt sich nicht lesen:")}
		for _, s := range strings.Split(v.blocked.Error(), "\n") {
			body = append(body, l.text(mcBase, "  "+safeText(s)))
		}
		body = append(body, "", l.text(mcDim, "Config-Datei korrigieren und neu öffnen."))
		return l.render(title, body, keysBack)
	}

	switch v.phase {
	case phaseRepos:
		if len(v.repos) == 0 {
			return l.render(title, []string{
				"",
				l.text(mcBase, "Kein Repo der Repo-Liste ist ausgecheckt. Checke zuerst unter „Auschecken / Aktualisieren“ Repos aus."),
			}, keysBack)
		}
		rows := make([]tableRow, len(v.repos))
		for i, r := range v.repos {
			rows[i] = tableRow{cells: []string{safeText(r.label) + " " + safeText(r.entry.Path), r.countText()}}
		}
		footer := []string{l.text(mcDim, fmt.Sprintf("Repo wählen (%d ausgecheckt)", len(v.repos)))}
		return l.renderTable(title, tableSpec{[]string{"Repo", "Branches"}, rows, v.cursor, v.offset}, footer, keysRepos)
	case phaseLoading:
		return l.render(title, []string{"", l.text(mcBase, "Branches laden…")}, keysLoad)
	case phaseResult:
		return v.resultView(l, title)
	}

	// Branches ankreuzen, Nachfrage und Löschen (die Liste bleibt sichtbar).
	r := v.repos[v.repo]
	repoLine := l.text(mcDim, safeText(r.label)+" "+safeText(r.entry.Path))
	if v.loadErr != nil {
		body := []string{repoLine, "", l.text(mcErr, "! "+errText(v.loadErr))}
		if errors.Is(v.loadErr, git.ErrNoDefaultBranch) {
			body = append(body, l.text(mcBase, "Aktualisiere das Repo zuerst unter „Auschecken / Aktualisieren“."))
		}
		return l.render(title, body, keysBack)
	}
	head := fmt.Sprintf("%d von %d Branches ausgewählt", v.checked(), len(v.items))
	if v.detached {
		head += " · kein Branch ausgecheckt (detached HEAD)"
	}
	rows := make([]tableRow, len(v.items))
	for i, it := range v.items {
		switch {
		case it.protect != "":
			rows[i] = tableRow{cells: []string{"[-]", safeText(it.name), "gesperrt: " + it.protect}, dim: true}
		case it.checked:
			rows[i] = tableRow{cells: []string{"[x]", safeText(it.name), ""}}
		default:
			rows[i] = tableRow{cells: []string{"[ ]", safeText(it.name), ""}}
		}
	}
	footer := []string{repoLine, l.text(mcBase, head), "", ""}
	keys := keysList
	switch v.phase {
	case phaseConfirm:
		footer[2] = l.text(mcWarn, fmt.Sprintf("? %d Branches in %s mit `git branch -d` löschen?", v.checked(), safeText(r.entry.Path)))
		footer[3] = l.text(mcDim, "Nur gemergte Branches lassen sich löschen.")
		keys = keysAsk
	case phaseDeleting:
		footer[2] = l.text(mcBase, "Löschen läuft…")
		keys = nil
	}
	return l.renderTable(title, tableSpec{[]string{"Auswahl", "Branch", "Hinweis"}, rows, v.cursor, v.offset}, footer, keys)
}

// resultView zeigt das Ergebnis pro Branch.
func (v *branchesView) resultView(l layout, title string) string {
	r := v.repos[v.repo]
	var deleted, notMerged, failed int
	rows := make([]tableRow, len(v.results))
	for i, res := range v.results {
		switch {
		case res.err == nil:
			deleted++
			rows[i] = tableRow{cells: []string{safeText(res.name), "gelöscht"}}
		case errors.Is(res.err, git.ErrNotMerged):
			notMerged++
			rows[i] = tableRow{cells: []string{safeText(res.name), "nicht gelöscht: nicht gemergt"}}
		default:
			failed++
			rows[i] = tableRow{cells: []string{safeText(res.name), "Fehler: " + errText(res.err)}}
		}
	}
	footer := []string{
		l.text(mcDim, safeText(r.label)+" "+safeText(r.entry.Path)),
		l.text(mcBase, fmt.Sprintf("%d gelöscht · %d nicht gemergt (nicht gelöscht) · %d Fehler", deleted, notMerged, failed)),
	}
	return l.renderTable(title, tableSpec{[]string{"Branch", "Ergebnis"}, rows, v.cursor, v.offset}, footer, keysResult)
}
