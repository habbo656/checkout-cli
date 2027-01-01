package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
	"checkout-cli/internal/provider"
)

// repoItem is a row of the list: a repo from the providers and/or a saved
// entry.
type repoItem struct {
	// entry is the entry that is written when saving.
	entry config.Repo
	// The repo's flags at the provider.
	archived, fork, empty bool
	// missing: a saved entry that was not found (or no longer found) at its
	// provider. Also set if the provider is not in the config, but not if
	// loading the provider failed.
	missing bool
	checked bool
	// label is the display label of the provider (Info.Label).
	label string
	// hay is the search text in lower case (provider, path, name).
	hay string
}

// repoKey identifies a repo at a provider, itemKey an entry of the list (a repo
// can be saved more than once with different dirs).
func repoKey(e config.Repo) string { return e.Provider + "\x00" + e.Path }
func itemKey(e config.Repo) string { return repoKey(e) + "\x00" + e.Dir }

// renameState is the current prompt for another directory name for item idx;
// reason is the reason for the last rejection.
type renameState struct {
	idx           int
	input, reason string
}

// loadedMsg carries the result of loading all providers.
type loadedMsg struct{ results []provider.Result }

// repoListView is the view "Manage repo list".
type repoListView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	providers []provider.Provider
	cancel    context.CancelFunc
	ctx       context.Context

	saved     []config.Repo // list as saved when the view was opened
	blocked   error         // LoadRepos failed: only Esc
	loading   bool
	provErrs  []error // loading errors per provider
	items     []repoItem
	baseline  map[string]bool // keys of the saved entries, for "unsaved changes"
	vis       []int           // indices of the visible items
	cursor    int             // position in vis
	offset    int             // first position shown in vis
	showArch  bool
	showFork  bool
	filter    string
	searching bool
	confirm   bool         // prompt when leaving
	rename    *renameState // prompt for another directory name
	msg       string
	msgErr    bool

	width, height int
}

func newRepoListView(cfg *config.Config, id viewID, providers []provider.Provider) *repoListView {
	ctx, cancel := context.WithCancel(context.Background())
	v := &repoListView{id: id, cfg: cfg, git: git.New(), providers: providers, ctx: ctx, cancel: cancel, loading: true, width: 80, height: 24}
	saved, err := config.LoadRepos(cfg.WorkDir)
	if err != nil {
		v.blocked, v.loading = err, false
		return v
	}
	v.saved = saved
	return v
}

func (v *repoListView) Init() tea.Cmd {
	if v.blocked != nil {
		return nil
	}
	return wrapCmd(v.id, func() tea.Msg {
		return loadedMsg{provider.LoadAll(v.ctx, v.providers)}
	})
}

// Close cancels loading in progress. The menu calls it when the view is left
// and before quitting.
func (v *repoListView) Close() { v.cancel() }

func (v *repoListView) leave() (tea.Model, tea.Cmd) { return v, backCmd(v.id) }

func (v *repoListView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.scroll()
	case loadedMsg:
		v.merge(msg.results)
	case tea.KeyMsg:
		return v.key(msg)
	}
	return v, nil
}

// merge builds the list from the loading results and the saved entries. Several
// saved entries for the same repo (different dirs) stay separate rows.
func (v *repoListView) merge(results []provider.Result) {
	v.loading = false
	savedBy := map[string][]config.Repo{}
	for _, s := range v.saved {
		savedBy[repoKey(s)] = append(savedBy[repoKey(s)], s)
	}
	labels := map[string]string{}
	failed := map[string]bool{}
	seen := map[string]bool{}
	for _, res := range results {
		labels[res.Info.Name] = res.Info.Label
		if res.Err != nil {
			failed[res.Info.Name] = true
			v.provErrs = append(v.provErrs, res.Err)
			continue
		}
		for _, r := range res.Repos {
			fresh := config.Repo{Provider: r.Provider, Path: r.FullName(), Dir: r.Name, SSHURL: r.SSHURL, HTTPSURL: r.HTTPSURL}
			key := repoKey(fresh)
			if seen[key] {
				continue
			}
			seen[key] = true
			add := func(e config.Repo, checked bool) {
				v.items = append(v.items, repoItem{entry: e, archived: r.Archived, fork: r.Fork, empty: r.Empty, checked: checked})
			}
			if len(savedBy[key]) == 0 {
				add(fresh, false)
				continue
			}
			for _, s := range savedBy[key] {
				// The chosen dir stays; fresh URLs only if they can be saved.
				e := s
				if config.CheckSSHURL(fresh.SSHURL) == "" {
					e.SSHURL = fresh.SSHURL
				}
				if config.CheckHTTPURL(fresh.HTTPSURL) == "" {
					e.HTTPSURL = fresh.HTTPSURL
				}
				add(e, true)
			}
		}
	}
	for _, s := range v.saved {
		if !seen[repoKey(s)] {
			// If the provider failed, it is unknown whether the repo still
			// exists.
			v.items = append(v.items, repoItem{entry: s, checked: true, missing: !failed[s.Provider]})
		}
	}
	for i := range v.items {
		it := &v.items[i]
		it.label = "(unknown provider)"
		if l, ok := labels[it.entry.Provider]; ok {
			it.label = l
		}
		e := it.entry
		it.hay = strings.ToLower(it.label + "\n" + e.Path + "\n" + e.Path[strings.LastIndex(e.Path, "/")+1:])
	}
	sort.SliceStable(v.items, func(i, j int) bool {
		a, b := v.items[i].entry, v.items[j].entry
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Dir < b.Dir
	})
	v.baseline = v.checkedKeys()
	v.refresh(-1)
}

