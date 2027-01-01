package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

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
	kind  actionKind
	from  string
	stash string // bei actStashed und actStashPopped: Commit des Stashes
}

// errStashLeft ergänzt einen Fehler, nach dem die Änderungen des Nutzers noch
// im Stash liegen.
var errStashLeft = errors.New("the changes are still in the stash (git stash list)")

// errResetStopped meldet ein Repo, das wegen des Verlassens nicht mehr
// zurückgesetzt wurde.
var errResetStopped = errors.New("not reset because of the abort")

// pullGrace ist die Zeit, die ein laufender Pull nach dem Abbruch noch bekommt:
// Ihn sofort zu beenden, könnte einen halben Rebase hinterlassen.
const pullGrace = 10 * time.Second

// graceContext liefert einen Context, der erst d nach ctx endet.
func graceContext(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	out, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		select {
		case <-time.After(d):
			cancel()
		case <-out.Done():
		}
	})
	return out, func() { stop(); cancel() }
}

// workTracker zählt laufende Arbeit, damit das Programm vor dem Ende darauf
// warten kann (Ctrl+C). notes sind Hinweise zu Repos, deren Ergebnis nach dem
// Schließen niemand mehr sieht.
type workTracker struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	closed bool
	notes  []string
}

// begin meldet Arbeit an; false, wenn die Ansicht schon geschlossen ist.
func (w *workTracker) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	w.wg.Add(1)
	return true
}

// end meldet Arbeit ab; note ("" für keinen) ist ein Hinweis für den Nutzer.
func (w *workTracker) end(note string) {
	w.mu.Lock()
	if w.closed && note != "" {
		w.notes = append(w.notes, note)
	}
	w.mu.Unlock()
	w.wg.Done()
}

func (w *workTracker) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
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
		return "not checked out"
	case !i.isRepo:
		return "directory without git repo"
	}
	s := "checked out · " + safeText(i.branch)
	if i.changes {
		s += " · local changes"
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
		s += " · reset failed"
	case it.reset:
		s += " · reset"
	}
	return s
}

