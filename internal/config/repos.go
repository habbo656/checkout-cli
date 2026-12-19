package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Repo ist ein Eintrag der Repo-Liste (Abschnitt `repos:` der lokalen Config).
// Alle Felder sind Pflicht.
type Repo struct {
	// Provider ist der Name des Providers aus der Config.
	Provider string
	// Path ist der volle Pfad im Provider, z. B. "sample/foo" oder
	// "gruppe/untergruppe/foo".
	Path string
	// Dir ist der Verzeichnisname im Startordner (eindeutig, ein einfacher
	// Ordnername).
	Dir string
	// SSHURL und HTTPSURL sind die Klon-URLs.
	SSHURL, HTTPSURL string
}

var repoFields = []string{"provider", "path", "dir", "ssh_url", "https_url"}

// HasProvider meldet, ob die Config einen Provider mit diesem Namen enthält.
// Ein Repo-Eintrag mit unbekanntem Provider ist beim Laden kein Fehler; die
// Ansichten markieren ihn mit Hilfe dieser Methode.
func (c *Config) HasProvider(name string) bool {
	for _, p := range c.Providers {
		if p.Name == name {
			return true
		}
	}
	return false
}

// localPath ist die lokale Config im Startordner. Die Repo-Liste gehört zum
// Startordner und liegt immer dort, auch bei --config.
func localPath(workDir string) string { return filepath.Join(workDir, LocalFile) }

// LoadRepos liest die Repo-Liste (`repos:`) aus der lokalen Config im
// Startordner. Fehlt die Datei oder der Abschnitt, ist die Liste leer. Alle
// Fehler der Einträge werden gemeinsam gemeldet, ohne Werte aus der Datei.
func LoadRepos(workDir string) ([]Repo, error) {
	path := localPath(workDir)
	_, doc, err := readDoc(path)
	if err != nil {
		return nil, err
	}
	return reposFromDoc(path, doc)
}

// reposSection liefert den Wert des Schlüssels repos des Dokuments und seine
// Position in top.Content (-1, wenn er fehlt). Ein doppelter Schlüssel ist
// ein Fehler. top ist nil, wenn das Dokument leer ist.
func reposSection(path string, doc *yaml.Node) (top, value *yaml.Node, idx int, err error) {
	if doc == nil || len(doc.Content) == 0 {
		return nil, nil, -1, nil
	}
	top = deref(doc.Content[0])
	if isNull(top) {
		return top, nil, -1, nil
	}
	if top.Kind != yaml.MappingNode {
		return nil, nil, -1, fmt.Errorf("Config %s: die oberste Ebene muss ein Mapping sein", path)
	}
	idx = -1
	for i := 0; i+1 < len(top.Content); i += 2 {
		if k := top.Content[i]; k.Kind == yaml.ScalarNode && k.Value == "repos" {
			if idx >= 0 {
				return nil, nil, -1, fmt.Errorf("Config %s: Zeile %d: Feld repos mehrfach angegeben", path, k.Line)
			}
			idx, value = i, top.Content[i+1]
		}
	}
	return top, value, idx, nil
}

// reposFromDoc wertet den Abschnitt repos eines Dokuments aus.
func reposFromDoc(path string, doc *yaml.Node) ([]Repo, error) {
	_, n, _, err := reposSection(path, doc)
	if err != nil || n == nil {
		return nil, err
	}
	n = deref(n)
	switch {
	case isNull(n):
		return nil, nil
	case n.Kind != yaml.SequenceNode:
		return nil, fmt.Errorf("Config %s: Zeile %d: Feld repos hat nicht den erwarteten Typ (Liste erwartet)", path, n.Line)
	}

	r := &docReader{path: path}
	var repos []Repo
	var lines []int
	for i, item := range n.Content {
		item = deref(item)
		prefix := fmt.Sprintf("repos #%d: ", i+1)
		if item.Kind != yaml.MappingNode {
			r.add(item.Line, prefix, "Eintrag muss ein Mapping sein")
			continue
		}
		f := r.fields(item, repoFields, prefix)
		var e Repo
		for _, s := range []struct {
			field string
			dst   *string
		}{{"provider", &e.Provider}, {"path", &e.Path}, {"dir", &e.Dir}, {"ssh_url", &e.SSHURL}, {"https_url", &e.HTTPSURL}} {
			v, ok := f[s.field]
			if !ok {
				r.add(item.Line, prefix, "%s fehlt", s.field)
				continue
			}
			val, good := r.str(v, prefix, s.field)
			if !good {
				continue
			}
			if val == "" {
				r.add(deref(v).Line, prefix, "%s ist leer", s.field)
				continue
			}
			*s.dst = val
		}
		// Inhaltliche Prüfung wie beim Speichern; Zeile des Eintrags.
		for _, msg := range entryProblems(e, true) {
			r.add(item.Line, prefix, "%s", msg)
		}
		repos = append(repos, e)
		lines = append(lines, item.Line)
	}
	for _, d := range duplicateDirs(repos) {
		r.add(lines[d.idx], fmt.Sprintf("repos #%d: ", d.idx+1), "dir doppelt vergeben (wie repos #%d)", d.first+1)
	}
	if len(r.errs) > 0 {
		return nil, errors.Join(r.errs...)
	}
	return repos, nil
}

