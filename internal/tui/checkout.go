package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
	"checkout-cli/internal/provider"
)

// maxParallel is the number of repos that are processed at the same time. The
// others wait.
const maxParallel = 8

// outcome is the result of a repo that was processed successfully.
type outcome int

const (
	outCloned outcome = iota + 1
	outUpdated
	outUnchanged
	outSkipped // prompt: Skip
	outAborted // run aborted before the repo was processed
)

// decision is the answer to the prompt about local changes.
type decision int

const (
	decNone       decision = iota // no answer (yet)
	decSkip                       // Skip: the repo stays unchanged
	decStash                      // Stash: stash, switch, update
	decStashPop                   // Stash + restore: like decStash, then `stash pop`
	decUpdateOnly                 // Update only: do not switch, update on the current branch
	decAbort                      // Abort run: abort the whole run
)

// actionKind is the kind of an action the tool has carried out in a repo. The
// log (checkoutItem.actions) is the basis for the reset after an abort.
type actionKind int

const (
	actSwitched    actionKind = iota + 1 // branch switched; from is the previous branch (the commit for a detached HEAD)
	actStashed                           // changes stashed (`git stash`)
	actStashPopped                       // stash restored (`git stash pop`)
)

// action is an action carried out in a repo.
type action struct {
	kind  actionKind
	from  string
	stash string // for actStashed and actStashPopped: commit of the stash
}

// errStashLeft is added to an error after which the user's changes are still in
// the stash.
var errStashLeft = errors.New("the changes are still in the stash (git stash list)")

// errDiscarded is added to the conflict the user has answered with "Discard +
// report", once it is discarded.
var errDiscarded = errors.New("conflict discarded")

// errResetStopped reports a repo that was not reset any more because the view
// was left.
var errResetStopped = errors.New("not reset because of the abort")

// pullGrace is the time a pull in progress still gets after an abort: ending it
// immediately could leave a half-finished rebase behind. Tests shorten it.
var pullGrace = 10 * time.Second

// graceContext returns a context that only ends d after ctx.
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

// workTracker counts work in progress, so that the program can wait for it
// before it ends (Ctrl+C). notes are notes on repos whose result nobody sees
// any more after closing. open are the notes on entries whose question about a
// conflict the user has not dealt with yet, or whose failed removal the view has
// not shown yet; they are held here and not derived
// from the queue, because a result may not have reached the view when the
// program ends.
type workTracker struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	closed bool
	notes  []string
	open   map[int]string // by index of the entry
}

// begin registers work; false if the view is already closed.
func (w *workTracker) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	w.wg.Add(1)
	return true
}

// end signs work off; note ("" for none) is a note for the user.
func (w *workTracker) end(note string) {
	w.mu.Lock()
	if w.closed && note != "" {
		w.notes = append(w.notes, note)
	}
	w.mu.Unlock()
	w.wg.Done()
}

// hold keeps note for entry idx until settle.
func (w *workTracker) hold(idx int, note string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.open == nil {
		w.open = map[int]string{}
	}
	w.open[idx] = note
}

// settle drops the note held for entry idx.
func (w *workTracker) settle(idx int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.open, idx)
}

// wait waits for work in progress and returns all notes.
func (w *workTracker) wait() []string {
	w.wg.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	notes := slices.Clone(w.notes)
	for _, idx := range slices.Sorted(maps.Keys(w.open)) {
		notes = append(notes, w.open[idx])
	}
	return notes
}

func (w *workTracker) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

// askInfo describes the prompt for a repo. Without conflict it is about the
// local changes: branch (display text) and default branch. With conflict it is
// the question about a conflict during `stash pop`; conflict is then the error
// the entry ends with.
type askInfo struct {
	branch, def string
	conflict    error
}

// itemState is the processing state of an entry.
type itemState int

const (
	stateIdle    itemState = iota // not started yet (overview)
	stateWaiting                  // started, waits for a free slot
	stateAsking                   // waits for the user's answer
	stateRunning
	stateDone
	stateFailed
)