func (v *repoListView) checkedKeys() map[string]bool {
	m := map[string]bool{}
	for _, it := range v.items {
		if it.checked {
			m[itemKey(it.entry)] = true
		}
	}
	return m
}

func (v *repoListView) dirty() bool {
	cur := v.checkedKeys()
	if len(cur) != len(v.baseline) {
		return true
	}
	for k := range cur {
		if !v.baseline[k] {
			return true
		}
	}
	return false
}

func (v *repoListView) visible(it repoItem) bool {
	if (it.archived && !v.showArch) || (it.fork && !v.showFork) {
		return false
	}
	return v.filter == "" || strings.Contains(it.hay, strings.ToLower(v.filter))
}

// refresh recalculates the visible rows. keep is the index of the item the
// cursor should stay on (-1: keep the position).
func (v *repoListView) refresh(keep int) {
	v.vis = v.vis[:0]
	for i, it := range v.items {
		if v.visible(it) {
			v.vis = append(v.vis, i)
		}
	}
	if keep >= 0 {
		for pos, idx := range v.vis {
			if idx == keep {
				v.cursor = pos
			}
		}
	}
	if v.cursor >= len(v.vis) {
		v.cursor = len(v.vis) - 1
	}
	if v.cursor < 0 {
		v.cursor = 0
	}
	v.scroll()
}

func (v *repoListView) current() int {
	if v.cursor < len(v.vis) {
		return v.vis[v.cursor]
	}
	return -1
}

// Lines of the status area below the table without provider errors: counters,
// search/filter or name prompt, message or prompt.
const repoStatusLines = 3

// errLines returns the providers' error lines, wrapped to the width.
func (v *repoListView) errLines(l layout) []string {
	var out []string
	for _, e := range v.provErrs {
		out = append(out, l.textLines(mcErr, "! "+safeText(strings.ReplaceAll(e.Error(), "\n", " ")))...)
	}
	return out
}

// listHeight is the number of table rows that fit on the screen.
func (v *repoListView) listHeight() int {
	l := newLayout(v.width, v.height)
	return l.tableRows(repoStatusLines + len(v.errLines(l)))
}

func (v *repoListView) scroll() {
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

func (v *repoListView) say(msg string, isErr bool) { v.msg, v.msgErr = msg, isErr }

func (v *repoListView) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	v.msg = ""
	s := k.String()
	switch {
	case v.blocked != nil:
		if s == "esc" {
			return v.leave()
		}
	case v.loading:
		if s == "esc" {
			return v.leave()
		}
	case v.confirm:
		return v.keyConfirm(s)
	case v.rename != nil:
		v.keyRename(k)
	case v.searching:
		v.keySearch(k)
	default:
		return v.keyList(s)
	}
	return v, nil
}

func (v *repoListView) keySearch(k tea.KeyMsg) {
	switch k.Type {
	case tea.KeyEnter:
		v.searching = false
	case tea.KeyEsc:
		v.filter, v.searching = "", false
		v.refresh(-1)
	default:
		if s, changed := editInput(v.filter, k); changed {
			v.filter = s
			v.refresh(-1)
		}
	}
}

// editInput applies a key (character, space, backspace) to an input text and
// reports whether the text has changed.
func editInput(s string, k tea.KeyMsg) (string, bool) {
	switch k.Type {
	case tea.KeyBackspace:
		if r := []rune(s); len(r) > 0 {
			return string(r[:len(r)-1]), true
		}
	case tea.KeySpace:
		return s + " ", true
	case tea.KeyRunes:
		if !k.Alt {
			return s + string(k.Runes), true
		}
	}
	return s, false
}