func (it checkoutItem) baseStatus() string {
	switch it.state {
	case stateWaiting:
		return "waiting"
	case stateAsking:
		return "waiting for answer"
	case stateRunning:
		return "running…"
	case stateFailed:
		if errors.Is(it.err, git.ErrConflict) {
			return "Conflict"
		}
		return "Error"
	case stateDone:
		switch it.out {
		case outCloned:
			return "cloned"
		case outUpdated:
			return "updated"
		case outSkipped:
			return "skipped"
		case outAborted:
			return "aborted"
		}
		return "unchanged"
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

// leftover liefert den Fehler, wenn das Repo in einem Zustand blieb, um den
// sich der Nutzer kümmern muss (Änderungen im Stash, Konflikt, Rest eines Klons), sonst nil.
func (r syncResult) leftover() error {
	if r.ask != nil {
		return r.ask.conflict
	}
	if errors.Is(r.err, errStashLeft) || errors.Is(r.err, git.ErrConflict) || errors.Is(r.err, git.ErrPartialClone) {
		return r.err
	}
	return nil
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
	leaveAsk  bool  // Esc bei laufender Arbeit: Frage Weiterarbeiten / Abbrechen ist offen
	stopping  bool  // Abbrechen bestätigt, laufende Schritte enden noch
	stopped   bool  // abgebrochen, die Ansicht bleibt wegen eines Hinweises offen
	kept      bool  // beim Abbrechen blieb etwas zurück, das der Nutzer wissen muss
	queue     []int // Einträge, die auf eine Antwort warten (der erste wird gefragt)
	items     []checkoutItem
	next      int  // nächster Eintrag, der gestartet wird
	running   int  // Zahl laufender Einträge
	finished  int  // Zahl fertiger Einträge (auch mit Fehler)
	details   bool // Detailansicht des Eintrags unter dem Cursor
	cursor    int
	offset    int

	work workTracker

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
			label = "(unknown provider)"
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
func (v *checkoutView) Close() {
	v.work.close()
	v.cancel()
}

// Wait wartet nach Close, bis begonnene Schritte sauber beendet sind, und
// liefert Hinweise zu Repos, in denen etwas zurückblieb (siehe Run).
func (v *checkoutView) Wait() []string {
	v.work.wg.Wait()
	return v.work.notes
}

// sync führt den Arbeitsschritt f an Eintrag idx aus und meldet sein Ergebnis.
func (v *checkoutView) sync(idx int, f func() syncResult) tea.Cmd {
	path := v.items[idx].entry.Path
	return func() tea.Msg {
		if !v.work.begin() {
			return syncDoneMsg{idx: idx, syncResult: syncResult{err: context.Canceled}}
		}
		res := f()
		note := ""
		if err := res.leftover(); err != nil {
			note = safeText(path) + ": " + errText(err)
		}
		v.work.end(note)
		return syncDoneMsg{idx: idx, syncResult: res}
	}
}

// busy meldet, ob gerade an Repos gearbeitet wird.
func (v *checkoutView) busy() bool { return v.running > 0 || v.resetting }

func (v *checkoutView) leave() (tea.Model, tea.Cmd) { return v, backCmd(v.id) }

// Update verarbeitet die Nachricht und hält danach den Cursor sichtbar: Die
// Höhe des Statusbereichs hängt vom Zustand ab (Nachfragen).
func (v *checkoutView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := v.update(msg)
	v.scroll()
	return m, cmd
}

func (v *checkoutView) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
	case infoMsg:
		v.loading = false
		for i, info := range msg.infos {
			v.items[i].info = info
		}
	case syncDoneMsg:
		it := &v.items[msg.idx]
		it.actions = append(it.actions, msg.actions...)
		v.running--
		if v.stopping {
			if err := msg.leftover(); err != nil {
				v.kept = true
				v.finish(msg.idx, outUpdated, err)
			} else if msg.ask != nil || errors.Is(msg.err, context.Canceled) {
				v.finish(msg.idx, outAborted, nil)
			} else {
				v.finish(msg.idx, msg.out, msg.err)
			}
			return v, v.stopDone()
		}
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
				v.kept = true
			} else {
				v.items[i].reset = true
			}
		}
		if v.stopping {
			return v, v.stopDone()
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
	if v.aborted && !v.stopping && !v.stopped && v.running == 0 && len(v.queue) == 0 && !v.resetDone && !v.resetting {
		v.resetAsk = true
	}
}

// dropPending beendet alle Einträge, an denen noch nicht gearbeitet wird: die
// wartenden und die mit offener Frage. Eine Frage zum Konflikt endet wie „Nur
// melden“.
func (v *checkoutView) dropPending() {
	v.next = len(v.items)
	for _, i := range v.queue {
		if c := v.items[i].ask.conflict; c != nil {
			v.finish(i, outUpdated, c)
		} else {
			v.finish(i, outAborted, nil)
		}
	}
	v.queue = nil
	for i := range v.items {
		if v.items[i].state == stateWaiting {
			v.finish(i, outAborted, nil)
		}
	}
}

// stop bricht nach der Nachfrage ab. Begonnene Schritte enden noch sauber,
// erst dann verlässt stopDone die Ansicht.
func (v *checkoutView) stop() tea.Cmd {
	v.leaveAsk = false
	if !v.busy() {
		return backCmd(v.id)
	}
	v.stopping, v.kept = true, false
	v.cancel()
	v.dropPending()
	return nil
}

// stopDone verlässt die Ansicht, sobald nach stop nichts mehr läuft. Blieb in
// einem Repo etwas zurück (Stash, Konflikt), bleibt sie offen und zeigt es.
func (v *checkoutView) stopDone() tea.Cmd {
	if v.busy() {
		return nil
	}
	v.stopping = false
	if !v.kept {
		return backCmd(v.id)
	}
	v.stopped = true
	for i := range v.items {
		if it := v.items[i]; it.resetErr != nil || (syncResult{err: it.err}).leftover() != nil {
			v.cursor = i
			break
		}
	}
	return nil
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
		open := v.work.begin()
		var notes []string
		for _, j := range jobs {
			err := errResetStopped
			if open && ctx.Err() == nil {
				// Ein begonnenes Repo wird auch nach einem Abbruch fertig.
				err = resetEntry(context.WithoutCancel(ctx), g, j.path, j.actions)
			}
			if err != nil {
				errs[j.idx] = err
				notes = append(notes, safeText(filepath.Base(j.path))+": "+errText(err))
			}
		}
		if open {
			v.work.end(strings.Join(notes, "\n"))
		}
		return resetDoneMsg{errs}
	})
}