// entryProblems prüft den Inhalt eines Eintrags: dir und die Klon-URLs. Leere
// Felder werden hier nicht gemeldet, wenn skipEmpty gesetzt ist (das Laden
// meldet sie schon). Die Meldungen enthalten keine Werte.
func entryProblems(e Repo, skipEmpty bool) []string {
	var out []string
	if e.Dir != "" && !validDir(e.Dir) {
		out = append(out, "dir ist kein einfacher Ordnername (kein /, \\, . oder .. und keine Steuerzeichen)")
	}
	for _, u := range []struct {
		name, val string
		check     func(string) string
	}{{"ssh_url", e.SSHURL, CheckSSHURL}, {"https_url", e.HTTPSURL, CheckHTTPURL}} {
		if u.val == "" && skipEmpty {
			continue
		}
		if reason := u.check(u.val); reason != "" {
			out = append(out, fmt.Sprintf("%s ist keine brauchbare Klon-URL (%s)", u.name, reason))
		}
	}
	return out
}

type dirDup struct{ idx, first int }

// duplicateDirs liefert alle Einträge, deren dir schon bei einem früheren
// Eintrag vorkam, verglichen paarweise mit strings.EqualFold (Unicode-
// Case-Folding, z. B. Σ, σ und ς sind gleich, I und ı nicht), weil manche
// Dateisysteme (macOS, Windows) Groß-/Kleinschreibung so ignorieren. Leere dir
// werden übergangen.
func duplicateDirs(repos []Repo) []dirDup {
	var out []dirDup
	for i, e := range repos {
		if e.Dir == "" {
			continue
		}
		for j := 0; j < i; j++ {
			if strings.EqualFold(e.Dir, repos[j].Dir) {
				out = append(out, dirDup{i, j})
				break
			}
		}
	}
	return out
}

