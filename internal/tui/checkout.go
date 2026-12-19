package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
	"checkout-cli/internal/provider"
)

// maxParallel ist die Zahl der Repos, die gleichzeitig bearbeitet werden. Die
// übrigen warten.
const maxParallel = 8

// outcome ist das Ergebnis eines erfolgreich bearbeiteten Repos.
type outcome int

const (
	outCloned outcome = iota + 1
	outUpdated
	outUnchanged
)

// itemState ist der Bearbeitungsstand eines Eintrags.
type itemState int

const (
	stateIdle    itemState = iota // noch nicht gestartet (Übersicht)
	stateWaiting                  // gestartet, wartet auf einen freien Platz
	stateRunning
	stateDone
	stateFailed
)

// repoInfo ist der lokale Zustand eines Eintrags für die Übersicht.
type repoInfo struct {
	exists  bool // Ordner <startordner>/<dir> existiert
	isRepo  bool // ... und enthält ein Git-Repo
	branch  string
	changes bool // uncommittete Änderungen
}

func (i repoInfo) text() string {
	switch {
	case !i.exists:
		return "nicht ausgecheckt"
	case !i.isRepo:
		return "Ordner ohne Git-Repo"
	}
	s := "ausgecheckt · " + safeText(i.branch)
	if i.changes {
		s += " · lokale Änderungen"
	}
	return s
}

// checkoutItem ist eine Zeile der Ansicht: ein Eintrag der Repo-Liste.
type checkoutItem struct {
	entry config.Repo
	label string // Bezeichnung des Providers
	info  repoInfo
	state itemState
	out   outcome
	err   error
}

// status ist der Text der Statusspalte während und nach der Ausführung.
func (it checkoutItem) status() string {
	switch it.state {
	case stateWaiting:
		return "wartet"
	case stateRunning:
		return "läuft…"
	case stateFailed:
		if errors.Is(it.err, git.ErrConflict) {
			return "Konflikt"
		}
		return "Fehler"
	case stateDone:
		switch it.out {
		case outCloned:
			return "geklont"
		case outUpdated:
			return "aktualisiert"
		}
		return "unverändert"
	}
	return it.info.text()
}

// infoMsg trägt die Übersicht aller Einträge.
type infoMsg struct{ infos []repoInfo }

// syncDoneMsg meldet das Ende der Arbeit an Eintrag idx.
type syncDoneMsg struct {
	idx int
	out outcome
	err error
}

// checkoutView ist die Ansicht „Auschecken / Aktualisieren“.
type checkoutView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	ctx    context.Context
	cancel context.CancelFunc

	blocked   error // LoadRepos ist gescheitert: nur Esc
	loading   bool  // Übersicht wird geladen
	started   bool  // Enter wurde gedrückt
	toDefault bool  // Schalter: vor dem Aktualisieren auf den Default-Branch wechseln
	items     []checkoutItem
	next      int  // nächster Eintrag, der gestartet wird
	running   int  // Zahl laufender Einträge
	finished  int  // Zahl fertiger Einträge (auch mit Fehler)
	details   bool // Detailansicht des Eintrags unter dem Cursor
	cursor    int
	offset    int

	width, height int
}

func newCheckoutView(cfg *config.Config, id viewID) *checkoutView {
	ctx, cancel := context.WithCancel(context.Background())
	v := &checkoutView{id: id, cfg: cfg, git: git.New(), ctx: ctx, cancel: cancel, width: 80, height: 24}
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
		label, ok := labels[r.Provider]
		if !ok {
			label = "(unbekannter Provider)"
		}
		v.items = append(v.items, checkoutItem{entry: r, label: label})
	}
	v.loading = len(v.items) > 0
	return v
}