// resetEntry macht die Aktionen eines Repos in umgekehrter Reihenfolge
// rückgängig. Beim ersten Fehler bricht es für dieses Repo ab.
func resetEntry(ctx context.Context, g *git.Runner, path string, actions []action) error {
	popped, again := false, "" // zurückgeholter Stash und sein erneut angelegter Ersatz
	for i := len(actions) - 1; i >= 0; i-- {
		a := actions[i]
		switch a.kind {
		case actStashPopped:
			// Die zurückgeholten Änderungen wieder in den Stash legen.
			sha, err := g.Stash(ctx, path)
			if err != nil {
				return fmt.Errorf("reset (stashing the changes again): %w", err)
			}
			popped, again = true, sha
		case actSwitched:
			if err := g.Checkout(ctx, path, a.from); err != nil {
				return fmt.Errorf("reset (switching back to “%s”): %w", a.from, err)
			}
		case actStashed:
			var err error
			switch {
			case !popped:
				err = g.StashPop(ctx, path, a.stash)
			case again != "":
				err = g.StashPop(ctx, path, again)
			default:
				// Auf dem anderen Branch war nichts mehr zu stashen (dort schon
				// enthalten): den ursprünglichen Stash-Commit anwenden.
				err = g.StashApply(ctx, path, a.stash)
			}
			if err != nil {
				return fmt.Errorf("reset (restoring the stash): %w", err)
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
		v.finish(idx, outAborted, nil)
		v.dropPending()
		v.askReset()
		return v, nil
	}
	it := &v.items[idx]
	it.state, it.ask = stateRunning, nil
	v.running++
	entry, ctx, g, cfg, toDefault := it.entry, v.ctx, v.git, v.cfg, v.toDefault
	return v, wrapCmd(v.id, v.sync(idx, func() syncResult {
		return resumeEntry(ctx, g, cfg, entry, toDefault, dec)
	}))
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
	return v, wrapCmd(v.id, v.sync(idx, func() syncResult {
		res := syncResult{out: outUpdated, err: fmt.Errorf("%w; conflict discarded", cerr)}
		if err := g.DiscardConflict(context.WithoutCancel(ctx), path); err != nil {
			res.err = fmt.Errorf("%w; discarding the conflict failed: %w", cerr, err)
		}
		return res
	}))
}

func (v *checkoutView) key(s string) (tea.Model, tea.Cmd) {
	if v.blocked != nil {
		if s == "esc" {
			return v.leave()
		}
		return v, nil
	}
	if v.stopping {
		return v, nil
	}
	if v.leaveAsk {
		switch s {
		case "esc", "1":
			v.leaveAsk = false
		case "2":
			return v, v.stop()
		}
		return v, nil
	}
	if v.details {
		if s == "esc" || s == "d" {
			v.details = false
		}
		return v, nil
	}
	if s == "esc" && v.busy() {
		v.leaveAsk = true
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
		cmds = append(cmds, v.sync(idx, func() syncResult {
			return syncEntry(ctx, g, cfg, entry, toDefault)
		}))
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
		return "directory exists but is not a git repo"
	}
	origin, err := g.OriginURL(ctx, path)
	if err != nil {
		return "directory has no remote “origin”"
	}
	if !sameRemote(origin, e.SSHURL) && !sameRemote(origin, e.HTTPSURL) {
		return "directory has a different remote than the entry"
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
	return config.Provider{}, errors.New("provider is not (or no longer) in the config")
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
		return syncResult{err: errors.New(reason + "; nothing changed")}
	}
	err = provider.FetchRepo(ctx, g, cfg.WorkDir, p, e)
	if errors.Is(err, git.ErrEmptyRemote) {
		return syncResult{out: outUnchanged}
	}
	if err != nil {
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
// Die durchgeführten Aktionen stehen im Ergebnis, auch bei einem Fehler. Der
// Wechsel eines noch leeren Klons (git.Runner.CheckoutFirstBranch) zählt nicht
// dazu: Es gibt keinen Branch, auf den man zurückwechseln könnte.
//
// Ab dem ersten verändernden Schritt wirkt ein Abbruch von ctx nicht mehr
// (beim Pull erst nach pullGrace), damit gestashte Änderungen nicht liegen
// bleiben. Scheitert ein Schritt nach dem Stashen, siehe undoStash.
func updateEntry(ctx context.Context, g *git.Runner, cfg *config.Config, p config.Provider, e config.Repo, toDefault bool, dec decision) syncResult {
	path := filepath.Join(cfg.WorkDir, e.Dir)
	var res syncResult
	before, err := g.Head(ctx, path)
	if err != nil {
		res.err = err
		return res
	}
	switched, stash := false, "" // stash: Commit des eigenen Stashes
	local := context.WithoutCancel(ctx)
	if before == "" {
		if err := g.CheckoutFirstBranch(local, path); err != nil {
			res.err = err
			return res
		}
	}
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
					if stash, err = g.Stash(local, path); err != nil {
						res.err = err
						return res
					}
					// Ohne Stash (nur Änderungen in Submodulen) gibt es auch
					// nichts zurückzuholen.
					if stash != "" {
						res.actions = append(res.actions, action{kind: actStashed, stash: stash})
					}
				}
			}
		}
		if switched {
			from := cur
			if detached {
				from = before
			}
			if err := g.Checkout(local, path, def); err != nil {
				res.err = err
				if stash != "" {
					undoStash(local, g, path, &res)
				}
				return res
			}
			res.actions = append(res.actions, action{kind: actSwitched, from: from})
		}
	}
	pullCtx, cancel := graceContext(ctx, pullGrace)
	err = provider.PullRepo(pullCtx, g, cfg.WorkDir, p, e)
	cancel()
	if err != nil {
		res.err = err
		switch {
		case stash == "":
		case errors.Is(err, git.ErrConflict) || (dec == decStash && ctx.Err() == nil):
			// Im Konflikt lässt sich nicht zurückwechseln; bei „Stashen“
			// soll der Stash liegen bleiben.
			res.err = fmt.Errorf("%w; %w", err, errStashLeft)
		default:
			undoStash(local, g, path, &res)
		}
		return res
	}
	if stash != "" && dec == decStashPop {
		if err := g.StashPop(local, path, stash); err != nil {
			if errors.Is(err, git.ErrConflict) {
				// Der Stash bleibt liegen; der Nutzer entscheidet über den Konflikt.
				res.ask = &askInfo{conflict: fmt.Errorf("restoring the stash: %w", err)}
				return res
			}
			res.err = fmt.Errorf("%w; %w", err, errStashLeft)
			return res
		}
		res.actions = append(res.actions, action{kind: actStashPopped, stash: stash})
	}
	after, err := g.Head(local, path)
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

// undoStash macht nach einem Fehler (res.err) den Wechsel und den Stash
// rückgängig: Der Nutzer hat seine Änderungen wieder auf dem ursprünglichen
// Branch. Gelingt das nicht, sagt res.err, dass sie noch im Stash liegen.
func undoStash(ctx context.Context, g *git.Runner, path string, res *syncResult) {
	if err := resetEntry(ctx, g, path, res.actions); err != nil {
		res.err = fmt.Errorf("%w; %w; %w", res.err, err, errStashLeft)
		return
	}
	res.actions = nil
	res.err = fmt.Errorf("%w; branch and changes restored", res.err)
}

// listHeight ist die Zahl der Tabellenzeilen, die auf den Bildschirm passen.
func (v *checkoutView) listHeight() int {
	l := newLayout(v.width, v.height)
	if v.blocked != nil || len(v.items) == 0 {
		return l.tableRows(0)
	}
	return l.tableRows(len(v.footer(l)))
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
		return fmt.Sprintf("%d repos in the repo list", len(v.items))
	}
	if v.stopping {
		return "Aborting, finishing the steps that have begun…"
	}
	if v.finished < len(v.items) {
		return fmt.Sprintf("%d of %d done", v.finished, len(v.items))
	}
	if v.resetting {
		return "Resetting…"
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
		return fmt.Sprintf("Aborted and reset: %d repos reset · %d errors while resetting", reset, resetFailed)
	}
	head := "Done"
	if v.aborted || v.stopped {
		head = "Aborted"
	}
	s := fmt.Sprintf("%s: %d cloned · %d updated · %d unchanged", head, cloned, updated, unchanged)
	if skipped > 0 {
		s += fmt.Sprintf(" · %d skipped", skipped)
	}
	if aborted > 0 {
		s += fmt.Sprintf(" · %d not processed", aborted)
	}
	s += fmt.Sprintf(" · %d errors/conflicts", failed)
	return s
}