// repoInfo is the local state of an entry for the overview.
type repoInfo struct {
	exists  bool // directory <start directory>/<dir> exists
	isRepo  bool // ... and contains a git repo
	branch  string
	changes bool // local changes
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

// checkoutItem is a row of the view: an entry of the repo list.
type checkoutItem struct {
	entry config.Repo
	label string // label of the provider
	info  repoInfo
	state itemState
	out   outcome
	note  string // why there was nothing to pull, "" otherwise
	err   error

	actions []action // actions carried out, in chronological order
	ask     *askInfo // only in the state stateAsking

	reset    bool  // reset after the abort
	resetErr error // the reset failed
}

// shownErr is the error the view shows for the entry: first the one from the
// reset, otherwise the one from processing.
func (it checkoutItem) shownErr() error {
	if it.resetErr != nil {
		return it.resetErr
	}
	return it.err
}

// status is the text of the status column during and after the run.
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
		note := ""
		if it.note != "" {
			note = " · " + it.note
		}
		switch it.out {
		case outCloned:
			return "cloned"
		case outUpdated:
			return "updated" + note
		case outSkipped:
			return "skipped"
		case outAborted:
			return "aborted"
		}
		return "unchanged" + note
	}
	return it.info.text()
}

// infoMsg carries the overview of all entries.
type infoMsg struct{ infos []repoInfo }

// syncResult is the result of one step of work on an entry. If ask is set, the
// entry is not finished yet: the user has to decide.
type syncResult struct {
	out     outcome
	note    string // see checkoutItem.note
	actions []action
	ask     *askInfo
	err     error
}

// leftover returns the error if the repo was left in a state the user has to
// take care of (changes in the stash, conflict, remains of a stopped pull or of
// a clone), otherwise nil. A conflict discarded on request is not one of them:
// the user has already dealt with it.
func (r syncResult) leftover() error {
	if r.ask != nil {
		return r.ask.conflict
	}
	if errors.Is(r.err, errDiscarded) {
		return nil
	}
	for _, left := range []error{errStashLeft, git.ErrConflict, git.ErrPullStopped, git.ErrPartialClone} {
		if errors.Is(r.err, left) {
			return r.err
		}
	}
	return nil
}

// syncDoneMsg reports the end of one step of work on entry idx.
type syncDoneMsg struct {
	idx int
	syncResult
}

// resetDoneMsg reports the end of the reset. errs contains the errors per
// entry; entries without actions and without errors are not included.
type resetDoneMsg struct{ errs map[int]error }

// checkoutView is the view "Check out / update".
type checkoutView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	ctx    context.Context
	cancel context.CancelFunc

	blocked   error // LoadRepos failed: only Esc
	loading   bool  // the overview is being loaded
	started   bool  // Enter was pressed
	toDefault bool  // toggle: switch to the default branch before updating
	aborted   bool  // the user has aborted the run
	resetAsk  bool  // after the abort: the question Keep / Reset is open
	resetting bool  // the reset is in progress
	resetDone bool  // the reset is finished
	leaveAsk  bool  // Esc while work is in progress: the question Continue / Abort and leave is open
	stopping  bool  // abort confirmed, steps in progress are still finishing
	stopped   bool  // aborted, the view stays open because of a note
	kept      int   // entry in which the abort left something behind that the user has to know about, -1 for none
	queue     []int // entries waiting for an answer (the first one is asked)
	items     []checkoutItem
	next      int  // next entry to be started
	running   int  // number of entries in progress
	finished  int  // number of finished entries (including those with errors)
	details   bool // detail view of the entry under the cursor
	cursor    int
	offset    int

	work workTracker

	width, height int
}

