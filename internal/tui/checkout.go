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
	outSkipped // Nachfrage: Überspringen
	outAborted // Vorgang abgebrochen, bevor das Repo bearbeitet wurde
)

// decision ist die Antwort auf die Nachfrage bei uncommitteten Änderungen.
type decision int

const (
	decNone       decision = iota // (noch) keine Antwort
	decSkip                       // Überspringen: Repo bleibt unverändert
	decStash                      // Stashen, wechseln, aktualisieren
	decStashPop                   // wie decStash, danach `stash pop`
	decUpdateOnly                 // nicht wechseln, auf dem Branch aktualisieren
	decAbort                      // gesamten Vorgang abbrechen
)

// actionKind ist die Art einer Aktion, die das Tool in einem Repo durchgeführt
// hat. Das Protokoll (checkoutItem.actions) ist die Grundlage für das
// Zurücksetzen beim Abbrechen.
type actionKind int

const (
	actSwitched    actionKind = iota + 1 // Branch gewechselt; from ist der vorherige Branch (bei detached HEAD der Commit)
	actStashed                           // Änderungen gestasht (`git stash`)
	actStashPopped                       // Stash zurückgeholt (`git stash pop`)
)

// action ist eine durchgeführte Aktion in einem Repo.
type action struct {
	kind actionKind
	from string
}

// askInfo beschreibt die Nachfrage zu einem Repo. Ohne conflict geht es um
// die lokalen Änderungen: Branch (Anzeigetext) und Default-Branch. Mit
// conflict ist es die Frage nach einem Konflikt bei `stash pop`; conflict ist
// dann der Fehler, mit dem der Eintrag endet.
type askInfo struct {
	branch, def string
	conflict    error
}

// itemState ist der Bearbeitungsstand eines Eintrags.
type itemState int

const (
	stateIdle    itemState = iota // noch nicht gestartet (Übersicht)
	stateWaiting                  // gestartet, wartet auf einen freien Platz
	stateAsking                   // wartet auf die Antwort des Nutzers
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

	actions []action // durchgeführte Aktionen in zeitlicher Reihenfolge
	ask     *askInfo // nur im Zustand stateAsking

	reset    bool  // nach dem Abbrechen zurückgesetzt
	resetErr error // Zurücksetzen ist gescheitert
}

// shownErr ist der Fehler, den die Ansicht zum Eintrag zeigt: zuerst der vom
// Zurücksetzen, sonst der der Bearbeitung.
func (it checkoutItem) shownErr() error {
	if it.resetErr != nil {
		return it.resetErr
	}
	return it.err
}

// status ist der Text der Statusspalte während und nach der Ausführung.
func (it checkoutItem) status() string {
	s := it.baseStatus()
	switch {
	case it.resetErr != nil:
		s += " · Zurücksetzen fehlgeschlagen"
	case it.reset:
		s += " · zurückgesetzt"
	}
	return s
}

func (it checkoutItem) baseStatus() string {
	switch it.state {
	case stateWaiting:
		return "wartet"
	case stateAsking:
		return "wartet auf Antwort"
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
		case outSkipped:
			return "übersprungen"
		case outAborted:
			return "abgebrochen"
		}
		return "unverändert"
	}
	return it.info.text()
}

// infoMsg trägt die Übersicht aller Einträge.
type infoMsg struct{ infos []repoInfo }

// syncResult ist das Ergebnis eines Arbeitsschritts an einem Eintrag. Ist ask
// gesetzt, ist der Eintrag noch nicht fertig: Der Nutzer muss entscheiden.
type syncResult struct {
	out     outcome
	actions []action
	ask     *askInfo
	err     error
}

// syncDoneMsg meldet das Ende eines Arbeitsschritts an Eintrag idx.
type syncDoneMsg struct {
	idx int
	syncResult
}