func (v *repoListView) keyList(s string) (tea.Model, tea.Cmd) {
	switch s {
	case "esc":
		if v.dirty() {
			v.confirm = true
			return v, nil
		}
		return v.leave()
	case "up", "k":
		if v.cursor > 0 {
			v.cursor--
		}
	case "down", "j":
		if v.cursor < len(v.vis)-1 {
			v.cursor++
		}
	case "/":
		v.searching = true
	case " ":
		if i := v.current(); i >= 0 {
			v.toggle(i)
		}
	case "a":
		v.checkVisible(true)
	case "n":
		v.checkVisible(false)
	case "A":
		v.showArch = !v.showArch
		v.refresh(v.current())
	case "F":
		v.showFork = !v.showFork
		v.refresh(v.current())
	case "s":
		v.save()
	}
	v.scroll()
	return v, nil
}

func (v *repoListView) keyConfirm(s string) (tea.Model, tea.Cmd) {
	switch s {
	case "s":
		v.confirm = false
		if v.save() {
			return v.leave()
		}
	case "v":
		return v.leave()
	case "esc", "c":
		v.confirm = false
	}
	return v, nil
}

// dirProblem returns the reason why item i cannot get the directory name dir,
// otherwise "": another checked entry already uses it, or the directory exists
// in the start directory and is not a clone of this repo.
func (v *repoListView) dirProblem(i int, dir string) string {
	for j, o := range v.items {
		if j != i && o.checked && strings.EqualFold(o.entry.Dir, dir) {
			return fmt.Sprintf("Directory name “%s” is already taken", safeText(dir))
		}
	}
	if v.foreignDir(v.items[i].entry, dir) {
		return fmt.Sprintf("Directory “%s” exists in the start directory and does not belong to this repo", safeText(dir))
	}
	return ""
}

// foreignDir reports whether <start directory>/<dir> exists and is not a clone
// of the repo e (not a git repo of its own, or origin matches neither of the
// clone URLs).
func (v *repoListView) foreignDir(e config.Repo, dir string) bool {
	path := filepath.Join(v.cfg.WorkDir, dir)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return cloneProblem(context.Background(), v.git, path, e) != ""
}

// sameRemote compares two clone URLs, ignoring case, a trailing "/" and ".git".
func sameRemote(a, b string) bool {
	norm := func(u string) string {
		return strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(u), "/"), ".git")
	}
	return strings.EqualFold(norm(a), norm(b))
}

// tryCheck checks item i. If that fails, it returns the reason; collision is
// set if another directory name would help.
func (v *repoListView) tryCheck(i int) (reason string, collision bool) {
	e := v.items[i].entry
	if config.ValidateRepos([]config.Repo{e}) != nil {
		return "cannot be saved (invalid name or clone URL)", false
	}
	if reason := v.dirProblem(i, e.Dir); reason != "" {
		return reason, true
	}
	v.items[i].checked = true
	return "", false
}

func (v *repoListView) toggle(i int) {
	if v.items[i].checked {
		v.items[i].checked = false
		return
	}
	reason, collision := v.tryCheck(i)
	switch {
	case collision:
		v.rename = &renameState{idx: i, reason: reason}
	case reason != "":
		v.say("Not checked: "+reason, true)
	}
}

// checkVisible checks or unchecks all visible (filtered) entries. Entries with
// a name collision are not checked (no prompt).
func (v *repoListView) checkVisible(on bool) {
	refused := 0
	for _, i := range v.vis {
		switch {
		case !on:
			v.items[i].checked = false
		case !v.items[i].checked:
			if reason, _ := v.tryCheck(i); reason != "" {
				refused++
			}
		}
	}
	if refused > 0 {
		v.say(fmt.Sprintf("%d not checked (name collision or cannot be saved; check singly with Space)", refused), true)
	}
}

// keyRename handles the input of another directory name. Enter checks the name
// again; only a usable name checks the repo and is saved as dir. Esc cancels,
// and the repo stays unchecked.
func (v *repoListView) keyRename(k tea.KeyMsg) {
	r := v.rename
	switch k.Type {
	case tea.KeyEnter:
		e := v.items[r.idx].entry
		e.Dir = r.input
		if config.ValidateRepos([]config.Repo{e}) != nil {
			r.reason = "Not a valid directory name (not empty, no /, \\, . or .. and no control characters)"
			return
		}
		if reason := v.dirProblem(r.idx, r.input); reason != "" {
			r.reason = reason
			return
		}
		v.items[r.idx].entry.Dir = r.input
		v.items[r.idx].checked = true
		v.rename = nil
	case tea.KeyEsc:
		v.rename = nil
	default:
		r.input, _ = editInput(r.input, k)
	}
}

