package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"checkout-cli/internal/config"
	"checkout-cli/internal/provider"
)

type fakeProv struct {
	name  string
	repos []provider.Repo
	err   error
	// block: ListRepos waits until the context is cancelled.
	block   bool
	started chan struct{}
	ctxDone chan struct{}
}

func (f *fakeProv) Info() provider.Info {
	return provider.Info{Name: f.name, Label: f.name, Protocol: "https"}
}

func (f *fakeProv) ListRepos(ctx context.Context) ([]provider.Repo, error) {
	if f.block {
		close(f.started)
		<-ctx.Done()
		close(f.ctxDone)
		return nil, ctx.Err()
	}
	return f.repos, f.err
}

func prepo(owner, name string, flags ...string) provider.Repo {
	r := provider.Repo{
		Name: name, Owner: owner,
		SSHURL:   fmt.Sprintf("git@h:%s/%s.git", owner, name),
		HTTPSURL: fmt.Sprintf("https://h/%s/%s.git", owner, name),
	}
	for _, f := range flags {
		switch f {
		case "archived":
			r.Archived = true
		case "fork":
			r.Fork = true
		case "empty":
			r.Empty = true
		}
	}
	return r
}

func savedEntry(prov, path, dir string) config.Repo {
	return config.Repo{Provider: prov, Path: path, Dir: dir,
		SSHURL: "git@h:" + path + ".git", HTTPSURL: "https://h/" + path + ".git"}
}

// openRepoList opens the view through the real menu with fake providers.
func openRepoList(t *testing.T, cfg *config.Config, ps ...provider.Provider) tea.Model {
	t.Helper()
	orig := menuItems
	t.Cleanup(func() { menuItems = orig })
	menuItems = []menuItem{{"Manage repo list", func(c *config.Config, id viewID) tea.Model {
		return newRepoListView(c, id, ps)
	}}}
	m := tea.Model(newModel(cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m, quit := send(t, m, runes("1"))
	if quit || !inSubview(m) {
		t.Fatal("expected a view")
	}
	return m
}

func rv(m tea.Model) *repoListView { return m.(model).active.(*repoListView) }

func typeText(t *testing.T, m tea.Model, s string) tea.Model {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			m, _ = send(t, m, tea.KeyMsg{Type: tea.KeySpace})
		} else {
			m, _ = send(t, m, runes(string(r)))
		}
	}
	return m
}

func press(t *testing.T, m tea.Model, keys ...tea.KeyMsg) tea.Model {
	t.Helper()
	for _, k := range keys {
		m, _ = send(t, m, k)
	}
	return m
}

var (
	keySpace     = tea.KeyMsg{Type: tea.KeySpace}
	keyBackspace = tea.KeyMsg{Type: tea.KeyBackspace}
)

func newCfg(t *testing.T) *config.Config { return &config.Config{WorkDir: t.TempDir()} }

func TestRepoListLoadsAndMarks(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("org", "alpha"), prepo("org", "blank", "empty"), prepo("org", "legacy", "archived"), prepo("org", "forked", "fork")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("group/sub", "beta")}},
	)
	v := flat(m.View())
	for _, want := range []string{"Manage repo list", "Select Repo Provider Note", "Checked: 0 of 5 · visible: 3", "[ ] org/alpha gh", "[ ] org/blank gh empty", "[ ] group/sub/beta gl"} {
		if !strings.Contains(v, want) {
			t.Errorf("view does not contain %q:\n%s", want, v)
		}
	}
	for _, hidden := range []string{"legacy", "forked"} {
		if strings.Contains(v, hidden) {
			t.Errorf("%s should be hidden:\n%s", hidden, v)
		}
	}
	// A and F show and hide them.
	m = press(t, m, runes("A"))
	if v := flat(m.View()); !strings.Contains(v, "org/legacy gh archived") || strings.Contains(v, "forked") || !strings.Contains(v, "Archived (A): on · Forks (F): off") {
		t.Errorf("after A:\n%s", v)
	}
	m = press(t, m, runes("F"))
	if v := flat(m.View()); !strings.Contains(v, "org/forked gh fork") || !strings.Contains(v, "Forks (F): on") {
		t.Errorf("after F:\n%s", v)
	}
	m = press(t, m, runes("A"), runes("F"))
	if v := m.View(); strings.Contains(v, "legacy") || strings.Contains(v, "forked") {
		t.Errorf("after A/F again:\n%s", v)
	}
}

func TestRepoListShowsLoadingHint(t *testing.T) {
	cfg := newCfg(t)
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, nil) }}}
	m, cmd := newModel(cfg).Update(runes("1"))
	if cmd == nil {
		t.Fatal("expected a loading command")
	}
	if v := m.View(); !strings.Contains(v, "Loading") {
		t.Errorf("loading hint is missing:\n%s", v)
	}
}

func TestRepoListProviderErrorsDoNotBlockOthers(t *testing.T) {
	cfg := newCfg(t)
	secretErr := errors.New("gh: broken \x1b[31mred\x1b[0m\nsecond line")
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", err: secretErr},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("g", "ok")}},
	)
	v := flat(m.View())
	if !strings.Contains(v, "g/ok gl") {
		t.Errorf("repos of the working provider are missing:\n%s", v)
	}
	if !strings.Contains(v, `! gh: broken \x1b[31mred\x1b[0m second line`) || strings.Contains(v, "\x1b[31m") {
		t.Errorf("provider error is missing or not escaped:\n%q", v)
	}
	// The error message is in the status area below the table.
	if strings.Index(v, "! gh") < strings.Index(v, "g/ok gl") {
		t.Errorf("the error must be below the list:\n%s", v)
	}
}

