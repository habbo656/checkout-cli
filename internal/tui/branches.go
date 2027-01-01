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

// branchPhase is the step of the view "Manage branches".
type branchPhase int

const (
	phaseRepos    branchPhase = iota // choose a repo from the repo list
	phaseLoading                     // the repo's branches are being loaded
	phaseBranches                    // check branches
	phaseConfirm                     // prompt before deleting
	phaseDeleting                    // deleting is in progress
	phaseResult                      // result per branch
)

// branchRepo is a checked-out repo of the repo list.
type branchRepo struct {
	entry config.Repo
	label string // label of the provider

	counted  bool  // the branch count is loaded (or failed)
	count    int   // local branches without protected ones
	countErr error // the count could not be determined
}

// branchItem is a local branch. protect gives the reason why it is protected
// ("" = can be deleted).
type branchItem struct {
	name    string
	protect string
	checked bool
}

// branchResult is the result of deleting a branch.
type branchResult struct {
	name string
	err  error
}

// branchesLoadedMsg carries the branches of repo idx. detached is set if the
// repo is not on any branch.
type branchesLoadedMsg struct {
	idx      int
	items    []branchItem
	detached bool
	err      error
}

// branchCountMsg carries the number of deletable branches of repo idx. refresh
// is set if only this repo was reloaded (after deleting).
type branchCountMsg struct {
	idx     int
	count   int
	err     error
	refresh bool
}

// branchesDeletedMsg reports the end of deleting.
type branchesDeletedMsg struct{ results []branchResult }

// branchesView is the view "Manage branches": choose a repo, check merged local
// branches and delete them with `git branch -d`.
type branchesView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	ctx    context.Context
	cancel context.CancelFunc

	blocked error // LoadRepos failed: only Esc
	repos   []branchRepo
	phase   branchPhase
	repo    int // chosen repo (index in repos)

	items    []branchItem   // branches of the chosen repo
	detached bool           // the repo is not on any branch
	loadErr  error          // the branches could not be loaded
	results  []branchResult // result of deleting

	cursor     int
	offset     int
	repoCursor int // remembered cursor of the repo selection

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
		// Without its own .git, git would find a repo further up.
		if _, err := os.Stat(filepath.Join(cfg.WorkDir, r.Dir, ".git")); err != nil {
			continue
		}
		label, ok := labels[r.Provider]
		if !ok {
			label = "(unknown provider)"
		}
		v.repos = append(v.repos, branchRepo{entry: r, label: label})
	}
	return v
}

// Init loads the repos' branch counts one after the other in the background.
func (v *branchesView) Init() tea.Cmd { return v.countCmd(0, false) }

// countCmd loads the branch count of repo idx; nil if there is no such repo any
// more. With refresh, the result does not trigger another repo.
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

// Close stops work in progress. The menu calls it when the view is left and
// before quitting.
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
		// Result of a repo the user has left in the meantime.
		if v.phase != phaseLoading || msg.idx != v.repo {
			return v, nil
		}
		v.items, v.detached, v.loadErr = msg.items, msg.detached, msg.err
		v.phase = phaseBranches
	case branchesDeletedMsg:
		v.results = msg.results
		v.phase = phaseResult
		v.cursor, v.offset = 0, 0
		// Only the repo in which branches were deleted gets a new count.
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

// move moves the cursor in a list with n rows.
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

// toRepos returns to the repo selection.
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

// checked is the number of checked branches.
func (v *branchesView) checked() int {
	n := 0
	for _, it := range v.items {
		if it.checked {
			n++
		}
	}
	return n
}

// deleteChecked deletes the checked branches one after the other with `git
// branch -d`; an error does not stop the others.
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

// loadBranches reads the branches of path and marks the current branch and the
// default branch as protected. If the default branch cannot be determined, that
// is an error: without it, it could not be protected.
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
			it.protect = "default branch, current branch"
		case name == def:
			it.protect = "default branch"
		case name == cur:
			it.protect = "current branch"
		}
		msg.items = append(msg.items, it)
	}
	return msg
}

// countText is how the branch count is shown in the repo selection.
func (r branchRepo) countText() string {
	switch {
	case !r.counted:
		return "…"
	case r.countErr != nil:
		return "Count unknown: " + errText(r.countErr)
	}
	return strconv.Itoa(r.count)
}

// Lines below the table in the phases (see View).
const (
	reposFooter    = 1 // "Choose a repo …"
	branchesFooter = 4 // repo, counter, prompt, note
	resultFooter   = 2 // repo, summary
)