func (v *checkoutView) Init() tea.Cmd {
	if !v.loading {
		return nil
	}
	entries := make([]config.Repo, len(v.items))
	for i, it := range v.items {
		entries[i] = it.entry
	}
	ctx, g, workDir := v.ctx, v.git, v.cfg.WorkDir
	return wrapCmd(v.id, func() tea.Msg {
		infos := make([]repoInfo, len(entries))
		for i, e := range entries {
			infos[i] = loadInfo(ctx, g, workDir, e)
		}
		return infoMsg{infos}
	})
}

// Close bricht laufende Arbeit ab. Das Menü ruft es beim Verlassen der Ansicht
// und vor dem Beenden auf.
func (v *checkoutView) Close() { v.cancel() }

func (v *checkoutView) leave() (tea.Model, tea.Cmd) { return v, backCmd(v.id) }

func (v *checkoutView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.scroll()
	case infoMsg:
		v.loading = false
		for i, info := range msg.infos {
			v.items[i].info = info
		}
	case syncDoneMsg:
		it := &v.items[msg.idx]
		it.out, it.err = msg.out, msg.err
		it.state = stateDone
		if msg.err != nil {
			it.state = stateFailed
		}
		v.running--
		v.finished++
		return v, wrapCmd(v.id, tea.Batch(v.launch()...))
	case tea.KeyMsg:
		return v.key(msg.String())
	}
	return v, nil
}

func (v *checkoutView) key(s string) (tea.Model, tea.Cmd) {
	if v.blocked != nil {
		if s == "esc" {
			return v.leave()
		}
		return v, nil
	}
	if v.details {
		if s == "esc" || s == "d" {
			v.details = false
		}
		return v, nil
	}
	switch s {
	case "esc":
		return v.leave()
	case "up", "k":
		if v.cursor > 0 {
			v.cursor--
		}
	case "down", "j":
		if v.cursor < len(v.items)-1 {
			v.cursor++
		}
	case "d":
		if v.cursor < len(v.items) && v.items[v.cursor].err != nil {
			v.details = true
		}
	case "w":
		if !v.started {
			v.toDefault = !v.toDefault
		}
	case "enter":
		if !v.loading && !v.started && len(v.items) > 0 {
			v.started = true
			for i := range v.items {
				v.items[i].state = stateWaiting
			}
			return v, wrapCmd(v.id, tea.Batch(v.launch()...))
		}
	}
	v.scroll()
	return v, nil
}

// launch startet wartende Einträge, bis maxParallel laufen.
func (v *checkoutView) launch() []tea.Cmd {
	var cmds []tea.Cmd
	for v.running < maxParallel && v.next < len(v.items) {
		idx := v.next
		v.next++
		v.items[idx].state = stateRunning
		v.running++
		entry, ctx, g, cfg, toDefault := v.items[idx].entry, v.ctx, v.git, v.cfg, v.toDefault
		cmds = append(cmds, func() tea.Msg {
			out, err := syncEntry(ctx, g, cfg, entry, toDefault)
			return syncDoneMsg{idx: idx, out: out, err: err}
		})
	}
	return cmds
}

// loadInfo ermittelt den lokalen Zustand von Eintrag e.
func loadInfo(ctx context.Context, g *git.Runner, workDir string, e config.Repo) repoInfo {
	path := filepath.Join(workDir, e.Dir)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return repoInfo{}
	}
	info := repoInfo{exists: true}
	// Ohne eigenes .git würde git ein Repo weiter oben finden.
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return info
	}
	info.isRepo = true
	switch branch, err := g.CurrentBranch(ctx, path); {
	case errors.Is(err, git.ErrDetachedHEAD):
		info.branch = "(detached HEAD)"
	case err != nil:
		info.branch = "?"
	default:
		info.branch = branch
	}
	info.changes, _ = g.HasChanges(ctx, path)
	return info
}