// errText ist die kurze Fehlermeldung eines Eintrags (ohne Text von git).
func errText(err error) string {
	return safeText(strings.ReplaceAll(err.Error(), "\n", " "))
}

// Tastenleisten der Ansicht. Die Leiste der Übersicht passt in 80 Spalten nur
// gekürzt; die Antworten auf die Nachfrage stehen im Statusbereich.
var (
	keysCheckBack     = []keyHint{{"Esc", "back"}}
	keysCheckLoad     = []keyHint{{"Esc", "abort and go back"}}
	keysCheckOverview = []keyHint{keysMove, {"w", "default branch"}, {"Enter", "update all"}, {"Esc", "back"}}
	keysCheckRun      = []keyHint{keysMove, {"d", "error text"}, {"Esc", "abort and go back"}}
	keysCheckDone     = []keyHint{keysMove, {"d", "error text"}, {"Esc", "back"}}
	keysCheckAsk      = []keyHint{{"1-5", "choose an answer"}, {"Esc", "abort and go back"}}
	keysCheckConflict = []keyHint{{"1", "Report only"}, {"2", "Discard + report"}, {"Esc", "abort and go back"}}
	keysCheckReset    = []keyHint{{"1", "Keep"}, {"2", "Reset"}, {"Esc", "keep and go back"}}
	keysCheckLeave    = []keyHint{{"1", "Continue"}, {"2", "Abort and leave"}, {"Esc", "continue"}}
	keysCheckDetails  = []keyHint{{"Esc/d", "back"}}
)