func newCheckoutView(cfg *config.Config, id viewID) *checkoutView {
	ctx, cancel := context.WithCancel(context.Background())
	v := &checkoutView{id: id, cfg: cfg, git: git.New(), ctx: ctx, cancel: cancel, kept: -1, width: 80, height: 24}
	repos, err := config.LoadRepos(cfg.WorkDir)
	if err != nil {
		v.blocked = err
		return v
	}
	labels := configLabels(cfg)
	for _, r := range repos {
		v.items = append(v.items, checkoutItem{entry: r, label: labels.of(r.Provider)})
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

// Close stops work in progress. The menu calls it when the view is left and
// before quitting.
func (v *checkoutView) Close() {
	v.work.close()
	v.cancel()
}

// Wait waits after Close until steps that have begun have ended cleanly, and
// returns notes on repos in which something was left behind (see Run), also for
// questions about a conflict that are still open.
func (v *checkoutView) Wait() []string { return v.work.wait() }

// sync carries out the step of work f on entry idx and reports its result.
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
		if res.ask != nil && res.ask.conflict != nil {
			v.work.hold(idx, note+"; the conflict stays in place; "+errText(errStashLeft))
			note = ""
		}
		v.work.end(note)
		return syncDoneMsg{idx: idx, syncResult: res}
	}
}

// busy reports whether repos are being worked on.
func (v *checkoutView) busy() bool { return v.running > 0 || v.resetting }

func (v *checkoutView) leave() (tea.Model, tea.Cmd) { return v, backCmd(v.id) }