// resetDoneMsg meldet das Ende des Zurücksetzens. errs enthält die Fehler je
// Eintrag; Einträge ohne Aktionen und ohne Fehler sind nicht dabei.
type resetDoneMsg struct{ errs map[int]error }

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
	aborted   bool  // Nutzer hat den Vorgang abgebrochen
	resetAsk  bool  // nach dem Abbrechen: Frage Belassen / Zurücksetzen ist offen
	resetting bool  // Zurücksetzen läuft
	resetDone bool  // Zurücksetzen ist beendet
	queue     []int // Einträge, die auf eine Antwort warten (der erste wird gefragt)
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
		it.actions = append(it.actions, msg.actions...)
		v.running--
		switch {
		case msg.ask != nil && (!v.aborted || msg.ask.conflict != nil):
			it.state, it.ask = stateAsking, msg.ask
			v.queue = append(v.queue, msg.idx)
		case msg.ask != nil:
			v.finish(msg.idx, outAborted, nil)
		default:
			v.finish(msg.idx, msg.out, msg.err)
		}
		v.askReset()
		return v, wrapCmd(v.id, tea.Batch(v.launch()...))
	case resetDoneMsg:
		v.resetting, v.resetDone = false, true
		for i := range v.items {
			if len(v.items[i].actions) == 0 {
				continue
			}
			if err := msg.errs[i]; err != nil {
				v.items[i].resetErr = err
			} else {
				v.items[i].reset = true
			}
		}
	case tea.KeyMsg:
		return v.key(msg.String())
	}
	return v, nil
}

// askReset stellt nach einem Abbruch die Frage Belassen / Zurücksetzen, sobald
// kein Eintrag mehr läuft und keine Frage offen ist: Erst dann steht fest, was
// zurückzusetzen ist.
func (v *checkoutView) askReset() {
	if v.aborted && v.running == 0 && len(v.queue) == 0 && !v.resetDone && !v.resetting {
		v.resetAsk = true
	}
}

// resetAll macht bei allen Einträgen die Branch-Wechsel und Stashes rückgängig.
func (v *checkoutView) resetAll() tea.Cmd {
	v.resetAsk, v.resetting = false, true
	type job struct {
		idx     int
		path    string
		actions []action
	}
	var jobs []job
	for i, it := range v.items {
		if len(it.actions) > 0 {
			jobs = append(jobs, job{i, filepath.Join(v.cfg.WorkDir, it.entry.Dir), it.actions})
		}
	}
	ctx, g := v.ctx, v.git
	return wrapCmd(v.id, func() tea.Msg {
		errs := map[int]error{}
		for _, j := range jobs {
			if err := resetEntry(ctx, g, j.path, j.actions); err != nil {
				errs[j.idx] = err
			}
		}
		return resetDoneMsg{errs}
	})
}

// resetEntry macht die Aktionen eines Repos in umgekehrter Reihenfolge
// rückgängig. Beim ersten Fehler bricht es für dieses Repo ab.
func resetEntry(ctx context.Context, g *git.Runner, path string, actions []action) error {
	for i := len(actions) - 1; i >= 0; i-- {
		a := actions[i]
		switch a.kind {
		case actStashPopped:
			// Die zurückgeholten Änderungen wieder in den Stash legen.
			if err := g.Stash(ctx, path); err != nil {
				return fmt.Errorf("Zurücksetzen (Änderungen wieder stashen): %w", err)
			}
		case actSwitched:
			if err := g.Checkout(ctx, path, a.from); err != nil {
				return fmt.Errorf("Zurücksetzen (Wechsel zurück auf „%s“): %w", a.from, err)
			}
		case actStashed:
			if err := g.StashPop(ctx, path); err != nil {
				return fmt.Errorf("Zurücksetzen (Stash zurückholen): %w", err)
			}
		}
	}
	return nil
}

// finish beendet Eintrag idx mit dem Ergebnis out bzw. dem Fehler err.
func (v *checkoutView) finish(idx int, out outcome, err error) {
	it := &v.items[idx]
	it.out, it.err, it.ask = out, err, nil
	it.state = stateDone
	if err != nil {
		it.state = stateFailed
	}
	v.finished++
}