func TestRepoListFilter(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("Sample", "Alpha"), prepo("sample", "beta"), prepo("others", "gamma")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("team", "delta")}},
	)
	m = press(t, m, runes("/"))
	if !strings.Contains(m.View(), "Search: █") {
		t.Errorf("expected the search field:\n%s", m.View())
	}
	// Otherwise single keys: "a" is text here and checks nothing.
	m = typeText(t, m, "SAMP")
	v := flat(m.View())
	if !strings.Contains(v, "Sample/Alpha") || !strings.Contains(v, "sample/beta") || strings.Contains(v, "gamma") || strings.Contains(v, "delta") {
		t.Errorf("filter by path (ignoring case):\n%s", v)
	}
	if strings.Contains(v, "[x]") {
		t.Errorf("input must not check anything:\n%s", v)
	}
	m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace)
	m = typeText(t, m, "GL")
	if v := flat(m.View()); !strings.Contains(v, "team/delta gl") || strings.Contains(v, "alpha") {
		t.Errorf("filter by provider:\n%s", v)
	}
	// Enter applies the filter and closes the field; single keys work again.
	m = press(t, m, keyEnter)
	if v := m.View(); !strings.Contains(v, "Filter: “GL”") || strings.Contains(v, "Search:") {
		t.Errorf("after Enter:\n%s", v)
	}
	m = press(t, m, keySpace)
	if v := flat(m.View()); !strings.Contains(v, "[x] team/delta gl") {
		t.Errorf("Space should check the entry:\n%s", v)
	}
	// Esc in the search field clears and closes it; the view stays open.
	m = press(t, m, runes("/"), keyEsc)
	if !inSubview(m) {
		t.Fatal("Esc in the search field must not leave the view")
	}
	if v := m.View(); strings.Contains(v, "Filter:") || strings.Contains(v, "Search:") || !strings.Contains(v, "alpha") && !strings.Contains(v, "Alpha") {
		t.Errorf("after Esc in the search:\n%s", v)
	}
	// Part of the name.
	m = press(t, m, runes("/"))
	m = typeText(t, m, "lph")
	if v := m.View(); !strings.Contains(v, "Alpha") || strings.Contains(v, "beta") {
		t.Errorf("filter by part of the name:\n%s", v)
	}
	// No match.
	m = typeText(t, m, "zzz")
	if v := m.View(); !strings.Contains(v, "(no matches)") {
		t.Errorf("expected no matches:\n%s", v)
	}
	// Space in the filter.
	m = press(t, m, keyEsc, runes("/"))
	m = typeText(t, m, "a b")
	if v := m.View(); !strings.Contains(v, "(no matches)") || !strings.Contains(v, "Search: a b█") {
		t.Errorf("space:\n%s", v)
	}
}

func TestRepoListCheckAllAndNoneOnlyVisible(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{
		prepo("a", "one"), prepo("a", "two"), prepo("b", "three"), prepo("b", "old", "archived"),
	}})
	m = press(t, m, runes("/"))
	m = typeText(t, m, "a/")
	m = press(t, m, keyEnter, runes("a"))
	if v := m.View(); !strings.Contains(v, "Checked: 2 of 4") {
		t.Errorf("a should check only filtered entries:\n%s", v)
	}
	// Clear the filter: the archived repo, which is not visible, stays
	// untouched.
	m = press(t, m, runes("/"), keyEsc, runes("a"))
	if v := m.View(); !strings.Contains(v, "Checked: 3 of 4") {
		t.Errorf("a without a filter (archived ones stay off):\n%s", v)
	}
	m = press(t, m, runes("/"))
	m = typeText(t, m, "three")
	m = press(t, m, keyEnter, runes("n"))
	if v := m.View(); !strings.Contains(v, "Checked: 2 of 4") {
		t.Errorf("n should uncheck only visible entries:\n%s", v)
	}
	m = press(t, m, runes("/"), keyEsc, runes("n"))
	if v := m.View(); !strings.Contains(v, "Checked: 0 of 4") {
		t.Errorf("n without a filter:\n%s", v)
	}
}

func TestRepoListMovingAndToggling(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b"), prepo("o", "c")}})
	m = press(t, m, keyDown, keySpace, runes("j"), keySpace, runes("k"), keySpace) // b on, c on, b off
	v := flat(m.View())
	if !strings.Contains(v, "[ ] o/a gh") || !strings.Contains(v, "[ ] o/b gh") || !strings.Contains(v, "[x] o/c gh") {
		t.Errorf("selection:\n%s", v)
	}
	if got := rv(m).cursor; got != 1 {
		t.Errorf("the cursor should be on b, but is on %d", got)
	}
	if !strings.Contains(v, "unsaved changes") {
		t.Errorf("the note about changes is missing:\n%s", v)
	}
	// The cursor stops at the start and at the end.
	m = press(t, m, keyUp, keyUp, keyUp, keyDown, keyDown, keyDown, keyDown)
	if got := rv(m).cursor; got != 2 {
		t.Errorf("cursor at the end: %d", got)
	}
}

