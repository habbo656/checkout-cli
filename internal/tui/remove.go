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

// removePhase ist der Schritt der Ansicht „Repository entfernen“.
type removePhase int

const (
	remRepos    removePhase = iota // Repo aus der Repo-Liste wählen
	remChecking                    // ungesicherte Arbeit wird ermittelt
	remConfirm                     // Nachfrage vor dem Entfernen
	remRemoving                    // Entfernen läuft
	remResult                      // Ergebnis
)

// errNotRepo meldet einen Ordner, der kein eigenes Git-Repo ist. Er wird nicht
// gelöscht: Es ließe sich nicht prüfen, ob etwas verloren ginge.
var errNotRepo = errors.New("the directory is not a git repo")

// removeRepo ist ein Eintrag der Repo-Liste.
type removeRepo struct {
	entry   config.Repo
	label   string // Bezeichnung des Providers
	missing bool   // der Ordner existiert nicht
}

// removeCheckedMsg trägt die ungesicherte Arbeit von Repo idx.
type removeCheckedMsg struct {
	idx       int
	unsecured git.Unsecured
	err       error
}

// removedMsg meldet das Ende des Entfernens von Repo idx. delErr: der Ordner
// ließ sich nicht löschen (der Eintrag bleibt dann). saveErr: der Eintrag ließ
// sich nicht aus der Repo-Liste nehmen.
type removedMsg struct {
	idx     int
	delErr  error
	saveErr error
}

// removeView ist die Ansicht „Repository entfernen“: Repo wählen, ungesicherte
// Arbeit prüfen, nach Bestätigung den Ordner löschen und den Eintrag aus der
// Repo-Liste nehmen.
type removeView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	ctx    context.Context
	cancel context.CancelFunc

	blocked error // LoadRepos ist gescheitert: nur Esc
	repos   []removeRepo
	phase   removePhase
	repo    int // gewähltes Repo (Index in repos)

	unsecured git.Unsecured // Ergebnis der Prüfung des gewählten Repos
	checkErr  error         // die Prüfung ist gescheitert: nichts wird gelöscht
	removed   *removedMsg   // Ergebnis des Entfernens (nur bei einem Fehler)
	notice    string        // Erfolgsmeldung in der Repo-Auswahl, bis zur nächsten Taste

	cursor, offset int
	width, height  int
}

func newRemoveView(cfg *config.Config, id viewID) *removeView {
	ctx, cancel := context.WithCancel(context.Background())
	v := &removeView{id: id, cfg: cfg, git: git.New(), ctx: ctx, cancel: cancel, width: 80, height: 24}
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

// Close bricht die laufende Prüfung ab. Das Menü ruft es beim Verlassen der
// Ansicht und vor dem Beenden auf.
func (v *removeView) Close() { v.cancel() }

func (v *removeView) leave() (tea.Model, tea.Cmd) { return v, backCmd(v.id) }

func (v *removeView) path() string {
	return filepath.Join(v.cfg.WorkDir, v.repos[v.repo].entry.Dir)
}

func (v *removeView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := v.update(msg)
	// Der Statusbereich ändert seine Höhe mit dem Schritt.
	v.scroll()
	return m, cmd
}

func (v *removeView) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
	case removeCheckedMsg:
		// Ergebnis eines Repos, das der Nutzer inzwischen verlassen hat.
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
			v.removed = &msg
			v.phase = remResult
			return v, nil
		}
		// Erfolg: direkt zurück zur Auswahl ohne den entfernten Eintrag.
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

// toRepos kehrt zur Repo-Auswahl zurück. Der Cursor bleibt auf Index v.repo,
// also auf dem Nachbarn eines entfernten Eintrags, und innerhalb der Liste.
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
			v.phase = remConfirm // nichts zu prüfen
			return v, nil
		}
		v.phase = remChecking
		idx, path, ctx, g := v.repo, v.path(), v.ctx, v.git
		return v, wrapCmd(v.id, func() tea.Msg {
			// Ohne eigenes .git würde git ein Repo weiter oben finden.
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

// remove löscht den Ordner (falls vorhanden) und nimmt den Eintrag danach aus
// der Repo-Liste. Scheitert das Löschen, bleibt der Eintrag erhalten.
func (v *removeView) remove() tea.Cmd {
	v.phase = remRemoving
	idx, r, path, workDir := v.repo, v.repos[v.repo], v.path(), v.cfg.WorkDir
	return wrapCmd(v.id, func() tea.Msg {
		msg := removedMsg{idx: idx}
		if !r.missing {
			if msg.delErr = os.RemoveAll(path); msg.delErr != nil {
				return msg
			}
		}
		msg.saveErr = removeEntry(workDir, r.entry)
		return msg
	})
}

// removeEntry nimmt entry aus der Repo-Liste im Startordner.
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

// listHeight ist die Zahl der Tabellenzeilen, die auf den Bildschirm passen.
// Der Statusbereich unter der Tabelle ist je Schritt verschieden hoch.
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

// Tastenleisten der Ansicht.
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

	// Die Auswahl bleibt in allen Schritten sichtbar, der Cursor steht auf dem
	// gewählten Repo.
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

// footer liefert den Statusbereich unter der Tabelle und die Tastenleiste des
// aktuellen Schritts.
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

// confirmFooter ergänzt die Nachfrage, bei ungesicherter Arbeit mit rot
// hinterlegter Warnung und Auflistung. Passen nicht alle Branches in den
// Statusbereich, werden sie gekürzt; die Nachfrage bleibt sichtbar.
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

// resultFooter ergänzt den Fehler beim Entfernen; ein Erfolg zeigt keine
// Ergebnisansicht, sondern die Auswahl mit Meldung.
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