// answer verarbeitet die Antwort dec auf die Nachfrage zum ersten Eintrag der
// Warteschlange.
func (v *checkoutView) answer(dec decision) (tea.Model, tea.Cmd) {
	idx := v.queue[0]
	v.queue = v.queue[1:]
	if dec == decAbort {
		// Laufende Einträge werden fertig bearbeitet, es startet nichts Neues.
		v.aborted = true
		v.next = len(v.items)
		v.finish(idx, outAborted, nil)
		var conflicts []int
		for _, i := range v.queue {
			if v.items[i].ask.conflict != nil {
				conflicts = append(conflicts, i)
				continue
			}
			v.finish(i, outAborted, nil)
		}
		v.queue = nil
		for _, i := range conflicts {
			// Die Frage zum Konflikt entfällt: wie „Nur melden“.
			v.finish(i, outUpdated, v.items[i].ask.conflict)
		}
		for i := range v.items {
			if v.items[i].state == stateWaiting {
				v.finish(i, outAborted, nil)
			}
		}
		v.askReset()
		return v, nil
	}
	it := &v.items[idx]
	it.state, it.ask = stateRunning, nil
	v.running++
	entry, ctx, g, cfg, toDefault := it.entry, v.ctx, v.git, v.cfg, v.toDefault
	return v, wrapCmd(v.id, func() tea.Msg {
		return syncDoneMsg{idx: idx, syncResult: resumeEntry(ctx, g, cfg, entry, toDefault, dec)}
	})
}

