package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

// removePhase is the step of the view "Remove repository".
type removePhase int

const (
	remRepos    removePhase = iota // choose a repo from the repo list
	remChecking                    // unsecured work is being determined
	remConfirm                     // prompt before the removal
	remRemoving                    // the removal is in progress
	remResult                      // result
)

// errNotRepo reports a directory that is not a git repo of its own. It is not
// deleted: there would be no way to check whether something would be lost.
var errNotRepo = errors.New("the directory is not a git repo")

// removeRepo is an entry of the repo list.
type removeRepo struct {
	entry   config.Repo
	label   string // label of the provider
	missing bool   // the directory does not exist
}

// removeCheckedMsg carries the unsecured work of repo idx.
type removeCheckedMsg struct {
	idx       int
	unsecured git.Unsecured
	err       error
}

// removedMsg reports the end of the removal of repo idx. delErr: the directory
// could not be deleted (the entry is then kept). saveErr: the entry could not
// be removed from the repo list.
type removedMsg struct {
	idx     int
	delErr  error
	saveErr error
}

// removeView is the view "Remove repository": choose a repo, check for
// unsecured work, and after confirmation delete the directory and remove the
// entry from the repo list.
type removeView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	deleteDir func(path string) error // os.RemoveAll; tests replace it

	ctx    context.Context
	cancel context.CancelFunc
	work   workTracker // the removal in progress

	blocked error // LoadRepos failed: only Esc
	repos   []removeRepo
	phase   removePhase
	repo    int // chosen repo (index in repos)

	unsecured git.Unsecured // result of the check of the chosen repo
	checkErr  error         // the check failed: nothing is deleted
	removed   *removedMsg   // result of the removal (only on an error)
	notice    string        // success message in the repo selection, until the next key press

	cursor, offset int
	width, height  int
}

func newRemoveView(cfg *config.Config, id viewID) *removeView {
	ctx, cancel := context.WithCancel(context.Background())
	v := &removeView{id: id, cfg: cfg, git: git.New(), deleteDir: os.RemoveAll, ctx: ctx, cancel: cancel, width: 80, height: 24}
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
		_, err := os.Lstat(filepath.Join(cfg.WorkDir, r.Dir))
		v.repos = append(v.repos, removeRepo{entry: r, label: label, missing: errors.Is(err, os.ErrNotExist)})
	}
	return v
}

func (v *removeView) Init() tea.Cmd { return nil }

// Close cancels the check in progress; a removal that has begun goes on (see
// Wait). The menu calls it when the view is left and before quitting.
func (v *removeView) Close() {
	v.work.close()
	v.cancel()
}

// Wait waits after Close until a removal that has begun is finished, and
// returns a note if it failed and the view has not shown that (see Run).
func (v *removeView) Wait() []string { return v.work.wait() }

func (v *removeView) leave() (tea.Model, tea.Cmd) { return v, backCmd(v.id) }

func (v *removeView) path() string {
	return filepath.Join(v.cfg.WorkDir, v.repos[v.repo].entry.Dir)
}

func (v *removeView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := v.update(msg)
	// The status area changes its height with the step.
	v.scroll()
	return m, cmd
}

func (v *removeView) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
	case removeCheckedMsg:
		// Result of a repo the user has left in the meantime.
		if v.phase != remChecking || msg.idx != v.repo {
			return v, nil
		}
		v.unsecured, v.checkErr = msg.unsecured, msg.err
		v.phase = remConfirm
	case removedMsg:
		if v.phase != remRemoving || msg.idx != v.repo {
			return v, nil
		}
		if msg.delErr != nil || msg.saveErr != nil {
			if v.ctx.Err() == nil {
				v.work.settle(msg.idx) // the view shows it now
			}
			v.removed = &msg
			v.phase = remResult
			return v, nil
		}
		// Success: straight back to the selection without the removed entry.
		v.notice = safeText(v.repos[v.repo].entry.Path) + " removed"
		v.repos = append(v.repos[:v.repo], v.repos[v.repo+1:]...)
		v.toRepos()
	case tea.KeyMsg:
		return v.key(msg.String())
	}
	return v, nil
}

func (v *removeView) key(s string) (tea.Model, tea.Cmd) {
	v.notice = ""
	if v.blocked != nil {
		if s == "esc" {
			return v.leave()
		}
		return v, nil
	}
	switch v.phase {
	case remRepos:
		return v.keyRepos(s)
	case remChecking:
		if s == "esc" {
			v.toRepos()
		}
	case remConfirm:
		switch {
		case s == "esc" || s == "2" || (s == "enter" && v.checkErr != nil):
			v.toRepos()
		case s == "1" && v.checkErr == nil:
			return v, v.remove()
		}
	case remResult:
		if s == "esc" {
			v.toRepos()
		}
	}
	return v, nil
}