func TestRepoListSavedEntriesAndMissing(t *testing.T) {
	cfg := newCfg(t)
	saved := []config.Repo{
		savedEntry("gh", "org/alpha", "alpha-local"), // found, dir of its own
		savedEntry("gh", "org/vanished", "vanished"), // no longer found
		savedEntry("no-such", "x/y", "y"),            // provider unknown
		savedEntry("gl-down", "g/z", "z"),            // provider failed
	}
	if err := config.SaveRepos(cfg.WorkDir, saved); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("org", "alpha"), prepo("org", "new")}},
		&fakeProv{name: "gl-down", err: errors.New("gl-down: Server not reachable.")},
	)
	v := flat(m.View())
	for _, want := range []string{
		"Checked: 4 of 5",
		"[x] org/alpha gh\n",
		"[ ] org/new gh",
		"[x] org/vanished gh not found",
		"[x] x/y (unknown provider) not found",
		"[x] g/z gl-down\n", // failure: no "not found"
		"! gl-down: Server not reachable.",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("view does not contain %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "unsaved") {
		t.Errorf("no note about changes without a change:\n%s", v)
	}
	// Entries that were not found can be unchecked; saving removes them, and an
	// entry's own dir is kept for entries that were found.
	m = press(t, m, keyDown, keyDown) // skip org/alpha, org/new: org/vanished
	if got := rv(m).items[rv(m).current()].entry.Path; got != "org/vanished" {
		t.Fatalf("expected the cursor on org/vanished, but it is on %s:\n%s", got, m.View())
	}
	m = press(t, m, keySpace, runes("s"))
	if v := m.View(); !strings.Contains(v, "saved (3 repos)") {
		t.Errorf("the message is missing:\n%s", v)
	}
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil || len(got) != 3 {
		t.Fatalf("LoadRepos = %v, %v", got, err)
	}
	if got[0].Path != "org/alpha" || got[0].Dir != "alpha-local" {
		t.Errorf("dir not kept: %+v", got[0])
	}
}

func TestRepoListSaveWritesEntriesSorted(t *testing.T) {
	cfg := newCfg(t)
	path := filepath.Join(cfg.WorkDir, config.LocalFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# my comment\nproviders: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg,
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("group/sub", "zzz"), prepo("group", "aaa")}},
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("org", "b"), prepo("org", "a")}},
	)
	m = press(t, m, runes("a"), runes("s")) // check all and save
	if !inSubview(m) {
		t.Fatal("saving must stay in the view")
	}
	if v := m.View(); !strings.Contains(v, "saved (4 repos)") || strings.Contains(v, "unsaved") {
		t.Errorf("view:\n%s", v)
	}
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []config.Repo{
		savedEntry("gh", "org/a", "a"), savedEntry("gh", "org/b", "b"),
		savedEntry("gl", "group/aaa", "aaa"), savedEntry("gl", "group/sub/zzz", "zzz"),
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("entries = %+v\nwant %+v", got, want)
	}
	if out, _ := os.ReadFile(path); !strings.HasPrefix(string(out), "# my comment\nproviders: []\n") {
		t.Errorf("other content changed:\n%s", out)
	}
	// Esc without a change since saving leaves the view without a prompt.
	m = press(t, m, keyEsc)
	if inSubview(m) {
		t.Error("Esc without changes should lead back to the menu")
	}
}