// validDir prüft, dass dir ein einfacher Ordnername ist.
func validDir(dir string) bool {
	if dir == "" || dir == "." || dir == ".." || strings.ContainsAny(dir, `/\`) {
		return false
	}
	for _, c := range dir {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

// validateRepos prüft Einträge vor dem Schreiben nach denselben Regeln wie
// beim Laden. Meldungen nennen nur die Position.
func validateRepos(repos []Repo) error {
	var errs []error
	for i, e := range repos {
		pos := fmt.Sprintf("repos #%d", i+1)
		for _, f := range []struct{ name, val string }{{"provider", e.Provider}, {"path", e.Path}, {"dir", e.Dir}, {"ssh_url", e.SSHURL}, {"https_url", e.HTTPSURL}} {
			if f.val == "" {
				errs = append(errs, fmt.Errorf("%s: %s fehlt", pos, f.name))
			}
		}
		for _, msg := range entryProblems(e, true) {
			errs = append(errs, fmt.Errorf("%s: %s", pos, msg))
		}
	}
	for _, d := range duplicateDirs(repos) {
		errs = append(errs, fmt.Errorf("repos #%d: dir doppelt vergeben (wie repos #%d)", d.idx+1, d.first+1))
	}
	return errors.Join(errs...)
}

// ValidateRepos prüft Einträge nach denselben Regeln wie SaveRepos (Pflichtfelder,
// dir, Klon-URLs, eindeutige dir). Die Meldungen enthalten keine Werte.
func ValidateRepos(repos []Repo) error { return validateRepos(repos) }

// SaveRepos schreibt die Repo-Liste in den Abschnitt `repos:` der lokalen
// Config im Startordner. Nur dieser Knoten wird ersetzt bzw. angehängt; der
// übrige Inhalt und Kommentare bleiben erhalten. Fehlen Datei oder Ordner,
// werden sie angelegt. Die Datei wird atomar ersetzt (temporäre Datei im
// selben Ordner, dann rename); die Rechte einer vorhandenen Datei bleiben
// erhalten, neue Dateien bekommen 0644.
func SaveRepos(workDir string, repos []Repo) error {
	if err := validateRepos(repos); err != nil {
		return fmt.Errorf("Repo-Liste ungültig: %w", err)
	}
	path := localPath(workDir)
	data, doc, err := readDoc(path)
	if err != nil {
		return err
	}
	top, _, idx, err := reposSection(path, doc)
	if err != nil {
		return err
	}

	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, e := range repos {
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, kv := range [][2]string{{"provider", e.Provider}, {"path", e.Path}, {"dir", e.Dir}, {"ssh_url", e.SSHURL}, {"https_url", e.HTTPSURL}} {
			m.Content = append(m.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: kv[0]},
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: kv[1]})
		}
		seq.Content = append(seq.Content, m)
	}
	if len(repos) == 0 {
		seq.Style = yaml.FlowStyle
	}

	var out []byte
	if doc == nil {
		// Datei fehlt, ist leer oder enthält nur Kommentare: vorhandenen Text
		// behalten und den Abschnitt anhängen.
		top := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "repos"}, seq}}
		enc, err := encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{top}})
		if err != nil {
			return err
		}
		out = data
		if len(out) > 0 && !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, '\n')
		}
		out = append(out, enc...)
	} else {
		switch {
		case top == nil:
			return fmt.Errorf("Config %s: die oberste Ebene muss ein Mapping sein", path)
		case isNull(top):
			top.Kind, top.Tag, top.Value, top.Content = yaml.MappingNode, "!!map", "", nil
		}
		if idx >= 0 {
			top.Content[idx+1] = seq
		} else {
			top.Content = append(top.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "repos"}, seq)
		}
		if out, err = encode(doc); err != nil {
			return err
		}
	}
	// Das Ergebnis muss sich so lesen lassen, wie Load/LoadRepos es lesen
	// würden und dieselbe Liste ergeben (z. B. scheitert ein Anker aus dem
	// ersetzten Abschnitt, auf den anderswo verwiesen wird). Sonst bleibt das
	// Original unangetastet.
	if err := verifyRepos(path, out, repos); err != nil {
		return fmt.Errorf("Config wurde nicht geschrieben, das Ergebnis wäre ungültig: %w", err)
	}
	return writeAtomic(path, out)
}

func encode(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("Config konnte nicht kodiert werden: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readDoc liest die Datei als yaml.Node. Fehlt sie oder enthält sie kein
// Dokument (leer, nur Kommentare), ist doc nil. data ist der Dateiinhalt.
func readDoc(path string) (data []byte, doc *yaml.Node, err error) {
	data, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("Config %s nicht lesbar: %w", path, err)
	}
	doc, err = decodeDoc(path, data)
	return data, doc, err
}

// decodeDoc parst data als genau ein YAML-Dokument (nil bei leerem Inhalt).
func decodeDoc(path string, data []byte) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var d yaml.Node
	switch err := dec.Decode(&d); {
	case errors.Is(err, io.EOF):
		return nil, nil
	case err != nil:
		return nil, syntaxError(path, err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("Config %s: enthält mehrere YAML-Dokumente (---), erlaubt ist genau eines", path)
	}
	if len(d.Content) == 0 {
		return nil, nil
	}
	return &d, nil
}

// verifyRepos liest data wie LoadRepos und prüft, dass want herauskommt.
func verifyRepos(path string, data []byte, want []Repo) error {
	doc, err := decodeDoc(path, data)
	if err != nil {
		return err
	}
	got, err := reposFromDoc(path, doc)
	if err != nil {
		return err
	}
	if len(got) != len(want) {
		return fmt.Errorf("Config %s: Repo-Liste nach dem Schreiben nicht lesbar", path)
	}
	for i := range got {
		if got[i] != want[i] {
			return fmt.Errorf("Config %s: Repo-Liste nach dem Schreiben nicht lesbar", path)
		}
	}
	return nil
}

// writeAtomic schreibt data über eine temporäre Datei im selben Ordner und
// benennt sie um. Die Rechte einer vorhandenen Datei bleiben erhalten.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Ordner %s nicht anlegbar: %w", dir, err)
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("Config %s nicht schreibbar: %w", path, err)
	}
	defer os.Remove(tmp.Name()) // nach erfolgreichem rename wirkungslos
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("Config %s nicht schreibbar: %w", path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("Config %s nicht schreibbar: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("Config %s nicht schreibbar: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("Config %s nicht schreibbar: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("Config %s nicht schreibbar: %w", path, err)
	}
	return nil
}
