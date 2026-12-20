package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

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
var errNotRepo = errors.New("der Ordner ist kein Git-Repo")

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
	removed   *removedMsg   // Ergebnis des Entfernens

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
			label = "(unbekannter Provider)"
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
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		v.width, v.height = msg.Width, msg.Height
		v.scroll()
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
		v.removed = &msg
		v.phase = remResult
	case tea.KeyMsg:
		return v.key(msg.String())
	}
	return v, nil
}

func (v *removeView) key(s string) (tea.Model, tea.Cmd) {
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

// toRepos kehrt zur Repo-Auswahl zurück.
func (v *removeView) toRepos() {
	// Ein entfernter Eintrag verschwindet jetzt aus der Auswahl.
	if res := v.removed; res != nil && res.delErr == nil && res.saveErr == nil {
		v.repos = append(v.repos[:v.repo], v.repos[v.repo+1:]...)
	}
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

// listHeight ist die Zahl der Listenzeilen, die auf den Bildschirm passen.
func (v *removeView) listHeight() int {
	h := v.height - 7
	if h < 3 {
		h = 3
	}
	return h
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
		return "1 Commit"
	}
	return fmt.Sprintf("%d Commits", n)
}

func (v *removeView) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Repository entfernen") + "\n")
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

	if v.phase == remRepos {
		if len(v.repos) == 0 {
			b.WriteString("\n")
			line("Die Repo-Liste ist leer.")
			b.WriteString("\n")
			line(hintStyle.Render("Esc: zurück"))
			return b.String()
		}
		line(hintStyle.Render(fmt.Sprintf("Repo wählen (%d in der Repo-Liste)", len(v.repos))))
		lh := v.listHeight()
		end := v.offset + lh
		if end > len(v.repos) {
			end = len(v.repos)
		}
		rows := 0
		for pos := v.offset; pos < end; pos++ {
			r := v.repos[pos]
			text := safeText(r.label) + "  " + safeText(r.entry.Path)
			if r.missing {
				text += "  (nicht ausgecheckt)"
			}
			if pos == v.cursor {
				line(selectedStyle.Render("> " + text))
			} else {
				line("  " + text)
			}
			rows++
		}
		for ; rows < lh; rows++ {
			b.WriteString("\n")
		}
		b.WriteString("\n\n")
		line(hintStyle.Render("↑/↓ j/k: bewegen · Enter: Repo entfernen · Esc: zurück"))
		return b.String()
	}

	r := v.repos[v.repo]
	line(hintStyle.Render(safeText(r.label) + " " + safeText(r.entry.Path)))
	b.WriteString("\n")
	switch v.phase {
	case remChecking:
		line("Ungesicherte Arbeit wird geprüft…")
		b.WriteString("\n")
		line(hintStyle.Render("Esc: abbrechen und zurück"))
	case remConfirm:
		v.confirmView(&b, line, r)
	case remRemoving:
		line("Entfernen läuft…")
	case remResult:
		v.resultView(&b, line, r)
	}
	return b.String()
}

// confirmView zeigt die Nachfrage, bei ungesicherter Arbeit mit Auflistung und
// Warnung.
func (v *removeView) confirmView(b *strings.Builder, line func(string), r removeRepo) {
	if v.checkErr != nil {
		line(errStyle.Render("! Ungesicherte Arbeit lässt sich nicht prüfen: " + errText(v.checkErr)))
		line("Das Repo wird nicht entfernt.")
		b.WriteString("\n")
		line(hintStyle.Render("Esc: zurück"))
		return
	}
	if r.missing {
		line("Der Ordner " + safeText(r.entry.Dir) + " ist nicht vorhanden.")
	}
	if v.unsecured.Any() {
		line(errStyle.Render("! Warnung: Ungesicherte Arbeit geht beim Entfernen verloren!"))
		if v.unsecured.Changes {
			line("  - uncommittete Änderungen (auch neue, nicht versionierte Dateien)")
		}
		limit := v.height - 12
		if limit < 3 {
			limit = 3
		}
		for i, br := range v.unsecured.Branches {
			if i == limit {
				line(fmt.Sprintf("  - … und %d weitere Branches mit ungepushten Commits", len(v.unsecured.Branches)-limit))
				break
			}
			if br.NoUpstream {
				line("  - Branch " + safeText(br.Name) + ": " + commits(br.Ahead) + " in keinem Remote-Branch (kein Upstream)")
			} else {
				line("  - Branch " + safeText(br.Name) + ": " + commits(br.Ahead) + " vor dem Upstream")
			}
		}
		b.WriteString("\n")
	}
	if r.missing {
		line("? Eintrag " + safeText(r.entry.Path) + " aus der Repo-Liste entfernen?")
	} else {
		line("? Ordner " + safeText(r.entry.Dir) + " löschen und " + safeText(r.entry.Path) + " aus der Repo-Liste entfernen?")
	}
	line("1 Entfernen · 2 Abbrechen")
	line(hintStyle.Render("Esc: abbrechen"))
}

// resultView zeigt das Ergebnis des Entfernens.
func (v *removeView) resultView(b *strings.Builder, line func(string), r removeRepo) {
	res := v.removed
	switch {
	case res.delErr != nil:
		line(errStyle.Render("! Der Ordner ließ sich nicht löschen: " + errText(res.delErr)))
		line("Der Eintrag bleibt in der Repo-Liste erhalten.")
	case res.saveErr != nil:
		if !r.missing {
			line("Der Ordner wurde gelöscht.")
		}
		line(errStyle.Render("! Der Eintrag ließ sich nicht aus der Repo-Liste entfernen: " + errText(res.saveErr)))
	case r.missing:
		line("Eintrag entfernt (der Ordner war nicht vorhanden).")
	default:
		line("Ordner gelöscht und Eintrag entfernt.")
	}
	b.WriteString("\n")
	line(hintStyle.Render("Esc: zurück zur Repo-Auswahl"))
}