func TestRepoListLeavePrompt(t *testing.T) {
	setup := func(t *testing.T) (tea.Model, *config.Config) {
		cfg := newCfg(t)
		m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b")}})
		return press(t, m, keySpace), cfg // check a
	}

	t.Run("straight back without changes", func(t *testing.T) {
		m := openRepoList(t, newCfg(t), &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a")}})
		if m = press(t, m, keyEsc); inSubview(m) {
			t.Error("Esc should lead back to the menu")
		}
	})
	t.Run("cancel", func(t *testing.T) {
		m, _ := setup(t)
		m = press(t, m, keyEsc)
		if v := flat(m.View()); !inSubview(m) || !strings.Contains(v, "Unsaved changes: save or discard?") || !strings.Contains(v, "s save v discard Esc cancel") {
			t.Fatalf("expected the prompt:\n%s", m.View())
		}
		// Other keys do nothing in the prompt.
		m = press(t, m, keySpace, runes("a"), runes("q"))
		if !strings.Contains(m.View(), "Checked: 1 of 2") {
			t.Errorf("the selection must not change:\n%s", m.View())
		}
		m = press(t, m, keyEsc)
		if !inSubview(m) || strings.Contains(m.View(), "v discard") || strings.Contains(m.View(), "Unsaved changes:") {
			t.Errorf("Esc in the prompt cancels, the list stays:\n%s", m.View())
		}
	})
	t.Run("discard", func(t *testing.T) {
		m, cfg := setup(t)
		m = press(t, m, keyEsc, runes("v"))
		if inSubview(m) {
			t.Error("discard should lead back to the menu")
		}
		if got, _ := config.LoadRepos(cfg.WorkDir); len(got) != 0 {
			t.Errorf("discarded changes were saved: %v", got)
		}
	})
	t.Run("save", func(t *testing.T) {
		m, cfg := setup(t)
		m = press(t, m, keyEsc, runes("s"))
		if inSubview(m) {
			t.Error("save should then lead back to the menu")
		}
		if got, _ := config.LoadRepos(cfg.WorkDir); len(got) != 1 || got[0].Path != "o/a" {
			t.Errorf("saved = %v", got)
		}
	})
	t.Run("saving fails", func(t *testing.T) {
		m, cfg := setup(t)
		if err := os.MkdirAll(filepath.Join(cfg.WorkDir, ".checkout-cli"), 0o755); err != nil {
			t.Fatal(err)
		}
		// Broken config: saving fails, the view stays.
		if err := os.WriteFile(filepath.Join(cfg.WorkDir, config.LocalFile), []byte("providers: [\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		m = press(t, m, keyEsc, runes("s"))
		if !inSubview(m) || !strings.Contains(m.View(), "Saving failed") {
			t.Errorf("expected an error message and an open view:\n%s", m.View())
		}
	})
}

func TestRepoListLeavingCancelsLoading(t *testing.T) {
	cfg := newCfg(t)
	slow := &fakeProv{name: "slow", block: true, started: make(chan struct{}), ctxDone: make(chan struct{})}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, []provider.Provider{slow}) }}}

	m, cmd := newModel(cfg).Update(runes("1"))
	if cmd == nil {
		t.Fatal("expected a loading command")
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- runCmd(cmd) }()
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("loading did not start")
	}

	m, quit := send(t, m, keyEsc) // while loading: cancel and go back
	if quit || inSubview(m) {
		t.Fatal("Esc while loading should lead back to the menu")
	}
	select {
	case <-slow.ctxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the context of the loading was not cancelled")
	}
	// The late result reaches the menu and is dropped.
	var late tea.Msg
	select {
	case late = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("the loading command did not return")
	}
	m, _ = send(t, m, late)
	if inSubview(m) {
		t.Error("a late result must not open a view")
	}
}

// runCmd runs cmd and returns the first message (possibly from a batch).
func runCmd(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if m := runCmd(c); m != nil {
				return m
			}
		}
		return nil
	}
	return msg
}

// gitInit creates a git repo in dir, with origin = origin (empty: without
// origin).
func gitInit(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmds := [][]string{{"init", "-q"}}
	if origin != "" {
		cmds = append(cmds, []string{"remote", "add", "origin", origin})
	}
	for _, args := range cmds {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestRepoListDirCollisionAsksForOtherName(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("a", "tool"), prepo("b", "TOOL")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("g", "tool")}},
	)
	m = press(t, m, keySpace) // gh a/tool
	if !strings.Contains(flat(m.View()), "[x] a/tool gh") {
		t.Fatalf("the first entry should be checked:\n%s", m.View())
	}
	m = press(t, m, keyDown, keySpace) // gh b/TOOL: same dir (ignoring case)
	v := flat(m.View())
	for _, want := range []string{"[ ] b/TOOL gh", "Another directory name for b/TOOL: █", "Directory name “TOOL” is already taken", "Esc cancel, repo stays unchecked"} {
		if !strings.Contains(v, want) {
			t.Errorf("expected the prompt, %q is missing:\n%s", want, v)
		}
	}
	// In the prompt all keys are text input (q, a, s, Space, /).
	m = typeText(t, m, "q a")
	m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace) // empty, one Backspace too many
	m = typeText(t, m, "tool")                                              // the same name again
	if v := m.View(); !strings.Contains(v, "Another directory name for b/TOOL: tool█") {
		t.Errorf("input:\n%s", v)
	}
	// The name is checked again: still taken, the prompt stays.
	m = press(t, m, keyEnter)
	if v := flat(m.View()); !strings.Contains(v, "Directory name “tool” is already taken") || !strings.Contains(v, "[ ] b/TOOL gh") || rv(m).rename == nil {
		t.Errorf("second check:\n%s", v)
	}
	// Invalid names are rejected too (empty, with a slash, "..").
	for _, bad := range []string{"", "x/y", ".."} {
		m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace, keyBackspace)
		m = typeText(t, m, bad)
		m = press(t, m, keyEnter)
		if v := m.View(); !strings.Contains(v, "Not a valid directory name") || rv(m).rename == nil {
			t.Errorf("%q must be rejected:\n%s", bad, v)
		}
	}
	// A free name is accepted, the repo is checked and the name is saved.
	m = press(t, m, keyBackspace, keyBackspace)
	m = typeText(t, m, "tool-b")
	m = press(t, m, keyEnter, runes("s"))
	if v := flat(m.View()); !strings.Contains(v, "[x] b/TOOL gh") || strings.Contains(v, "Another directory name") || !strings.Contains(v, "saved (2 repos)") {
		t.Errorf("after accepting the name:\n%s", v)
	}
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil || len(got) != 2 || got[0].Dir != "tool" || got[1].Path != "b/TOOL" || got[1].Dir != "tool-b" {
		t.Errorf("saved = %+v, %v", got, err)
	}
}