// save writes the checked entries (sorted by provider, path) and reports
// whether that worked.
func (v *repoListView) save() bool {
	var entries []config.Repo
	for _, it := range v.items { // v.items is already sorted by provider, path
		if it.checked {
			entries = append(entries, it.entry)
		}
	}
	if err := config.SaveRepos(v.cfg.WorkDir, entries); err != nil {
		v.say("Saving failed: "+safeText(strings.ReplaceAll(err.Error(), "\n", "; ")), true)
		return false
	}
	v.baseline = v.checkedKeys()
	v.say(fmt.Sprintf("saved (%d repos)", len(entries)), false)
	return true
}

// Key bars of the view. The list needs more keys than fit into 80 columns; A
// and F are therefore in the status area.
var (
	keysRepoBack   = []keyHint{{"Esc", "back"}}
	keysRepoLoad   = []keyHint{{"Esc", "abort and go back"}}
	keysRepoList   = []keyHint{{"↑↓", "move"}, {"Space", "on/off"}, {"a/n", "all on/off"}, {"/", "search"}, {"s", "save"}, {"Esc", "back"}}
	keysRepoSearch = []keyHint{{"Enter", "apply filter"}, {"Esc", "clear and close search"}}
	keysRepoRename = []keyHint{{"Enter", "use name and check"}, {"Esc", "cancel, repo stays unchecked"}}
	keysRepoLeave  = []keyHint{{"s", "save"}, {"v", "discard"}, {"Esc", "cancel"}}
)

func (v *repoListView) View() string {
	const title = "Manage repo list"
	l := newLayout(v.width, v.height)

	if v.blocked != nil {
		body := []string{"", l.text(mcErr, "The repo list cannot be read:")}
		for _, s := range strings.Split(v.blocked.Error(), "\n") {
			body = append(body, l.textLines(mcBase, "  "+safeText(s))...)
		}
		body = append(body, "", l.text(mcDim, "Fix the config file and open this view again."))
		return l.render(title, body, keysRepoBack)
	}
	if v.loading {
		return l.render(title, []string{"", l.text(mcBase, "Loading repos from the providers…")}, keysRepoLoad)
	}

	rows := make([]tableRow, len(v.vis))
	for pos, i := range v.vis {
		it := v.items[i]
		box := "[ ]"
		if it.checked {
			box = "[x]"
		}
		var notes []string
		for _, m := range []struct {
			on   bool
			text string
		}{{it.archived, "archived"}, {it.fork, "fork"}, {it.empty, "empty"}, {it.missing, "not found"}} {
			if m.on {
				notes = append(notes, m.text)
			}
		}
		rows[pos] = tableRow{cells: []string{box, safeText(it.entry.Path), safeText(it.label), strings.Join(notes, ", ")}}
	}
	cursor := v.cursor
	if len(rows) == 0 {
		rows = []tableRow{{cells: []string{"", "(no matches)"}, dim: true}}
		cursor = -1
	}

	checked := 0
	for _, it := range v.items {
		if it.checked {
			checked++
		}
	}
	status := fmt.Sprintf("Checked: %d of %d · visible: %d", checked, len(v.items), len(v.vis))
	if v.dirty() {
		status += " · unsaved changes"
	}
	onOff := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	toggles := fmt.Sprintf("Archived (A): %s · Forks (F): %s", onOff(v.showArch), onOff(v.showFork))

	footer := []string{l.text(mcDim, status), "", ""}
	keys := keysRepoList
	switch {
	case v.rename != nil:
		footer[1] = l.text(mcBase, "Another directory name for "+safeText(v.items[v.rename.idx].entry.Path)+": "+safeText(v.rename.input)+"█")
		footer[2] = l.text(mcErr, safeText(v.rename.reason))
		keys = keysRepoRename
	case v.searching:
		footer[1] = l.text(mcBase, "Search: "+safeText(v.filter)+"█")
		keys = keysRepoSearch
	case v.filter != "":
		footer[1] = l.text(mcDim, fmt.Sprintf("Filter: “%s” · %s", safeText(v.filter), toggles))
	default:
		footer[1] = l.text(mcDim, toggles)
	}
	switch {
	case v.confirm:
		footer[2] = l.text(mcWarn, "? Unsaved changes: save or discard?")
		keys = keysRepoLeave
	case v.rename != nil: // the line already shows the reason for the rejection
	case v.msg != "" && v.msgErr:
		footer[2] = l.text(mcErr, v.msg)
	case v.msg != "":
		footer[2] = l.text(mcBase, v.msg)
	}
	footer = append(footer, v.errLines(l)...)

	cols := []string{"Select", "Repo", "Provider", "Note"}
	return l.renderTable(title, tableSpec{cols, rows, cursor, v.offset}, footer, keys)
}
