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
	"github.com/charmbracelet/lipgloss"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
	"checkout-cli/internal/provider"
)

var errStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))

// repoItem ist eine Zeile der Liste: ein Repo der Provider und/oder ein
// gespeicherter Eintrag.
type repoItem struct {
	// entry ist der Eintrag, der beim Speichern geschrieben wird.
	entry config.Repo
	// Kennzeichen des Repos beim Provider.
	archived, fork, empty bool
	// missing: gespeicherter Eintrag, der bei seinem Provider nicht (mehr) gefunden wurde.
	missing bool
	checked bool
	// label ist die Anzeige-Bezeichnung des Providers (Info.Label).
	label string
	// hay ist der kleingeschriebene Suchtext (Provider, Pfad, Name).
	hay string
}

// repoKey identifiziert ein Repo bei einem Provider, itemKey einen Eintrag der
// Liste (ein Repo kann mit verschiedenen dir mehrfach gespeichert sein).
func repoKey(e config.Repo) string { return e.Provider + "\x00" + e.Path }
func itemKey(e config.Repo) string { return repoKey(e) + "\x00" + e.Dir }

// renameState ist die laufende Rückfrage nach einem anderen Verzeichnisnamen
// für Item idx; reason ist der Grund der letzten Ablehnung.
type renameState struct {
	idx           int
	input, reason string
}

// loadedMsg trägt das Ergebnis des Ladens aller Provider.
type loadedMsg struct{ results []provider.Result }

// repoListView ist die Ansicht „Repo-Liste pflegen“.
type repoListView struct {
	id  viewID
	cfg *config.Config
	git *git.Runner

	providers []provider.Provider
	cancel    context.CancelFunc
	ctx       context.Context

	saved     []config.Repo // beim Öffnen gespeicherte Liste
	blocked   error         // LoadRepos ist gescheitert: nur Esc
	loading   bool
	provErrs  []error // Ladefehler je Provider
	items     []repoItem
	baseline  map[string]bool // gespeicherte Auswahl, für „geändert“
	vis       []int           // Indizes der sichtbaren Items
	cursor    int             // Position in vis
	offset    int             // erste angezeigte Position in vis
	showArch  bool
	showFork  bool
	filter    string
	searching bool
	confirm   bool         // Rückfrage beim Verlassen
	rename    *renameState // Rückfrage nach anderem Verzeichnisnamen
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

// Close bricht laufende Ladevorgänge ab. Das Menü ruft es beim Verlassen der
// Ansicht und vor dem Beenden auf.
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

// merge baut die Liste aus den Ladeergebnissen und den gespeicherten Einträgen.
// Mehrere gespeicherte Einträge zum selben Repo (verschiedene dir) bleiben
// getrennte Zeilen.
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
				// Gewählter dir bleibt; frische URLs nur, wenn sie speicherbar sind.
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
			// Fiel der Provider aus, ist unbekannt, ob das Repo noch existiert.
			v.items = append(v.items, repoItem{entry: s, checked: true, missing: !failed[s.Provider]})
		}
	}
	for i := range v.items {
		it := &v.items[i]
		it.label = "(unbekannter Provider)"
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

// refresh berechnet die sichtbaren Zeilen neu. keep ist der Index des Items,
// auf dem der Cursor bleiben soll (-1: Position beibehalten).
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

// errBlock liefert die Fehlerzeilen der Provider, auf die Breite umbrochen.
func (v *repoListView) errBlock() []string {
	var out []string
	for _, e := range v.provErrs {
		text := "! " + safeText(strings.ReplaceAll(e.Error(), "\n", " "))
		out = append(out, strings.Split(errStyle.Width(v.width).Render(text), "\n")...)
	}
	return out
}

// listHeight ist die Zahl der Listenzeilen, die auf den Bildschirm passen.
func (v *repoListView) listHeight() int {
	h := v.height - 8 - len(v.errBlock())
	if h < 3 {
		h = 3
	}
	return h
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

// editInput wendet eine Taste (Zeichen, Leertaste, Backspace) auf einen
// Eingabetext an und meldet, ob sich der Text geändert hat.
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

// dirProblem liefert den Grund, warum Item i den Verzeichnisnamen dir nicht
// bekommen kann, sonst "": Ein anderer angehakter Eintrag nutzt ihn schon, oder
// der Ordner existiert im Startordner und ist kein Klon dieses Repos.
func (v *repoListView) dirProblem(i int, dir string) string {
	for j, o := range v.items {
		if j != i && o.checked && strings.EqualFold(o.entry.Dir, dir) {
			return fmt.Sprintf("Verzeichnisname „%s“ ist schon vergeben", safeText(dir))
		}
	}
	if v.foreignDir(v.items[i].entry, dir) {
		return fmt.Sprintf("Ordner „%s“ existiert im Startordner und gehört nicht zu diesem Repo", safeText(dir))
	}
	return ""
}

// foreignDir meldet, ob <Startordner>/<dir> existiert und kein Klon des Repos e
// ist (kein eigenes Git-Repo oder origin passt zu keiner der Klon-URLs).
func (v *repoListView) foreignDir(e config.Repo, dir string) bool {
	path := filepath.Join(v.cfg.WorkDir, dir)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	// Ohne eigenes .git würde git ein Repo weiter oben finden.
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return true
	}
	origin, err := v.git.OriginURL(context.Background(), path)
	if err != nil {
		return true
	}
	return !sameRemote(origin, e.SSHURL) && !sameRemote(origin, e.HTTPSURL)
}

// sameRemote vergleicht zwei Klon-URLs ohne Beachtung von Groß-/Kleinschreibung,
// abschließendem „/“ und „.git“.
func sameRemote(a, b string) bool {
	norm := func(u string) string {
		return strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(u), "/"), ".git")
	}
	return strings.EqualFold(norm(a), norm(b))
}