func TestRepoListCancelingRenameDoesNotCheck(t *testing.T) {
	cfg := newCfg(t)
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("a", "tool"), prepo("b", "tool")}})
	m = press(t, m, keySpace, keyDown, keySpace) // the second one collides
	m = typeText(t, m, "different")
	m = press(t, m, keyEsc)
	v := flat(m.View())
	if !inSubview(m) || rv(m).rename != nil || strings.Contains(v, "Another directory name") || !strings.Contains(v, "[ ] b/tool gh") || !strings.Contains(v, "Checked: 1 of 2") {
		t.Errorf("Esc cancels only the prompt, the repo stays unchecked:\n%s", v)
	}
	if rv(m).items[1].entry.Dir != "tool" {
		t.Errorf("dir must not change: %q", rv(m).items[1].entry.Dir)
	}
	// Checking it again asks again, and Cancel does not change what is saved.
	m = press(t, m, keySpace, keyEsc, runes("s"))
	got, _ := config.LoadRepos(cfg.WorkDir)
	if len(got) != 1 || got[0].Path != "a/tool" {
		t.Errorf("saved = %+v", got)
	}
}

func TestRepoListExistingFolderCollision(t *testing.T) {
	cfg := newCfg(t)
	// Clones of this repo: origin = SSH URL, HTTPS URL without .git, with a
	// slash.
	gitInit(t, filepath.Join(cfg.WorkDir, "clone-ssh"), "git@h:o/clone-ssh.git")
	gitInit(t, filepath.Join(cfg.WorkDir, "clone-https"), "https://h/o/clone-https")
	gitInit(t, filepath.Join(cfg.WorkDir, "clone-slash"), "https://h/o/clone-slash.git/")
	// Not a clone of this repo.
	gitInit(t, filepath.Join(cfg.WorkDir, "foreign"), "git@h:other/foreign.git")
	gitInit(t, filepath.Join(cfg.WorkDir, "no-origin"), "")
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "no-repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.WorkDir, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var repos []provider.Repo
	for _, n := range []string{"clone-ssh", "clone-https", "clone-slash", "foreign", "no-origin", "no-repo", "file", "new"} {
		repos = append(repos, prepo("o", n))
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: repos})

	// The list is in alphabetical order by path.
	want := map[string]string{ // path -> prompt?
		"o/file": "ask", "o/foreign": "ask", "o/clone-https": "", "o/clone-slash": "", "o/clone-ssh": "",
		"o/no-repo": "ask", "o/new": "", "o/no-origin": "ask",
	}
	for range repos {
		it := rv(m).items[rv(m).current()]
		m = press(t, m, keySpace)
		asks := rv(m).rename != nil
		if asks != (want[it.entry.Path] == "ask") {
			t.Errorf("%s: prompt = %v\n%s", it.entry.Path, asks, m.View())
		}
		if asks {
			if v := m.View(); !strings.Contains(v, "exists in the start directory and does not belong to this repo") {
				t.Errorf("%s: the reason is missing:\n%s", it.entry.Path, v)
			}
			m = press(t, m, keyEsc)
		}
		m = press(t, m, keyDown)
	}
	if v := m.View(); !strings.Contains(v, "Checked: 4 of 8") {
		t.Errorf("four repos without a collision:\n%s", v)
	}
}

func TestRepoListRenameIsCheckedAgainstFolders(t *testing.T) {
	cfg := newCfg(t)
	gitInit(t, filepath.Join(cfg.WorkDir, "foreign"), "git@h:other/foreign.git")
	gitInit(t, filepath.Join(cfg.WorkDir, "my-clone"), "git@h:o/foreign.git")
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "foreign")}})
	m = press(t, m, keySpace)
	if rv(m).rename == nil {
		t.Fatalf("expected the prompt:\n%s", m.View())
	}
	// Another directory that does not belong to the repo is rejected again.
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "in-use"), 0o755); err != nil {
		t.Fatal(err)
	}
	m = typeText(t, m, "in-use")
	m = press(t, m, keyEnter)
	if v := m.View(); rv(m).rename == nil || !strings.Contains(v, "Directory “in-use” exists") {
		t.Errorf("directory in use:\n%s", v)
	}
	// An existing clone of this repo is allowed as a name.
	m = press(t, m, keyBackspace, keyBackspace, keyBackspace, keyBackspace, keyBackspace, keyBackspace)
	m = typeText(t, m, "my-clone")
	m = press(t, m, keyEnter)
	if v := flat(m.View()); rv(m).rename != nil || !strings.Contains(v, "[x] o/foreign gh") {
		t.Errorf("clone as a name:\n%s", v)
	}
	if got := rv(m).items[0].entry.Dir; got != "my-clone" {
		t.Errorf("dir = %q", got)
	}
}

// If the start directory is itself inside a git repo, a subdirectory without
// its own .git does not count as a clone.
func TestRepoListFolderInsideOtherRepoIsForeign(t *testing.T) {
	cfg := newCfg(t)
	gitInit(t, cfg.WorkDir, "git@h:o/x.git")
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "x")}})
	if m = press(t, m, keySpace); rv(m).rename == nil {
		t.Errorf("expected the prompt:\n%s", m.View())
	}
}