// cloneProblem liefert den Grund, warum der vorhandene Ordner path kein Klon
// des Repos e ist, sonst "". Die Meldung nennt keine URL.
func cloneProblem(ctx context.Context, g *git.Runner, path string, e config.Repo) string {
	// Ohne eigenes .git würde git ein Repo weiter oben finden.
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return "Ordner existiert, ist aber kein Git-Repo"
	}
	origin, err := g.OriginURL(ctx, path)
	if err != nil {
		return "Ordner hat kein Remote „origin“"
	}
	if !sameRemote(origin, e.SSHURL) && !sameRemote(origin, e.HTTPSURL) {
		return "Ordner hat ein anderes Remote als der Eintrag"
	}
	return ""
}

// syncEntry klont Eintrag e (Ordner fehlt) oder aktualisiert ihn mit fetch und
// `pull --rebase --autostash`. Ist toDefault gesetzt, wechselt es vorher auf
// den Default-Branch, sofern das Repo auf einem anderen Branch steht und keine
// uncommitteten Änderungen hat (mit Änderungen bleibt es auf seinem Branch,
// die Nachfrage folgt mit Ticket 05). Ist der Ordner kein Klon des Repos,
// bleibt er unverändert und das Ergebnis ist ein Fehler.
func syncEntry(ctx context.Context, g *git.Runner, cfg *config.Config, e config.Repo, toDefault bool) (outcome, error) {
	var p config.Provider
	found := false
	for _, cp := range cfg.Providers {
		if cp.Name == e.Provider {
			p, found = cp, true
		}
	}
	if !found {
		return 0, errors.New("Provider steht nicht (mehr) in der Config")
	}
	path := filepath.Join(cfg.WorkDir, e.Dir)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		if err := provider.CloneRepo(ctx, g, cfg.WorkDir, p, e); err != nil {
			return 0, err
		}
		return outCloned, nil
	}
	if reason := cloneProblem(ctx, g, path, e); reason != "" {
		return 0, errors.New(reason + "; nichts verändert")
	}
	before, err := g.Head(ctx, path)
	if err != nil {
		return 0, err
	}
	if err := provider.FetchRepo(ctx, g, cfg.WorkDir, p, e); err != nil {
		return 0, err
	}
	switched := false
	if toDefault {
		var err error
		if switched, err = switchToDefault(ctx, g, path); err != nil {
			return 0, err
		}
	}
	if err := provider.PullRepo(ctx, g, cfg.WorkDir, p, e); err != nil {
		return 0, err
	}
	after, err := g.Head(ctx, path)
	if err != nil {
		return 0, err
	}
	if switched || after != before {
		return outUpdated, nil
	}
	return outUnchanged, nil
}

// switchToDefault wechselt path auf den Default-Branch, wenn das Repo auf einem
// anderen Branch (oder detached) steht und keine uncommitteten Änderungen hat.
// Es meldet, ob gewechselt wurde.
func switchToDefault(ctx context.Context, g *git.Runner, path string) (bool, error) {
	def, err := g.DefaultBranch(ctx, path)
	if err != nil {
		return false, err
	}
	cur, err := g.CurrentBranch(ctx, path)
	if err != nil && !errors.Is(err, git.ErrDetachedHEAD) {
		return false, err
	}
	if cur == def {
		return false, nil
	}
	if changes, err := g.HasChanges(ctx, path); err != nil || changes {
		return false, err
	}
	if err := g.Checkout(ctx, path, def); err != nil {
		return false, err
	}
	return true, nil
}

// listHeight ist die Zahl der Listenzeilen, die auf den Bildschirm passen.
func (v *checkoutView) listHeight() int {
	h := v.height - 6
	if h < 3 {
		h = 3
	}
	return h
}