// Update handles the message and then keeps the cursor visible: the height of
// the status area depends on the state (prompts).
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
		it.note = msg.note
		v.running--
		if v.stopping {
			if err := msg.leftover(); err != nil {
				// A question the user has never seen takes precedence.
				if v.kept < 0 || msg.ask != nil {
					v.kept = msg.idx
				}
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
				if v.kept < 0 {
					v.kept = i
				}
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

// askReset asks the question Keep / Reset after an abort, as soon as no entry
// is in progress any more and no question is open: only then is it certain what
// has to be reset.
func (v *checkoutView) askReset() {
	if v.aborted && !v.stopping && !v.stopped && v.running == 0 && len(v.queue) == 0 && !v.resetDone && !v.resetting {
		v.resetAsk = true
	}
}

// dropPending ends all entries that are not being worked on yet: the waiting
// ones and those with an open question. A question about a conflict ends like
// "Report only"; kept is then the last one in the queue, because the user may
// have seen only the first one.
func (v *checkoutView) dropPending() {
	v.next = len(v.items)
	for _, i := range v.queue {
		if c := v.items[i].ask.conflict; c != nil {
			v.finish(i, outUpdated, c)
			v.kept = i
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

// stop aborts the run and drops the open questions. Steps that have begun still
// end cleanly; only then does stopDone leave the view.
func (v *checkoutView) stop() tea.Cmd {
	v.leaveAsk, v.resetAsk = false, false
	v.stopping, v.kept = true, -1
	v.cancel()
	v.dropPending()
	return v.stopDone()
}

// leaveQuestion handles Esc on a question while nothing is in progress. The
// user has seen the visible question, but not the ones waiting behind it: if one
// of them is about a conflict, the view stays open and shows it.
func (v *checkoutView) leaveQuestion() (tea.Model, tea.Cmd) {
	for _, i := range v.queue[1:] {
		if v.items[i].ask.conflict != nil {
			return v, v.stop()
		}
	}
	return v.leave()
}

// stopDone leaves the view as soon as nothing is in progress any more after
// stop. If something was left behind in a repo (stash, conflict, rebase), the
// view stays open and shows it. Conflicts answered before do not count.
func (v *checkoutView) stopDone() tea.Cmd {
	if v.busy() {
		return nil
	}
	v.stopping = false
	if v.kept < 0 {
		return backCmd(v.id)
	}
	v.stopped, v.cursor = true, v.kept
	for i := range v.items {
		v.work.settle(i) // the view shows it now
	}
	return nil
}

// resetAll undoes the branch switches and stashes of all entries.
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
				// A repo that has been started is finished even after an abort.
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

// resetEntry undoes the actions of a repo in reverse order. It stops for this
// repo at the first error.
func resetEntry(ctx context.Context, g *git.Runner, path string, actions []action) error {
	popped, again := false, "" // restored stash and its replacement that was stashed again
	for i := len(actions) - 1; i >= 0; i-- {
		a := actions[i]
		switch a.kind {
		case actStashPopped:
			// Put the restored changes back into the stash.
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
				// There was nothing left to stash on the other branch (already
				// contained there): apply the original stash commit.
				err = g.StashApply(ctx, path, a.stash)
			}
			if err != nil {
				return fmt.Errorf("reset (restoring the stash): %w", err)
			}
		}
	}
	return nil
}

// finish ends entry idx with the result out or the error err. During an abort
// the note on an open conflict is held until stopDone shows it.
func (v *checkoutView) finish(idx int, out outcome, err error) {
	it := &v.items[idx]
	it.out, it.err, it.ask = out, err, nil
	it.state = stateDone
	if err != nil {
		it.state = stateFailed
	}
	v.finished++
	if !v.stopping {
		v.work.settle(idx)
	}
}

// answer handles the answer dec to the prompt for the first entry in the queue.
func (v *checkoutView) answer(dec decision) (tea.Model, tea.Cmd) {
	idx := v.queue[0]
	v.queue = v.queue[1:]
	if dec == decAbort {
		// Entries in progress are finished, nothing new is started.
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

// answerConflict handles the answer to the question about the conflict during
// `stash pop` for the first entry in the queue: "Report only" (the conflict
// stays in place) or, with discard, "Discard + report". The stash is kept in
// both cases.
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
	v.work.settle(idx)
	v.running++
	path, ctx, g := filepath.Join(v.cfg.WorkDir, it.entry.Dir), v.ctx, v.git
	return v, wrapCmd(v.id, v.sync(idx, func() syncResult {
		res := syncResult{out: outUpdated, err: fmt.Errorf("%w; %w", cerr, errDiscarded)}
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
			return v.leaveQuestion()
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
			return v.leaveQuestion()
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

// launch starts waiting entries until maxParallel are in progress.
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

// loadInfo determines the local state of entry e.
func loadInfo(ctx context.Context, g *git.Runner, workDir string, e config.Repo) repoInfo {
	path := filepath.Join(workDir, e.Dir)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return repoInfo{}
	}
	info := repoInfo{exists: true}
	// Without its own .git, git would find a repo further up.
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

// cloneProblem returns the reason why the existing directory path is not a
// clone of the repo e, otherwise "". The message contains no URL.
func cloneProblem(ctx context.Context, g *git.Runner, path string, e config.Repo) string {
	// Without its own .git, git would find a repo further up.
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

// findProvider returns the provider of entry e from the config.
func findProvider(cfg *config.Config, e config.Repo) (config.Provider, error) {
	for _, p := range cfg.Providers {
		if p.Name == e.Provider {
			return p, nil
		}
	}
	return config.Provider{}, errors.New("provider is not (or no longer) in the config")
}

// syncEntry clones entry e (if the directory is missing) or fetches and updates
// it (see updateEntry). If the directory is not a clone of the repo, it stays
// unchanged and the result is an error. If the user's answer is needed, the
// result carries ask; resumeEntry then continues.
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

// resumeEntry continues the work on an entry that has already been fetched,
// after the user's answer dec.
func resumeEntry(ctx context.Context, g *git.Runner, cfg *config.Config, e config.Repo, toDefault bool, dec decision) syncResult {
	p, err := findProvider(cfg, e)
	if err != nil {
		return syncResult{err: err}
	}
	return updateEntry(ctx, g, cfg, p, e, toDefault, dec)
}

// updateEntry updates the existing clone of e with `pull --rebase --autostash`.
// If toDefault is set and the repo is on another branch (or detached), it first
// switches to the default branch. If the repo has local changes at that point,
// the tool asks (result with ask, as long as dec is decNone), and dec
// determines what happens next: Skip, Stash (the stash is kept), Stash +
// restore, or Update only (on the current branch). The actions carried out are
// in the result, even on an error. The switch of a clone that is still empty
// (git.Runner.CheckoutFirstBranch) is not among them: there is no branch to
// switch back to. If the branch has nothing to pull (no upstream, or it is gone
// on the remote), the rest continues as after a pull and the result carries a
// note.
//
// From the first step that changes something, cancelling ctx no longer has an
// effect (for the pull only after pullGrace), so that stashed changes are not
// left behind. If a step fails after stashing, see undoStash.
func updateEntry(ctx context.Context, g *git.Runner, cfg *config.Config, p config.Provider, e config.Repo, toDefault bool, dec decision) syncResult {
	path := filepath.Join(cfg.WorkDir, e.Dir)
	var res syncResult
	before, err := g.Head(ctx, path)
	if err != nil {
		res.err = err
		return res
	}
	switched, stash := false, "" // stash: commit of the tool's own stash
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
					// Without a stash (only changes in submodules) there is
					// nothing to restore either.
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
	note := ""
	switch {
	case errors.Is(err, git.ErrNoUpstream):
		note, err = "branch has no upstream", nil
	case errors.Is(err, git.ErrUpstreamGone):
		note, err = "upstream branch is gone", nil
	}
	if err != nil {
		res.err = err
		switch {
		case stash == "":
		case errors.Is(err, git.ErrConflict), errors.Is(err, git.ErrPullStopped), dec == decStash && ctx.Err() == nil:
			// In a conflict it is not possible to switch back, and the rebase of
			// a stopped pull must not stay open behind the user's back; with
			// "Stash" the stash should be kept.
			res.err = fmt.Errorf("%w; %w", err, errStashLeft)
		default:
			undoStash(local, g, path, &res)
		}
		return res
	}
	if stash != "" && dec == decStashPop {
		if err := g.StashPop(local, path, stash); err != nil {
			if errors.Is(err, git.ErrConflict) {
				// The stash is kept; the user decides about the conflict.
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
	res.out, res.note = outUnchanged, note
	if switched || after != before {
		res.out = outUpdated
	}
	return res
}

// undoStash undoes the switch and the stash after an error (res.err): the user
// has their changes back on the original branch. If that fails, res.err says
// that they are still in the stash.
func undoStash(ctx context.Context, g *git.Runner, path string, res *syncResult) {
	if err := resetEntry(ctx, g, path, res.actions); err != nil {
		res.err = fmt.Errorf("%w; %w; %w", res.err, err, errStashLeft)
		return
	}
	res.actions = nil
	res.err = fmt.Errorf("%w; branch and changes restored", res.err)
}

// listHeight is the number of table rows that fit on the screen.
func (v *checkoutView) listHeight() int {
	l := newLayout(v.width, v.height)
	if v.blocked != nil || len(v.items) == 0 {
		return l.tableRows(0)
	}
	return l.tableRows(len(v.footer(l)))
}

func (v *checkoutView) scroll() {
	v.offset = scrollOffset(v.cursor, v.offset, v.listHeight())
}

// summary is the status line below the table.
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
		// The results of processing are still shown in the rows.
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

// errText is the short error message of an entry (without text from git).
func errText(err error) string {
	return safeText(strings.ReplaceAll(err.Error(), "\n", " "))
}

// Key bars of the view. The bar of the overview fits into 80 columns only in
// shortened form; the answers to the prompt are in the status area.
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

// keys is the key bar of the table view in the current state.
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

// footer is the status area below the table: summary, toggle and, below them,
// the prompt or the error message of the entry under the cursor (one line,
// empty if there is none; `d` shows the whole text). If the view stays open after
// an abort, the message is wrapped instead: it says how to get the changes back.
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
		if it := v.items[v.cursor]; it.shownErr() != nil && v.stopped {
			f = append(f, l.textLines(mcErr, "! "+errText(it.shownErr()))...)
		} else if it.shownErr() != nil {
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
		return l.blockedScreen(title, v.blocked)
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

// detailsView shows the message and git's text for the entry under the cursor.
// The text from git appears only here, when the user explicitly asks for it
// (see git.ExitError.Details).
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