func TestRepoListCheckAllSkipsCollisions(t *testing.T) {
	cfg := newCfg(t)
	if err := os.Mkdir(filepath.Join(cfg.WorkDir, "in-use"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg,
		&fakeProv{name: "gh", repos: []provider.Repo{prepo("a", "tool"), prepo("b", "TOOL"), prepo("c", "custom"), prepo("d", "in-use")}},
		&fakeProv{name: "gl", repos: []provider.Repo{prepo("g", "tool")}},
	)
	m = press(t, m, runes("a"))
	v := m.View()
	if !strings.Contains(v, "3 not checked (name collision") || !strings.Contains(v, "Checked: 2 of 5") || rv(m).rename != nil {
		t.Errorf("a with collisions (no prompt):\n%s", v)
	}
	// After unchecking, the name is free again.
	m = press(t, m, runes("n"), keyDown, keySpace)
	if rv(m).rename != nil || !strings.Contains(flat(m.View()), "[x] b/TOOL gh") {
		t.Errorf("after unchecking, the name should be free:\n%s", m.View())
	}
}

func TestRepoListUnsavableEntryIsRefused(t *testing.T) {
	cfg := newCfg(t)
	bad := prepo("a", "x")
	bad.HTTPSURL = "" // no clone URL
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{bad}})
	m = press(t, m, keySpace)
	v := flat(m.View())
	if !strings.Contains(v, "[ ] a/x gh") || !strings.Contains(v, "cannot be saved") {
		t.Errorf("view:\n%s", v)
	}
}

func TestRepoListBlockedByBrokenSavedList(t *testing.T) {
	cfg := newCfg(t)
	path := filepath.Join(cfg.WorkDir, config.LocalFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "repos:\n  - {provider: gh, path: a/x, dir: '../x', ssh_url: 'git@h:a/x.git', https_url: 'https://h/a/x.git'}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	p := &countingProv{n: &calls}
	m := openRepoList(t, cfg, p)
	v := m.View()
	if !strings.Contains(v, "The repo list cannot be read") || !strings.Contains(v, "dir is not a simple directory name") || !strings.Contains(v, "Esc back") {
		t.Errorf("expected the error view:\n%s", v)
	}
	if calls.Load() != 0 {
		t.Error("with a broken list nothing may be loaded")
	}
	// Editing is not possible: only Esc has an effect.
	m = press(t, m, keySpace, runes("a"), runes("s"), runes("/"), runes("q"))
	if !inSubview(m) {
		t.Fatal("only Esc may leave the view")
	}
	if out, _ := os.ReadFile(path); string(out) != body {
		t.Errorf("file changed:\n%s", out)
	}
	if m = press(t, m, keyEsc); inSubview(m) {
		t.Error("Esc should lead back to the menu")
	}
}

type countingProv struct{ n *atomic.Int32 }

func (c *countingProv) Info() provider.Info { return provider.Info{Name: "gh", Label: "gh"} }
func (c *countingProv) ListRepos(context.Context) ([]provider.Repo, error) {
	c.n.Add(1)
	return nil, nil
}

func TestRepoListScrolls(t *testing.T) {
	cfg := newCfg(t)
	var repos []provider.Repo
	for i := 0; i < 30; i++ {
		repos = append(repos, prepo("o", fmt.Sprintf("r%02d", i)))
	}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model {
		return newRepoListView(c, id, []provider.Provider{&fakeProv{name: "gh", repos: repos}})
	}}}
	m := tea.Model(newModel(cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 14})
	m, _ = send(t, m, runes("1"))

	v := m.View()
	if !strings.Contains(v, "o/r00") || strings.Contains(v, "o/r29") {
		t.Errorf("start of the list:\n%s", v)
	}
	checkSize(t, v, 80, 14)
	for range 29 {
		m = press(t, m, keyDown)
	}
	v = m.View()
	if !strings.Contains(v, "o/r29") || strings.Contains(v, "o/r00") || rv(m).cursor != 29 {
		t.Errorf("end of the list:\n%s", v)
	}
	for range 29 {
		m = press(t, m, keyUp)
	}
	if v := m.View(); !strings.Contains(v, "o/r00") || strings.Contains(v, "o/r29") || rv(m).cursor != 0 {
		t.Errorf("back at the start:\n%s", v)
	}
	// Small windows: at least three rows.
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 5})
	if v := m.View(); !strings.Contains(v, "o/r00") {
		t.Errorf("small window:\n%s", v)
	}
}

func TestRepoListMasksForeignText(t *testing.T) {
	cfg := newCfg(t)
	evil := prepo("o\x1b[31m", "n\x07ame")
	m := openRepoList(t, cfg, &fakeProv{name: "g\x1b]0;x\ah", repos: []provider.Repo{evil}})
	m = press(t, m, runes("/"))
	m = typeText(t, m, "a")
	v := m.View()
	if strings.ContainsAny(v, "\x1b\x07") {
		t.Errorf("unescaped control characters:\n%q", v)
	}
	if !strings.Contains(v, `o\x1b[31m/n\aame`) {
		t.Errorf("escaped path is missing:\n%q", v)
	}
}