// toRepos returns to the repo selection. The cursor stays at index v.repo, that
// is, on the neighbour of a removed entry, and within the list.
func (v *removeView) toRepos() {
	v.phase = remRepos
	v.unsecured, v.checkErr, v.removed = git.Unsecured{}, nil, nil
	v.cursor = v.repo
	if v.cursor >= len(v.repos) {
		v.cursor = len(v.repos) - 1
	}
	if v.cursor < 0 {
		v.cursor = 0
	}
	v.offset = 0
	v.scroll()
}

func (v *removeView) keyRepos(s string) (tea.Model, tea.Cmd) {
	switch s {
	case "esc":
		return v.leave()
	case "enter":
		if len(v.repos) == 0 {
			return v, nil
		}
		v.repo = v.cursor
		if v.repos[v.repo].missing {
			v.phase = remConfirm // nothing to check
			return v, nil
		}
		v.phase = remChecking
		idx, path, ctx, g := v.repo, v.path(), v.ctx, v.git
		return v, wrapCmd(v.id, func() tea.Msg {
			// Without its own .git, git would find a repo further up.
			if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
				return removeCheckedMsg{idx: idx, err: errNotRepo}
			}
			u, err := g.UnsecuredWork(ctx, path)
			return removeCheckedMsg{idx: idx, unsecured: u, err: err}
		})
	case "up", "k":
		if v.cursor > 0 {
			v.cursor--
		}
	case "down", "j":
		if v.cursor < len(v.repos)-1 {
			v.cursor++
		}
	}
	v.scroll()
	return v, nil
}

// remove deletes the directory (if it exists) and then removes the entry from
// the repo list. If the deletion fails, the entry is kept. Once begun, it is
// finished even if the program quits; after Close it does not begin any more.
func (v *removeView) remove() tea.Cmd {
	v.phase = remRemoving
	idx, r, path, workDir := v.repo, v.repos[v.repo], v.path(), v.cfg.WorkDir
	deleteDir := v.deleteDir
	return wrapCmd(v.id, func() tea.Msg {
		if !v.work.begin() {
			return nil
		}
		defer v.work.end("")
		msg := removedMsg{idx: idx}
		if !r.missing {
			msg.delErr = deleteDir(path)
		}
		if msg.delErr == nil {
			msg.saveErr = removeEntry(workDir, r.entry)
		}
		// Held until the view shows the error: the program may end before the
		// result reaches the view.
		if note := msg.note(r); note != "" {
			v.work.hold(idx, note)
		}
		return msg
	})
}

// note describes the failed step of the removal of r for the terminal, "" if
// the removal succeeded.
func (m removedMsg) note(r removeRepo) string {
	name := safeText(r.entry.Path)
	switch {
	case m.delErr != nil:
		return name + ": the directory could not be deleted: " + errText(m.delErr) + "; the entry stays in the repo list"
	case m.saveErr != nil && r.missing:
		return name + ": the entry could not be removed from the repo list: " + errText(m.saveErr)
	case m.saveErr != nil:
		return name + ": the directory was deleted, but the entry could not be removed from the repo list: " + errText(m.saveErr)
	}
	return ""
}

// removeEntry removes entry from the repo list in the start directory.
func removeEntry(workDir string, entry config.Repo) error {
	repos, err := config.LoadRepos(workDir)
	if err != nil {
		return err
	}
	kept := repos[:0]
	for _, r := range repos {
		if r != entry {
			kept = append(kept, r)
		}
	}
	return config.SaveRepos(workDir, kept)
}

// listHeight is the number of table rows that fit on the screen. The status
// area below the table has a different height in each step.
func (v *removeView) listHeight() int {
	l := newLayout(v.width, v.height)
	footer, _ := v.footer(l)
	return l.tableRows(len(footer))
}