// keys ist die Tastenleiste der Tabellenansicht im aktuellen Zustand.
func (v *checkoutView) keys() []keyHint {
	switch {
	case v.stopping:
		return nil
	case v.leaveAsk:
		return keysCheckLeave
	case v.resetAsk:
		return keysCheckReset
	case len(v.queue) > 0 && v.items[v.queue[0]].ask.conflict != nil:
		return keysCheckConflict
	case len(v.queue) > 0:
		return keysCheckAsk
	case !v.started:
		return keysCheckOverview
	case v.finished < len(v.items):
		return keysCheckRun
	}
	return keysCheckDone
}

// footer ist der Statusbereich unter der Tabelle: Zusammenfassung, Schalter und
// darunter die Nachfrage bzw. die Fehlermeldung des Eintrags unter dem Cursor
// (eine Zeile, bei Bedarf leer; den ganzen Text zeigt `d`).
func (v *checkoutView) footer(l layout) []string {
	box := "[ ]"
	if v.toDefault {
		box = "[x]"
	}
	f := append(l.textLines(mcDim, v.summary()), l.text(mcBase, box+" Switch to the default branch before updating"))
	ask := func(q string, options ...string) {
		f = append(f, l.textLines(mcWarn, q)...)
		for _, o := range options {
			f = append(f, l.textLines(mcBase, o)...)
		}
	}
	switch {
	case v.leaveAsk:
		ask("? Work is still in progress. Really abort and leave this view?",
			"1 Continue",
			"2 Abort and leave (running clones stop, updates that have begun are finished)")
	case v.resetAsk:
		ask("? Run aborted. What should happen to the repos already processed?",
			"1 Keep (show the summary)",
			"2 Reset (undo branch switches and stashes)",
			"Clones and pulled commits stay in both cases")
	case len(v.queue) > 0:
		it := v.items[v.queue[0]]
		var q string
		var options []string
		if it.ask.conflict != nil {
			q = "? " + safeText(it.label) + " " + safeText(it.entry.Path) + ": conflict while restoring the stash"
			options = []string{"1 Report only (the conflict stays in place)", "2 Discard + report (the conflict is discarded)", "The stash is kept in both cases"}
		} else {
			q = "? " + safeText(it.label) + " " + safeText(it.entry.Path) + ": local changes, currently on “" +
				safeText(it.ask.branch) + "” (default branch: “" + safeText(it.ask.def) + "”)"
			options = []string{"1 Skip · 2 Stash · 3 Stash + restore", "4 Update only · 5 Abort run"}
		}
		if n := len(v.queue) - 1; n > 0 {
			q += fmt.Sprintf(" · %d more waiting", n)
		}
		ask(q, options...)
	default:
		if it := v.items[v.cursor]; it.shownErr() != nil {
			f = append(f, l.text(mcErr, "! "+errText(it.shownErr())))
		} else {
			f = append(f, "")
		}
	}
	return f
}