func TestRepoListLongProviderErrorWrapsWithinHeight(t *testing.T) {
	cfg := newCfg(t)
	long := "gh: " + strings.Repeat("very long message ", 15)
	var repos []provider.Repo
	for i := 0; i < 20; i++ {
		repos = append(repos, prepo("o", fmt.Sprintf("r%02d", i)))
	}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model {
		return newRepoListView(c, id, []provider.Provider{&fakeProv{name: "gh", err: errors.New(long)}, &fakeProv{name: "gl", repos: repos}})
	}}}
	m := tea.Model(newModel(cfg))
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 60, Height: 20})
	m, _ = send(t, m, runes("1"))
	v := m.View()
	if !strings.Contains(v, "! gh: very long message") || !strings.Contains(v, "very long message") {
		t.Errorf("the error is missing:\n%s", v)
	}
	if lines := strings.Count(v, "\n"); lines > 20 {
		t.Errorf("the view has %d lines at height 20:\n%s", lines, v)
	}
}

// What is shown is Info.Label, never the raw provider name (which could be a
// token).
func TestRepoListShowsLabelNotName(t *testing.T) {
	const tokenName = "ghp_SYNTHETICTOKENNAME"
	cfg := newCfg(t)
	p := &labelProv{fakeProv{name: tokenName, repos: []provider.Repo{prepo("o", "x")}}, "#2"}
	m := openRepoList(t, cfg, p)
	v := flat(m.View())
	if strings.Contains(v, tokenName) || !strings.Contains(v, "[ ] o/x #2") {
		t.Errorf("expected the label, the name is forbidden:\n%s", v)
	}
	// The search also works with the label, not with the name.
	m = press(t, m, runes("/"))
	m = typeText(t, m, "ghp_")
	if v := m.View(); !strings.Contains(v, "(no matches)") || strings.Contains(v, tokenName) {
		t.Errorf("searching for the name must not find anything:\n%s", v)
	}
	// A saved entry of a provider that is not in the result never shows the raw
	// name from the file.
	if err := config.SaveRepos(cfg.WorkDir, []config.Repo{savedEntry(tokenName+"x", "a/b", "b")}); err != nil {
		t.Fatal(err)
	}
	m = openRepoList(t, cfg, p)
	if v := flat(m.View()); strings.Contains(v, tokenName) || !strings.Contains(v, "a/b (unknown provider) not found") {
		t.Errorf("unknown provider:\n%s", v)
	}
}

type labelProv struct {
	fakeProv
	label string
}

func (l *labelProv) Info() provider.Info {
	return provider.Info{Name: l.name, Label: l.label, Protocol: "https"}
}

func TestRepoListMergeKeepsSavedURLsWhenNewOnesAreInvalid(t *testing.T) {
	cfg := newCfg(t)
	saved := config.Repo{Provider: "gh", Path: "o/a", Dir: "my-dir", SSHURL: "git@old:o/a.git", HTTPSURL: "https://old/o/a.git"}
	if err := config.SaveRepos(cfg.WorkDir, []config.Repo{saved}); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*provider.Repo){
		"both invalid": func(r *provider.Repo) {
			r.SSHURL, r.HTTPSURL = "ext::sh -c evil", "https://tok:en@h/o/a.git"
		},
		"blank": func(r *provider.Repo) { r.SSHURL, r.HTTPSURL = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			r := prepo("o", "a")
			mut(&r)
			m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{r}})
			m = press(t, m, runes("s"))
			got, err := config.LoadRepos(cfg.WorkDir)
			if err != nil || len(got) != 1 || got[0] != saved {
				t.Fatalf("the saved URLs must be kept: %+v, %v", got, err)
			}
		})
	}
	t.Run("valid new URLs are used", func(t *testing.T) {
		r := prepo("o", "a")
		r.SSHURL, r.HTTPSURL = "git@new:o/a.git", "https://new/o/a.git"
		m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{r}})
		press(t, m, runes("s"))
		got, _ := config.LoadRepos(cfg.WorkDir)
		if len(got) != 1 || got[0].SSHURL != "git@new:o/a.git" || got[0].HTTPSURL != "https://new/o/a.git" || got[0].Dir != "my-dir" {
			t.Errorf("saved = %+v", got)
		}
	})
	t.Run("one invalid field", func(t *testing.T) {
		r := prepo("o", "a")
		r.SSHURL, r.HTTPSURL = "git@new2:o/a.git", "https://u:p@new2/o/a.git"
		m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{r}})
		press(t, m, runes("s"))
		got, _ := config.LoadRepos(cfg.WorkDir)
		if len(got) != 1 || got[0].SSHURL != "git@new2:o/a.git" || got[0].HTTPSURL != "https://new/o/a.git" {
			t.Errorf("decide per field: %+v", got)
		}
	})
}