// listHeight is the number of table rows that fit on the screen.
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
	keysBack   = []keyHint{{"Esc", "back"}}
	keysMove   = keyHint{"↑↓/jk", "move"}
	keysRepos  = []keyHint{keysMove, {"Enter", "show branches"}, {"Esc", "back"}}
	keysLoad   = []keyHint{{"Esc", "abort and go back"}}
	keysList   = []keyHint{keysMove, {"Space", "check/uncheck"}, {"Enter", "delete selected"}, {"Esc", "back"}}
	keysAsk    = []keyHint{{"1", "Delete"}, {"2", "Cancel"}, {"Esc", "Cancel"}}
	keysResult = []keyHint{keysMove, {"Esc", "back to the repo selection"}}
)

func (v *branchesView) View() string {
	const title = "Manage branches"
	l := newLayout(v.width, v.height)

	if v.blocked != nil {
		body := []string{"", l.text(mcErr, "The repo list cannot be read:")}
		for _, s := range strings.Split(v.blocked.Error(), "\n") {
			body = append(body, l.text(mcBase, "  "+safeText(s)))
		}
		body = append(body, "", l.text(mcDim, "Fix the config file and open this view again."))
		return l.render(title, body, keysBack)
	}

	switch v.phase {
	case phaseRepos:
		if len(v.repos) == 0 {
			return l.render(title, []string{
				"",
				l.text(mcBase, "No repo in the repo list is checked out. Use “Check out / update” first."),
			}, keysBack)
		}
		rows := make([]tableRow, len(v.repos))
		for i, r := range v.repos {
			rows[i] = tableRow{cells: []string{safeText(r.label) + " " + safeText(r.entry.Path), r.countText()}}
		}
		footer := []string{l.text(mcDim, fmt.Sprintf("Choose a repo (%d checked out)", len(v.repos)))}
		return l.renderTable(title, tableSpec{[]string{"Repo", "Branches"}, rows, v.cursor, v.offset}, footer, keysRepos)
	case phaseLoading:
		return l.render(title, []string{"", l.text(mcBase, "Loading branches…")}, keysLoad)
	case phaseResult:
		return v.resultView(l, title)
	}

	// Check branches, prompt and deleting (the list stays visible).
	r := v.repos[v.repo]
	repoLine := l.text(mcDim, safeText(r.label)+" "+safeText(r.entry.Path))
	if v.loadErr != nil {
		body := []string{repoLine, "", l.text(mcErr, "! "+errText(v.loadErr))}
		if errors.Is(v.loadErr, git.ErrNoDefaultBranch) {
			body = append(body, l.text(mcBase, "Update the repo first with “Check out / update”."))
		}
		return l.render(title, body, keysBack)
	}
	head := fmt.Sprintf("%d of %d branches selected", v.checked(), len(v.items))
	if v.detached {
		head += " · no branch checked out (detached HEAD)"
	}
	rows := make([]tableRow, len(v.items))
	for i, it := range v.items {
		switch {
		case it.protect != "":
			rows[i] = tableRow{cells: []string{"[-]", safeText(it.name), "protected: " + it.protect}, dim: true}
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
		footer[2] = l.text(mcWarn, fmt.Sprintf("? Delete %d branches in %s with `git branch -d`?", v.checked(), safeText(r.entry.Path)))
		footer[3] = l.text(mcDim, "Only merged branches can be deleted.")
		keys = keysAsk
	case phaseDeleting:
		footer[2] = l.text(mcBase, "Deleting…")
		keys = nil
	}
	return l.renderTable(title, tableSpec{[]string{"Select", "Branch", "Note"}, rows, v.cursor, v.offset}, footer, keys)
}

// resultView shows the result per branch.
func (v *branchesView) resultView(l layout, title string) string {
	r := v.repos[v.repo]
	var deleted, notMerged, failed int
	rows := make([]tableRow, len(v.results))
	for i, res := range v.results {
		switch {
		case res.err == nil:
			deleted++
			rows[i] = tableRow{cells: []string{safeText(res.name), "deleted"}}
		case errors.Is(res.err, git.ErrNotMerged):
			notMerged++
			rows[i] = tableRow{cells: []string{safeText(res.name), "not deleted: not merged"}}
		default:
			failed++
			rows[i] = tableRow{cells: []string{safeText(res.name), "Error: " + errText(res.err)}}
		}
	}
	footer := []string{
		l.text(mcDim, safeText(r.label)+" "+safeText(r.entry.Path)),
		l.text(mcBase, fmt.Sprintf("%d deleted · %d not merged (not deleted) · %d errors", deleted, notMerged, failed)),
	}
	return l.renderTable(title, tableSpec{[]string{"Branch", "Result"}, rows, v.cursor, v.offset}, footer, keysResult)
}