func (v *checkoutView) scroll() {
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

// summary ist die Statuszeile über der Liste.
func (v *checkoutView) summary() string {
	if !v.started {
		return fmt.Sprintf("%d Repos in der Repo-Liste", len(v.items))
	}
	if v.finished < len(v.items) {
		return fmt.Sprintf("%d von %d fertig", v.finished, len(v.items))
	}
	var cloned, updated, unchanged, failed int
	for _, it := range v.items {
		switch {
		case it.state == stateFailed:
			failed++
		case it.out == outCloned:
			cloned++
		case it.out == outUpdated:
			updated++
		default:
			unchanged++
		}
	}
	return fmt.Sprintf("Fertig: %d geklont · %d aktualisiert · %d unverändert · %d Fehler/Konflikt", cloned, updated, unchanged, failed)
}

// errText ist die kurze Fehlermeldung eines Eintrags (ohne Text von git).
func errText(err error) string {
	return safeText(strings.ReplaceAll(err.Error(), "\n", " "))
}

func (v *checkoutView) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Auschecken / Aktualisieren") + "\n")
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
	if len(v.items) == 0 {
		b.WriteString("\n")
		line("Die Repo-Liste ist leer. Wähle zuerst unter „Repo-Liste pflegen“ Repos aus.")
		b.WriteString("\n")
		line(hintStyle.Render("Esc: zurück"))
		return b.String()
	}
	if v.details {
		return v.detailsView()
	}
	if v.loading {
		b.WriteString("\n")
		line("Übersicht lädt…")
		b.WriteString("\n")
		line(hintStyle.Render("Esc: abbrechen und zurück"))
		return b.String()
	}

	line(hintStyle.Render(v.summary()))
	box := "[ ]"
	if v.toDefault {
		box = "[x]"
	}
	line(box + " Vor dem Aktualisieren auf Default-Branch wechseln")
	lh := v.listHeight()
	end := v.offset + lh
	if end > len(v.items) {
		end = len(v.items)
	}
	rows := 0
	for pos := v.offset; pos < end; pos++ {
		it := v.items[pos]
		status := it.status()
		if it.state == stateFailed && pos != v.cursor {
			status = errStyle.Render(status)
		}
		row := safeText(it.label) + "  " + safeText(it.entry.Path) + "  " + status
		if pos == v.cursor {
			line(selectedStyle.Render("> " + row))
		} else {
			line("  " + row)
		}
		rows++
	}
	for ; rows < lh; rows++ {
		b.WriteString("\n")
	}
	b.WriteString("\n")
	if it := v.items[v.cursor]; it.err != nil {
		line(errStyle.Render("! " + errText(it.err)))
	} else {
		line("")
	}
	switch {
	case !v.started:
		line(hintStyle.Render("Enter: alle auschecken / aktualisieren · w: Default-Branch · ↑/↓ j/k: bewegen · Esc: zurück"))
	case v.finished < len(v.items):
		line(hintStyle.Render("↑/↓ j/k: bewegen · d: Fehlertext · Esc: abbrechen und zurück"))
	default:
		line(hintStyle.Render("↑/↓ j/k: bewegen · d: Fehlertext · Esc: zurück"))
	}
	return b.String()
}

// detailsView zeigt Meldung und git-Text des Eintrags unter dem Cursor. Der
// git-Text erscheint nur hier, auf ausdrücklichen Wunsch (siehe
// git.ExitError.Details).
func (v *checkoutView) detailsView() string {
	it := v.items[v.cursor]
	var b strings.Builder
	b.WriteString(titleStyle.Render("Auschecken / Aktualisieren") + "\n\n")
	b.WriteString(safeText(it.label) + "  " + safeText(it.entry.Path) + "\n")
	b.WriteString(errStyle.Render("! "+errText(it.err)) + "\n\n")
	var ee *git.ExitError
	if errors.As(it.err, &ee) && strings.TrimSpace(ee.Details()) != "" {
		// Ohne Kürzen: Das Terminal bricht lange Zeilen um.
		for _, l := range strings.Split(strings.TrimSpace(ee.Details()), "\n") {
			b.WriteString("  " + safeText(l) + "\n")
		}
	} else {
		b.WriteString(hintStyle.Render("  (keine Ausgabe von git)") + "\n")
	}
	b.WriteString("\n" + hintStyle.Render("Esc/d: zurück") + "\n")
	return b.String()
}