func (v *checkoutView) View() string {
	const title = "Check out / update"
	l := newLayout(v.width, v.height)

	if v.blocked != nil {
		body := []string{"", l.text(mcErr, "The repo list cannot be read:")}
		for _, s := range strings.Split(v.blocked.Error(), "\n") {
			body = append(body, l.textLines(mcBase, "  "+safeText(s))...)
		}
		body = append(body, "", l.text(mcDim, "Fix the config file and open this view again."))
		return l.render(title, body, keysCheckBack)
	}
	if len(v.items) == 0 {
		body := append([]string{""}, l.textLines(mcBase, "The repo list is empty. Choose repos with “Manage repo list” first.")...)
		return l.render(title, body, keysCheckBack)
	}
	if v.details {
		return v.detailsView(l, title)
	}
	if v.loading {
		return l.render(title, []string{"", l.text(mcBase, "Loading overview…")}, keysCheckLoad)
	}

	rows := make([]tableRow, len(v.items))
	for i, it := range v.items {
		rows[i] = tableRow{cells: []string{safeText(it.entry.Path), safeText(it.label), it.status()}}
	}
	return l.renderTable(title, tableSpec{[]string{"Repo", "Provider", "Status"}, rows, v.cursor, v.offset}, v.footer(l), v.keys())
}

// detailsView zeigt Meldung und git-Text des Eintrags unter dem Cursor. Der
// git-Text erscheint nur hier, auf ausdrücklichen Wunsch (siehe
// git.ExitError.Details).
func (v *checkoutView) detailsView(l layout, title string) string {
	it := v.items[v.cursor]
	body := []string{"", l.text(mcDim, safeText(it.label)+" "+safeText(it.entry.Path))}
	body = append(body, l.textLines(mcErr, "! "+errText(it.shownErr()))...)
	body = append(body, "")
	var ee *git.ExitError
	if errors.As(it.shownErr(), &ee) && strings.TrimSpace(ee.Details()) != "" {
		for _, s := range strings.Split(strings.TrimSpace(ee.Details()), "\n") {
			body = append(body, l.textLines(mcBase, "  "+safeText(s))...)
		}
	} else {
		body = append(body, l.text(mcDim, "  (no output from git)"))
	}
	return l.render(title, body, keysCheckDetails)
}