// answerConflict verarbeitet die Antwort auf die Frage zum Konflikt bei
// `stash pop` des ersten Eintrags der Warteschlange: Nur melden (Konfliktzustand
// bleibt) oder, mit discard, Zurücksetzen + melden. Der Stash bleibt in beiden
// Fällen erhalten.
func (v *checkoutView) answerConflict(discard bool) (tea.Model, tea.Cmd) {
	idx := v.queue[0]
	v.queue = v.queue[1:]
	it := &v.items[idx]
	cerr := it.ask.conflict
	if !discard {
		v.finish(idx, outUpdated, cerr)
		v.askReset()
		return v, nil
	}
	it.state, it.ask = stateRunning, nil
	v.running++
	path, ctx, g := filepath.Join(v.cfg.WorkDir, it.entry.Dir), v.ctx, v.git
	return v, wrapCmd(v.id, func() tea.Msg {
		res := syncResult{out: outUpdated, err: fmt.Errorf("%w; Konflikt verworfen", cerr)}
		if err := g.DiscardConflict(ctx, path); err != nil {
			res.err = fmt.Errorf("%w; Konflikt verwerfen fehlgeschlagen: %w", cerr, err)
		}
		return syncDoneMsg{idx: idx, syncResult: res}
	})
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
	if v.resetAsk {
		switch s {
		case "esc":
			return v.leave()
		case "1":
			v.resetAsk = false
		case "2":
			return v, v.resetAll()
		}
		return v, nil
	}
	if len(v.queue) > 0 && v.items[v.queue[0]].ask.conflict != nil {
		switch s {
		case "esc":
			return v.leave()
		case "1":
			return v.answerConflict(false)
		case "2":
			return v.answerConflict(true)
		}
		return v, nil
	}
	if len(v.queue) > 0 {
		switch s {
		case "esc":
			return v.leave()
		case "1":
			return v.answer(decSkip)
		case "2":
			return v.answer(decStash)
		case "3":
			return v.answer(decStashPop)
		case "4":
			return v.answer(decUpdateOnly)
		case "5":
			return v.answer(decAbort)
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
		if v.cursor < len(v.items) && v.items[v.cursor].shownErr() != nil {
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
			return syncDoneMsg{idx: idx, syncResult: syncEntry(ctx, g, cfg, entry, toDefault)}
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

// findProvider liefert den Provider von Eintrag e aus der Config.
func findProvider(cfg *config.Config, e config.Repo) (config.Provider, error) {
	for _, p := range cfg.Providers {
		if p.Name == e.Provider {
			return p, nil
		}
	}
	return config.Provider{}, errors.New("Provider steht nicht (mehr) in der Config")
}

// syncEntry klont Eintrag e (Ordner fehlt) oder holt ihn per fetch und
// aktualisiert ihn (siehe updateEntry). Ist der Ordner kein Klon des Repos,
// bleibt er unverändert und das Ergebnis ist ein Fehler. Ist die Antwort des
// Nutzers nötig, trägt das Ergebnis ask; resumeEntry setzt dann fort.
func syncEntry(ctx context.Context, g *git.Runner, cfg *config.Config, e config.Repo, toDefault bool) syncResult {
	p, err := findProvider(cfg, e)
	if err != nil {
		return syncResult{err: err}
	}
	path := filepath.Join(cfg.WorkDir, e.Dir)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		if err := provider.CloneRepo(ctx, g, cfg.WorkDir, p, e); err != nil {
			return syncResult{err: err}
		}
		return syncResult{out: outCloned}
	}
	if reason := cloneProblem(ctx, g, path, e); reason != "" {
		return syncResult{err: errors.New(reason + "; nichts verändert")}
	}
	if err := provider.FetchRepo(ctx, g, cfg.WorkDir, p, e); err != nil {
		return syncResult{err: err}
	}
	return updateEntry(ctx, g, cfg, p, e, toDefault, decNone)
}

// resumeEntry setzt die Arbeit an einem bereits gefetchten Eintrag nach der
// Antwort dec des Nutzers fort.
func resumeEntry(ctx context.Context, g *git.Runner, cfg *config.Config, e config.Repo, toDefault bool, dec decision) syncResult {
	p, err := findProvider(cfg, e)
	if err != nil {
		return syncResult{err: err}
	}
	return updateEntry(ctx, g, cfg, p, e, toDefault, dec)
}

// updateEntry aktualisiert den vorhandenen Klon von e mit `pull --rebase
// --autostash`. Ist toDefault gesetzt und steht das Repo auf einem anderen
// Branch (oder detached), wechselt es vorher auf den Default-Branch. Hat es
// dabei uncommittete Änderungen, fragt das Tool (Ergebnis mit ask, solange dec
// decNone ist), und dec bestimmt das Weitere: Überspringen, Stashen (der Stash
// bleibt liegen), Stashen + zurückholen oder nur auf dem Branch aktualisieren.
// Die durchgeführten Aktionen stehen im Ergebnis, auch bei einem Fehler.
func updateEntry(ctx context.Context, g *git.Runner, cfg *config.Config, p config.Provider, e config.Repo, toDefault bool, dec decision) syncResult {
	path := filepath.Join(cfg.WorkDir, e.Dir)
	var res syncResult
	before, err := g.Head(ctx, path)
	if err != nil {
		res.err = err
		return res
	}
	switched, stashed := false, false
	if toDefault {
		def, err := g.DefaultBranch(ctx, path)
		if err != nil {
			res.err = err
			return res
		}
		cur, err := g.CurrentBranch(ctx, path)
		detached := errors.Is(err, git.ErrDetachedHEAD)
		if err != nil && !detached {
			res.err = err
			return res
		}
		if cur != def {
			changes, err := g.HasChanges(ctx, path)
			if err != nil {
				res.err = err
				return res
			}
			switched = true
			if changes {
				switch dec {
				case decNone:
					branch := cur
					if detached {
						branch = "(detached HEAD)"
					}
					res.ask = &askInfo{branch: branch, def: def}
					return res
				case decSkip:
					res.out = outSkipped
					return res
				case decUpdateOnly:
					switched = false
				case decStash, decStashPop:
					if err := g.Stash(ctx, path); err != nil {
						res.err = err
						return res
					}
					stashed = true
					res.actions = append(res.actions, action{kind: actStashed})
				}
			}
		}
		if switched {
			from := cur
			if detached {
				from = before
			}
			if err := g.Checkout(ctx, path, def); err != nil {
				res.err = err
				// Die Änderungen nicht im Stash zurücklassen.
				if stashed && g.StashPop(ctx, path) == nil {
					res.actions = nil
				}
				return res
			}
			res.actions = append(res.actions, action{kind: actSwitched, from: from})
		}
	}
	if err := provider.PullRepo(ctx, g, cfg.WorkDir, p, e); err != nil {
		res.err = err
		return res
	}
	if stashed && dec == decStashPop {
		if err := g.StashPop(ctx, path); err != nil {
			if errors.Is(err, git.ErrConflict) {
				// Der Stash bleibt liegen; der Nutzer entscheidet über den Konflikt.
				res.ask = &askInfo{conflict: fmt.Errorf("Zurückholen des Stashes: %w", err)}
				return res
			}
			res.err = err
			return res
		}
		res.actions = append(res.actions, action{kind: actStashPopped})
	}
	after, err := g.Head(ctx, path)
	if err != nil {
		res.err = err
		return res
	}
	res.out = outUnchanged
	if switched || after != before {
		res.out = outUpdated
	}
	return res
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
	if v.resetting {
		return "Zurücksetzen läuft…"
	}
	var cloned, updated, unchanged, skipped, aborted, failed, reset, resetFailed int
	for _, it := range v.items {
		if it.reset {
			reset++
		}
		if it.resetErr != nil {
			resetFailed++
		}
		switch {
		case it.state == stateFailed:
			failed++
		case it.out == outCloned:
			cloned++
		case it.out == outUpdated:
			updated++
		case it.out == outSkipped:
			skipped++
		case it.out == outAborted:
			aborted++
		default:
			unchanged++
		}
	}
	if v.resetDone {
		// Die Ergebnisse der Bearbeitung stehen weiter in den Zeilen.
		return fmt.Sprintf("Abgebrochen und zurückgesetzt: %d Repos zurückgesetzt · %d Fehler beim Zurücksetzen", reset, resetFailed)
	}
	head := "Fertig"
	if v.aborted {
		head = "Abgebrochen"
	}
	s := fmt.Sprintf("%s: %d geklont · %d aktualisiert · %d unverändert", head, cloned, updated, unchanged)
	if skipped > 0 {
		s += fmt.Sprintf(" · %d übersprungen", skipped)
	}
	if aborted > 0 {
		s += fmt.Sprintf(" · %d nicht bearbeitet", aborted)
	}
	s += fmt.Sprintf(" · %d Fehler/Konflikt", failed)
	return s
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
		if (it.state == stateFailed || it.resetErr != nil) && pos != v.cursor {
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
	if v.resetAsk {
		line("? Vorgang abgebrochen. Was soll mit den bereits bearbeiteten Repos geschehen?")
		line("1 Belassen (Zusammenfassung anzeigen) · 2 Zurücksetzen (Branch-Wechsel und Stashes rückgängig)")
		line(hintStyle.Render("Klone und Updates bleiben in beiden Fällen erhalten · Esc: belassen und zurück"))
		return b.String()
	}
	if len(v.queue) > 0 && v.items[v.queue[0]].ask.conflict != nil {
		it := v.items[v.queue[0]]
		q := "? " + safeText(it.label) + " " + safeText(it.entry.Path) + ": Konflikt beim Zurückholen des Stashes"
		if n := len(v.queue) - 1; n > 0 {
			q += fmt.Sprintf(" · %d weitere warten", n)
		}
		line(q)
		line("1 Nur melden (Konfliktzustand bleibt) · 2 Zurücksetzen + melden (Konflikt verwerfen)")
		line(hintStyle.Render("Der Stash bleibt in beiden Fällen erhalten · Esc: abbrechen und zurück"))
		return b.String()
	}
	if len(v.queue) > 0 {
		it := v.items[v.queue[0]]
		q := "? " + safeText(it.label) + " " + safeText(it.entry.Path) + ": lokale Änderungen, steht auf „" +
			safeText(it.ask.branch) + "“ (Default-Branch: „" + safeText(it.ask.def) + "“)"
		if n := len(v.queue) - 1; n > 0 {
			q += fmt.Sprintf(" · %d weitere warten", n)
		}
		line(q)
		line("1 Überspringen · 2 Stashen · 3 Stashen + zurückholen")
		line(hintStyle.Render("4 Nur aktualisieren · 5 Vorgang abbrechen · Esc: abbrechen und zurück"))
		return b.String()
	}
	b.WriteString("\n")
	if it := v.items[v.cursor]; it.shownErr() != nil {
		line(errStyle.Render("! " + errText(it.shownErr())))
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
	b.WriteString(errStyle.Render("! "+errText(it.shownErr())) + "\n\n")
	var ee *git.ExitError
	if errors.As(it.shownErr(), &ee) && strings.TrimSpace(ee.Details()) != "" {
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