func (v *removeView) scroll() {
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

func commits(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", n)
}

// Key bars of the view.
var (
	keysRemBack   = []keyHint{{"Esc", "back"}}
	keysRemRepos  = []keyHint{keysMove, {"Enter", "remove repo"}, {"Esc", "back"}}
	keysRemCheck  = []keyHint{{"Esc", "abort and go back"}}
	keysRemAsk    = []keyHint{{"1", "Remove"}, {"2", "Cancel"}, {"Esc", "Cancel"}}
	keysRemResult = []keyHint{{"Esc", "back to the repo selection"}}
)

func (v *removeView) View() string {
	const title = "Remove repository"
	l := newLayout(v.width, v.height)

	if v.blocked != nil {
		body := []string{"", l.text(mcErr, "The repo list cannot be read:")}
		for _, s := range strings.Split(v.blocked.Error(), "\n") {
			body = append(body, l.textLines(mcBase, "  "+safeText(s))...)
		}
		body = append(body, "", l.text(mcDim, "Fix the config file and open this view again."))
		return l.render(title, body, keysRemBack)
	}
	if len(v.repos) == 0 {
		body := []string{"", l.text(mcBase, "The repo list is empty.")}
		if v.notice != "" {
			body = append(body, "", l.text(mcBase, v.notice))
		}
		return l.render(title, body, keysRemBack)
	}

	// The selection stays visible in all steps; the cursor is on the chosen
	// repo.
	rows := make([]tableRow, len(v.repos))
	for i, r := range v.repos {
		status := "checked out"
		if r.missing {
			status = "not checked out"
		}
		rows[i] = tableRow{cells: []string{safeText(r.entry.Path), safeText(r.label), status}}
	}
	footer, keys := v.footer(l)
	return l.renderTable(title, tableSpec{[]string{"Repo", "Provider", "Status"}, rows, v.cursor, v.offset}, footer, keys)
}

// footer returns the status area below the table and the key bar of the current
// step.
func (v *removeView) footer(l layout) ([]string, []keyHint) {
	if v.phase == remRepos {
		footer := []string{l.text(mcDim, fmt.Sprintf("Choose a repo (%d in the repo list)", len(v.repos)))}
		if v.notice != "" {
			footer = append(footer, l.text(mcBase, v.notice))
		}
		return footer, keysRemRepos
	}
	r := v.repos[v.repo]
	footer := []string{l.text(mcDim, safeText(r.label)+" "+safeText(r.entry.Path))}
	switch v.phase {
	case remChecking:
		return append(footer, l.text(mcBase, "Checking for unsecured work…")), keysRemCheck
	case remConfirm:
		return v.confirmFooter(l, footer, r)
	case remRemoving:
		return append(footer, l.text(mcBase, "Removing…")), nil
	}
	return v.resultFooter(l, footer, r)
}

// confirmFooter adds the prompt, and for unsecured work a warning on a red
// background and a list. If not all branches fit into the status area, the list
// is shortened; the prompt stays visible.
func (v *removeView) confirmFooter(l layout, footer []string, r removeRepo) ([]string, []keyHint) {
	if v.checkErr != nil {
		footer = append(footer, l.textLines(mcErr, "! Unsecured work cannot be checked: "+errText(v.checkErr))...)
		return append(footer, l.text(mcBase, "The repo will not be removed.")), keysRemBack
	}
	if r.missing {
		footer = append(footer, l.text(mcBase, "The directory "+safeText(r.entry.Dir)+" does not exist."))
	}
	question := "? Delete directory " + safeText(r.entry.Dir) + " and remove " + safeText(r.entry.Path) + " from the repo list?"
	if r.missing {
		question = "? Remove entry " + safeText(r.entry.Path) + " from the repo list?"
	}
	ask := l.textLines(mcWarn, question)

	if v.unsecured.Any() {
		footer = append(footer, l.text(mcErr, "! Warning: removing this repo loses unsecured work!"))
		if v.unsecured.Changes {
			footer = append(footer, l.text(mcErr, "  - uncommitted changes (including new, untracked files)"))
		}
		if n := v.unsecured.Detached; n > 0 {
			footer = append(footer, l.text(mcErr, "  - detached HEAD: "+commits(n)+" not in any branch"))
		}
		brs := v.unsecured.Branches
		shown := len(brs)
		if avail := l.maxFooter() - len(footer) - len(ask); shown > avail {
			shown = max(avail-1, 0)
		}
		for _, br := range brs[:shown] {
			if br.NoUpstream {
				footer = append(footer, l.text(mcErr, "  - branch "+safeText(br.Name)+": "+commits(br.Ahead)+" not in any remote branch (no upstream)"))
			} else {
				footer = append(footer, l.text(mcErr, "  - branch "+safeText(br.Name)+": "+commits(br.Ahead)+" ahead of the upstream"))
			}
		}
		if shown < len(brs) {
			footer = append(footer, l.text(mcErr, fmt.Sprintf("  - … and %d more branches with unpushed commits", len(brs)-shown)))
		}
	}
	return append(footer, ask...), keysRemAsk
}

// resultFooter adds the error from the removal; a success shows no result view,
// but the selection with a message.
func (v *removeView) resultFooter(l layout, footer []string, r removeRepo) ([]string, []keyHint) {
	res := v.removed
	switch {
	case res.delErr != nil:
		footer = append(footer, l.textLines(mcErr, "! The directory could not be deleted: "+errText(res.delErr))...)
		footer = append(footer, l.text(mcBase, "The entry stays in the repo list."))
	case res.saveErr != nil:
		if !r.missing {
			footer = append(footer, l.text(mcBase, "The directory was deleted."))
		}
		footer = append(footer, l.textLines(mcErr, "! The entry could not be removed from the repo list: "+errText(res.saveErr))...)
	}
	return footer, keysRemResult
}