func TestRepoListKeepsSeveralSavedEntriesOfOneRepo(t *testing.T) {
	cfg := newCfg(t)
	saved := []config.Repo{savedEntry("gh", "o/a", "a-one"), savedEntry("gh", "o/a", "a-two"), savedEntry("gh", "o/gone", "g1"), savedEntry("gh", "o/gone", "g2")}
	if err := config.SaveRepos(cfg.WorkDir, saved); err != nil {
		t.Fatal(err)
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b")}})
	v := flat(m.View())
	if strings.Count(v, "[x] o/a gh\n") != 2 || !strings.Contains(v, "Checked: 4 of 5") || strings.Count(v, "o/gone gh not found") != 2 {
		t.Errorf("expected both entries per repo:\n%s", v)
	}
	if strings.Contains(v, "unsaved") {
		t.Errorf("expected no change:\n%s", v)
	}
	press(t, m, runes("s"))
	got, err := config.LoadRepos(cfg.WorkDir)
	if err != nil || fmt.Sprint(got) != fmt.Sprint(saved) {
		t.Fatalf("saved = %+v, %v\nwant %+v", got, err, saved)
	}
}

// Ctrl+C quits the program and cancels the loading of the view first.
func TestRepoListCtrlCCancelsLoading(t *testing.T) {
	cfg := newCfg(t)
	slow := &fakeProv{name: "slow", block: true, started: make(chan struct{}), ctxDone: make(chan struct{})}
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, []provider.Provider{slow}) }}}
	m, cmd := newModel(cfg).Update(runes("1"))
	go runCmd(cmd)
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("loading did not start")
	}
	if _, quit := send(t, m, keyCtrlC); !quit {
		t.Fatal("Ctrl+C should quit")
	}
	select {
	case <-slow.ctxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+C did not cancel the loading")
	}
}

// Every state of the view fills the terminal exactly (width × height).
func TestRepoListLayoutFillsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		w, h := size[0], size[1]
		cfg := newCfg(t)
		gitInit(t, filepath.Join(cfg.WorkDir, "tool"), "git@h:foreign/tool.git")
		m := openRepoList(t, cfg,
			&fakeProv{name: "gh", err: errors.New("gh: " + strings.Repeat("very long message ", 10))},
			&fakeProv{name: "gl", repos: []provider.Repo{prepo("o", "tool"), prepo("o", "a", "archived", "fork", "empty")}},
		)
		m, _ = send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
		checkSizes(t, m, w, h)    // list with a provider error
		m = press(t, m, keySpace) // name collision: prompt
		checkSizes(t, m, w, h)
		m = press(t, m, keyEsc, runes("/"))
		m = typeText(t, m, "zzz")
		checkSizes(t, m, w, h) // search without matches
		m = press(t, m, keyEnter)
		checkSizes(t, m, w, h) // filter without matches applied
	}

	// Loading and error view.
	cfg := newCfg(t)
	orig := menuItems
	defer func() { menuItems = orig }()
	menuItems = []menuItem{{"x", func(c *config.Config, id viewID) tea.Model { return newRepoListView(c, id, nil) }}}
	m, _ := newModel(cfg).Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = m.Update(runes("1"))
	checkSizes(t, m, 80, 24)
}

func TestRepoListLeavePromptFillsTerminal(t *testing.T) {
	m := openRepoList(t, newCfg(t), &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a")}})
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = press(t, m, keySpace, keyEsc)
	if !rv(m).confirm {
		t.Fatal("expected the prompt")
	}
	checkSizes(t, m, 80, 24)
}

// The key bars of the view fit completely into 80 columns.
func TestRepoListKeyBarsFitIn80Columns(t *testing.T) {
	l := newLayout(80, 24)
	for name, keys := range map[string][]keyHint{
		"list": keysRepoList, "search": keysRepoSearch, "name prompt": keysRepoRename,
		"leave": keysRepoLeave, "load": keysRepoLoad, "back": keysRepoBack,
	} {
		bar := l.keyBar(keys)
		for _, k := range keys {
			if !strings.Contains(bar, k.key+" "+k.label) {
				t.Errorf("%s: %q is missing in %q", name, k.key+" "+k.label, bar)
			}
		}
	}
}

// The row under the cursor is the selection bar; without matches there is none.
func TestRepoListCursorRowIsBar(t *testing.T) {
	orig := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(orig)

	m := openRepoList(t, newCfg(t), &fakeProv{name: "gh", repos: []provider.Repo{prepo("o", "a"), prepo("o", "b")}})
	lines := strings.Split(m.View(), "\n")
	if !strings.Contains(lines[3], "\x1b[30;46m") || strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("expected the bar only in the first row:\n%q\n%q", lines[3], lines[4])
	}
	m = press(t, m, keyDown)
	lines = strings.Split(m.View(), "\n")
	if strings.Contains(lines[3], "\x1b[30;46m") || !strings.Contains(lines[4], "\x1b[30;46m") {
		t.Errorf("expected the bar in the second row after ↓:\n%q\n%q", lines[3], lines[4])
	}
	m = press(t, m, runes("/"))
	m = typeText(t, m, "zzz")
	if v := m.View(); !strings.Contains(v, "(no matches)") || strings.Contains(strings.Split(v, "\n")[3], "\x1b[30;46m") {
		t.Errorf("no bar without matches:\n%q", v)
	}
}

// If a prompt is added, the cursor stays visible (the status area always has
// the same height).
func TestRepoListStatusAreaKeepsCursorVisible(t *testing.T) {
	cfg := newCfg(t)
	var repos []provider.Repo
	for i := 0; i < 30; i++ {
		repos = append(repos, prepo("o", fmt.Sprintf("r%02d", i)))
	}
	m := openRepoList(t, cfg, &fakeProv{name: "gh", repos: repos})
	m, _ = send(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	for range 29 {
		m = press(t, m, keyDown)
	}
	for _, k := range []tea.KeyMsg{keySpace, keyEsc, keyEsc} {
		m = press(t, m, k)
		if v := m.View(); !strings.Contains(v, "o/r29") {
			t.Errorf("cursor not visible:\n%s", v)
		}
	}
}