// tryCheck hakt Item i an. Gelingt das nicht, liefert es den Grund; collision
// ist gesetzt, wenn ein anderer Verzeichnisname helfen würde.
func (v *repoListView) tryCheck(i int) (reason string, collision bool) {
	e := v.items[i].entry
	if config.ValidateRepos([]config.Repo{e}) != nil {
		return "nicht speicherbar (ungültiger Name oder Klon-URL)", false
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
		v.say("Nicht angehakt: "+reason, true)
	}
}

// checkVisible hakt alle sichtbaren (gefilterten) Einträge an oder ab.
// Einträge mit Namenskollision werden dabei nicht angehakt (keine Rückfrage).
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
		v.say(fmt.Sprintf("%d nicht angehakt (Namenskollision oder nicht speicherbar; einzeln mit Leertaste anhaken)", refused), true)
	}
}

// keyRename bearbeitet die Eingabe eines anderen Verzeichnisnamens. Enter
// prüft den Namen erneut; erst ein brauchbarer Name hakt das Repo an und wird
// als dir gespeichert. Esc bricht ab, das Repo bleibt abgehakt.
func (v *repoListView) keyRename(k tea.KeyMsg) {
	r := v.rename
	switch k.Type {
	case tea.KeyEnter:
		e := v.items[r.idx].entry
		e.Dir = r.input
		if config.ValidateRepos([]config.Repo{e}) != nil {
			r.reason = "Kein gültiger Ordnername (nicht leer, kein /, \\, . oder .. und keine Steuerzeichen)"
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

// save schreibt die angehakten Einträge (sortiert nach Provider, Pfad) und
// meldet, ob es geklappt hat.
func (v *repoListView) save() bool {
	var entries []config.Repo
	for _, it := range v.items { // v.items ist schon nach Provider, Pfad sortiert
		if it.checked {
			entries = append(entries, it.entry)
		}
	}
	if err := config.SaveRepos(v.cfg.WorkDir, entries); err != nil {
		v.say("Speichern fehlgeschlagen: "+safeText(strings.ReplaceAll(err.Error(), "\n", "; ")), true)
		return false
	}
	v.baseline = v.checkedKeys()
	v.say(fmt.Sprintf("gespeichert (%d Repos)", len(entries)), false)
	return true
}

func (v *repoListView) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Repo-Liste pflegen") + "\n")
	line := func(s string) { b.WriteString(lipgloss.NewStyle().MaxWidth(v.width).Render(s) + "\n") }

	if v.blocked != nil {
		b.WriteString("\n")
		// Ohne Kürzen: Das Terminal bricht lange Zeilen um.
		b.WriteString(errStyle.Render("Die Repo-Liste lässt sich nicht lesen:") + "\n")
		for _, l := range strings.Split(v.blocked.Error(), "\n") {
			b.WriteString("  " + safeText(l) + "\n")
		}
		b.WriteString("\n" + hintStyle.Render("Config-Datei korrigieren und neu öffnen. Esc: zurück") + "\n")
		return b.String()
	}
	if v.loading {
		b.WriteString("\n")
		line("Provider-Abfrage lädt…")
		b.WriteString("\n")
		line(hintStyle.Render("Esc: abbrechen und zurück"))
		return b.String()
	}

	checked := 0
	for _, it := range v.items {
		if it.checked {
			checked++
		}
	}
	status := fmt.Sprintf("Angehakt: %d von %d · sichtbar: %d", checked, len(v.items), len(v.vis))
	if v.dirty() {
		status += " · ungespeicherte Änderungen"
	}
	line(hintStyle.Render(status))
	for _, l := range v.errBlock() {
		b.WriteString(l + "\n")
	}
	b.WriteString("\n")

	lh := v.listHeight()
	end := v.offset + lh
	if end > len(v.vis) {
		end = len(v.vis)
	}
	rows := 0
	for pos := v.offset; pos < end; pos++ {
		it := v.items[v.vis[pos]]
		box := "[ ]"
		if it.checked {
			box = "[x]"
		}
		row := box + " " + safeText(it.label) + "  " + safeText(it.entry.Path)
		for _, m := range []struct {
			on   bool
			text string
		}{{it.archived, "[archiviert]"}, {it.fork, "[Fork]"}, {it.empty, "[leer]"}, {it.missing, "[nicht gefunden]"}} {
			if m.on {
				row += " " + m.text
			}
		}
		if pos == v.cursor {
			line(selectedStyle.Render("> " + row))
		} else {
			line("  " + row)
		}
		rows++
	}
	if len(v.vis) == 0 {
		line(hintStyle.Render("  (keine Treffer)"))
		rows++
	}
	for ; rows < lh; rows++ {
		b.WriteString("\n")
	}
	b.WriteString("\n")

	onOff := func(on bool) string {
		if on {
			return "an"
		}
		return "aus"
	}
	switch {
	case v.rename != nil:
		line("Anderer Verzeichnisname für " + safeText(v.items[v.rename.idx].entry.Path) + ": " + safeText(v.rename.input) + "█")
	case v.searching:
		line("Suche: " + safeText(v.filter) + "█")
	case v.filter != "":
		line(hintStyle.Render(fmt.Sprintf("Filter: „%s“ · archivierte: %s · Forks: %s", safeText(v.filter), onOff(v.showArch), onOff(v.showFork))))
	default:
		line(hintStyle.Render(fmt.Sprintf("Archivierte: %s · Forks: %s", onOff(v.showArch), onOff(v.showFork))))
	}
	switch {
	case v.confirm:
		line(selectedStyle.Render("Ungespeicherte Änderungen: s speichern · v verwerfen · Esc abbrechen"))
		line("")
	case v.rename != nil:
		line(errStyle.Render(v.rename.reason))
	case v.msg != "" && v.msgErr:
		line(errStyle.Render(v.msg))
	case v.msg != "":
		line(v.msg)
	default:
		line("")
	}
	if v.rename != nil {
		line(hintStyle.Render("Enter: Name übernehmen und anhaken · Esc: abbrechen, Repo wird nicht angehakt"))
	} else if v.searching {
		line(hintStyle.Render("Enter: Filter übernehmen · Esc: Suche leeren und schließen"))
	} else if !v.confirm {
		line(hintStyle.Render("↑/↓ j/k: bewegen · Leertaste: an/ab · a/n: alle sichtbaren an/ab"))
		line(hintStyle.Render("/: Suche · A: Archivierte · F: Forks · s: speichern · Esc: zurück"))
	}
	return b.String()
}
