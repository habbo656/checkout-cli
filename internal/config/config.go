// Package config lädt und validiert die Konfiguration von checkout-cli.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// LocalFile ist der Pfad der lokalen Config relativ zum Startordner.
const LocalFile = ".checkout-cli/config.yaml"

// ErrExampleCreated wird zurückgegeben, wenn keine Config existierte und
// eine Beispiel-Config angelegt wurde.
var ErrExampleCreated = errors.New("Beispiel-Config angelegt")

type Config struct {
	TargetDir string
	Providers []Provider

	// targetDirSet unterscheidet ein explizit (auch leer) gesetztes
	// target_dir von einem fehlenden.
	targetDirSet bool
	// targetDirBad: target_dir hatte den falschen Typ und wurde schon gemeldet.
	targetDirBad bool
}

type Provider struct {
	Name     string
	Type     string
	BaseURL  string
	TokenEnv string
	Protocol string
	Orgs     []string
	Groups   []string

	// orgsSet und groupsSet unterscheiden ein explizit (auch leer) gesetztes
	// Feld von einem fehlenden.
	orgsSet, groupsSet bool
	// badFields enthält Felder, die beim Einlesen schon als fehlerhaft
	// (falscher Typ) gemeldet wurden; Validate meldet sie nicht erneut.
	badFields map[string]bool
	// dupReported: doppelter Name wurde schon beim Einlesen gemeldet.
	dupReported bool
}

// Label ist die Bezeichnung des Providers in Meldungen: sein Name, wenn er
// harmlos ist (siehe providerLabel), sonst seine Position pos (1-basiert) als "#N".
func (p Provider) Label(pos int) string { return providerLabel(p.Name, pos) }

// Token liefert den Token aus der konfigurierten Umgebungsvariable.
func (p Provider) Token() string { return os.Getenv(p.TokenEnv) }

type Options struct {
	// ExplicitPath (Flag --config) ersetzt lokale und Root-Config.
	ExplicitPath string
	// WorkDir ist der Startordner, in dem die lokale Config gesucht wird.
	WorkDir string
	// RootPath ist der Pfad der Root-Config.
	RootPath string
}

// DefaultRootPath liefert $XDG_CONFIG_HOME/checkout-cli/config.yaml,
// ersatzweise ~/.config/checkout-cli/config.yaml.
func DefaultRootPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "checkout-cli", "config.yaml"), nil
}

// Load lädt, führt zusammen und validiert die Config. Fehler aus Dateien und
// Validierung werden, soweit möglich, gemeinsam gemeldet.
func Load(opts Options) (*Config, error) {
	var errs []error
	fatal := false
	read := func(path string, optional bool) *Config {
		var c *Config
		var err error
		if optional {
			c, err = readOptional(path)
		} else {
			c, err = readFile(path)
		}
		if err != nil {
			errs = append(errs, err)
			if c == nil {
				fatal = true
			}
		}
		return c
	}

	var cfg *Config
	if opts.ExplicitPath != "" {
		cfg = read(opts.ExplicitPath, false)
		if fatal {
			return nil, errors.Join(errs...)
		}
	} else {
		root := read(opts.RootPath, true)
		local := read(filepath.Join(opts.WorkDir, LocalFile), true)
		if fatal {
			return nil, errors.Join(errs...)
		}
		if root == nil && local == nil {
			if err := writeExample(opts.RootPath); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %s", ErrExampleCreated, opts.RootPath)
		}
		cfg = merge(root, local)
	}
	if err := cfg.Validate(); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return cfg, nil
}

// readOptional liest eine Datei, die fehlen darf. Fehlt sie, ist das Ergebnis (nil, nil).
func readOptional(path string) (*Config, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return readFile(path)
}

// readFile liest eine Config-Datei. Ist das Ergebnis nicht nil, ist die Config
// (teilweise) nutzbar, und ein zusätzlicher Fehler enthält die gesammelten
// Dateifehler (unbekannte Felder, falsche Typen, doppelte Provider, mehrere
// Dokumente). Bei nil ist die Datei nicht lesbar oder kein gültiges YAML.
//
// Die Datei wird als yaml.Node gelesen und feldweise ausgewertet. So lassen
// sich mehrere Fehler pro Provider melden, und es landen keine Werte aus der
// Datei in Fehlermeldungen.
func readFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Config %s nicht lesbar: %w", path, err)
	}
	r := &docReader{path: path}
	multiDocErr := fmt.Errorf("Config %s: enthält mehrere YAML-Dokumente (---), erlaubt ist genau eines", path)

	var cfg *Config
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	switch err := dec.Decode(&doc); {
	case errors.Is(err, io.EOF):
		cfg = &Config{}
	case err != nil:
		errs := []error{syntaxError(path, err)}
		if hasExtraDocuments(data) {
			// Heuristik: die Datei ließ sich nicht parsen.
			errs = append(errs, fmt.Errorf("Config %s: möglicherweise mehrere YAML-Dokumente (---), erlaubt ist genau eines", path))
		}
		return nil, errors.Join(errs...)
	default:
		cfg = r.config(&doc)
		r.checkDuplicates(cfg)
		var extra yaml.Node
		if err := dec.Decode(&extra); err == nil {
			r.errs = append(r.errs, multiDocErr)
		} else if !errors.Is(err, io.EOF) {
			// Das erste Dokument ist nutzbar und wird trotzdem validiert (und
			// ggf. gemergt); die Fehler werden gemeinsam gemeldet.
			r.errs = append(r.errs, multiDocErr, syntaxError(path, err))
		}
	}
	if cfg.TargetDir != "" {
		dir, err := resolveDir(cfg.TargetDir, filepath.Dir(path))
		if err != nil {
			// Gesammelte Fehler nicht verwerfen; der Wert wird nicht ausgegeben.
			r.errs = append(r.errs, fmt.Errorf("Config %s: target_dir lässt sich nicht auflösen (Home-Verzeichnis unbekannt)", path))
			cfg.TargetDir = ""
			cfg.targetDirBad = true
		} else {
			cfg.TargetDir = dir
		}
	}
	return cfg, errors.Join(r.errs...)
}

var (
	yamlLineRe = regexp.MustCompile(`line (\d+)`)
	docMarkRe  = regexp.MustCompile(`^---([ \t].*)?$`)
)

// syntaxError meldet einen YAML-Syntaxfehler, ohne Inhalte der Datei
// auszugeben (der Decoder-Text kann Werte enthalten).
func syntaxError(path string, err error) error {
	if m := yamlLineRe.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("Config %s ist kein gültiges YAML (Zeile %s)", path, m[1])
	}
	return fmt.Errorf("Config %s ist kein gültiges YAML", path)
}

// hasExtraDocuments erkennt zeilenweise einen zweiten Dokumentstart (---),
// auch wenn die Datei sich wegen eines Syntaxfehlers nicht parsen lässt.
func hasExtraDocuments(data []byte) bool {
	started := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if docMarkRe.MatchString(line) {
			if started {
				return true
			}
			started = true
			continue
		}
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
			started = true
		}
	}
	return false
}

// docReader wertet einen YAML-Knotenbaum aus und sammelt Fehler. Meldungen
// enthalten nur feste Feldnamen, Zeilennummern und den Providernamen (falls
// harmlos), nie Werte aus der Datei.
type docReader struct {
	path string
	errs []error
}

func (r *docReader) add(line int, prefix, format string, a ...any) {
	r.errs = append(r.errs, fmt.Errorf("Config %s: Zeile %d: %s%s", r.path, line, prefix, fmt.Sprintf(format, a...)))
}

// checkDuplicates meldet doppelte Providernamen innerhalb der Datei. Der
// zweite Eintrag bleibt erhalten und wird später voll validiert; sein Flag
// verhindert nur die doppelte Meldung in Validate. Außerdem wird base_url
// um einen abschließenden "/" bereinigt.
func (r *docReader) checkDuplicates(cfg *Config) {
	seen := map[string]bool{}
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		p.BaseURL = strings.TrimRight(p.BaseURL, "/")
		if p.Name != "" && seen[p.Name] {
			p.dupReported = true
			r.errs = append(r.errs, fmt.Errorf("Config %s: provider %s: name doppelt vergeben", r.path, providerLabel(p.Name, i+1)))
		}
		seen[p.Name] = true
	}
}

func deref(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" }

// isText prüft, ob n ein Textwert ist (Tag !!str, also auch in Anführungszeichen).
// Zahlen, Booleans, !!binary und andere Tags sind kein Text.
func isText(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" }

var (
	configFields   = []string{"target_dir", "providers"}
	providerFields = []string{"name", "type", "base_url", "token_env", "protocol", "orgs", "groups"}
)

func (r *docReader) config(doc *yaml.Node) *Config {
	cfg := &Config{}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return cfg
	}
	top := deref(doc.Content[0])
	if isNull(top) {
		return cfg
	}
	if top.Kind != yaml.MappingNode {
		r.add(top.Line, "", "die oberste Ebene muss ein Mapping mit target_dir und providers sein")
		return cfg
	}
	f := r.fields(top, configFields, "")
	if n, ok := f["target_dir"]; ok {
		cfg.targetDirSet = true
		var ok bool
		cfg.TargetDir, ok = r.str(n, "", "target_dir")
		cfg.targetDirBad = !ok
	}
	n, ok := f["providers"]
	if !ok {
		return cfg
	}
	n = deref(n)
	switch {
	case isNull(n):
	case n.Kind != yaml.SequenceNode:
		r.add(n.Line, "", "Feld providers hat nicht den erwarteten Typ (Liste erwartet)")
	default:
		for i, item := range n.Content {
			item = deref(item)
			if item.Kind != yaml.MappingNode {
				r.add(item.Line, "", "provider #%d: Eintrag muss ein Mapping sein", i+1)
				cfg.Providers = append(cfg.Providers, Provider{badFields: map[string]bool{"name": true, "type": true, "base_url": true, "token_env": true, "protocol": true}})
				continue
			}
			cfg.Providers = append(cfg.Providers, r.provider(item, i+1))
		}
	}
	return cfg
}

// fields liefert die Felder eines Mappings. Unbekannte und mehrfach
// angegebene Schlüssel werden gemeldet; unbekannte Schlüssel nie mit Namen.
func (r *docReader) fields(n *yaml.Node, known []string, prefix string) map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.ScalarNode && k.ShortTag() == "!!merge" {
			r.add(k.Line, prefix, "YAML-Merge-Key << wird nicht unterstützt")
			continue
		}
		if k.Kind != yaml.ScalarNode || !contains(known, k.Value) {
			r.add(k.Line, prefix, "unbekanntes Feld")
			continue
		}
		if _, dup := out[k.Value]; dup {
			r.add(k.Line, prefix, "Feld %s mehrfach angegeben", k.Value)
			continue
		}
		out[k.Value] = v
	}
	return out
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// str liest ein Textfeld. Ein leeres/null-Feld ergibt "" (gesetzt, aber leer).
func (r *docReader) str(n *yaml.Node, prefix, field string) (string, bool) {
	n = deref(n)
	if isNull(n) {
		return "", true
	}
	if !isText(n) {
		r.add(n.Line, prefix, "Feld %s hat nicht den erwarteten Typ (Text erwartet)", field)
		return "", false
	}
	return n.Value, true
}

// list liest eine Liste von Texten.
func (r *docReader) list(n *yaml.Node, prefix, field string) ([]string, bool) {
	n = deref(n)
	if isNull(n) {
		return nil, true
	}
	if n.Kind != yaml.SequenceNode {
		r.add(n.Line, prefix, "Feld %s hat nicht den erwarteten Typ (Liste erwartet)", field)
		return nil, false
	}
	var out []string
	ok := true
	for _, item := range n.Content {
		item = deref(item)
		if !isText(item) {
			r.add(item.Line, prefix, "Feld %s hat nicht den erwarteten Typ (Liste von Texten erwartet)", field)
			ok = false
			continue
		}
		out = append(out, item.Value)
	}
	return out, ok
}

func (r *docReader) provider(n *yaml.Node, idx int) Provider {
	p := Provider{badFields: map[string]bool{}}
	// Name vorab lesen, damit alle Meldungen den Provider benennen können.
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k, v := n.Content[i], deref(n.Content[i+1]); k.Kind == yaml.ScalarNode && k.Value == "name" && isText(v) {
			p.Name = v.Value
		}
	}
	prefix := "provider " + providerLabel(p.Name, idx) + ": "
	f := r.fields(n, providerFields, prefix)
	for _, s := range []struct {
		field string
		dst   *string
	}{{"name", &p.Name}, {"type", &p.Type}, {"base_url", &p.BaseURL}, {"token_env", &p.TokenEnv}, {"protocol", &p.Protocol}} {
		if v, ok := f[s.field]; ok {
			val, good := r.str(v, prefix, s.field)
			if !good {
				p.badFields[s.field] = true
				continue
			}
			*s.dst = val
		}
	}
	if v, ok := f["orgs"]; ok {
		p.orgsSet = true
		p.Orgs, _ = r.list(v, prefix, "orgs")
	}
	if v, ok := f["groups"]; ok {
		p.groupsSet = true
		p.Groups, _ = r.list(v, prefix, "groups")
	}
	return p
}

func resolveDir(dir, base string) (string, error) {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	return filepath.Clean(dir), nil
}

// merge: ein gesetztes lokales target_dir (auch leer) überschreibt Root; Provider mit gleichem Namen
// werden vollständig ersetzt, neue ergänzt.
func merge(root, local *Config) *Config {
	if root == nil {
		return local
	}
	if local == nil {
		return root
	}
	out := &Config{TargetDir: root.TargetDir, targetDirSet: root.targetDirSet, targetDirBad: root.targetDirBad}
	if local.targetDirSet || local.TargetDir != "" {
		out.TargetDir = local.TargetDir
		out.targetDirSet = true
		out.targetDirBad = local.targetDirBad
	}
	idx := map[string]int{}
	for _, p := range root.Providers {
		idx[p.Name] = len(out.Providers)
		out.Providers = append(out.Providers, p)
	}
	replaced := map[int]bool{}
	for _, p := range local.Providers {
		// Ein zweiter lokaler Eintrag mit gleichem Namen ersetzt den ersten
		// nicht, damit er ebenfalls validiert wird.
		if i, ok := idx[p.Name]; ok && p.Name != "" && !replaced[i] {
			out.Providers[i] = p
			replaced[i] = true
			continue
		}
		out.Providers = append(out.Providers, p)
	}
	return out
}

// Validate prüft alle Felder und meldet sämtliche Fehler gemeinsam. Meldungen
// geben keine Config-Werte aus (außer einem harmlosen Providernamen), damit
// versehentlich eingetragene Tokens nirgends auftauchen.
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	switch {
	case c.targetDirBad:
	case c.TargetDir == "" && c.targetDirSet:
		add("target_dir ist leer")
	case c.TargetDir == "":
		add("target_dir fehlt")
	default:
		if fi, err := os.Stat(c.TargetDir); err != nil || !fi.IsDir() {
			add("target_dir existiert nicht oder ist kein Verzeichnis")
		}
	}
	if len(c.Providers) == 0 {
		add("keine providers konfiguriert")
	}
	seen := map[string]bool{}
	for i, p := range c.Providers {
		label := providerLabel(p.Name, i+1)
		bad := func(field string) bool { return p.badFields[field] }

		if p.Name == "" {
			if !bad("name") {
				add("provider %s: name fehlt", label)
			}
		} else if seen[p.Name] && !p.dupReported {
			add("provider %s: name doppelt vergeben", label)
		}
		seen[p.Name] = true

		switch {
		case bad("type"):
		case p.Type == "":
			add("provider %s: type fehlt", label)
		case p.Type == "github":
			if p.groupsSet || len(p.Groups) > 0 {
				add("provider %s: groups gilt nur für gitlab, für github orgs verwenden", label)
			}
		case p.Type == "gitlab":
			if p.orgsSet || len(p.Orgs) > 0 {
				add("provider %s: orgs gilt nur für github, für gitlab groups verwenden", label)
			}
		default:
			add("provider %s: type ungültig (erlaubt: github, gitlab)", label)
		}
		switch {
		case bad("base_url"):
		case p.BaseURL == "":
			add("provider %s: base_url fehlt", label)
		default:
			if msg := checkBaseURL(p.BaseURL); msg != "" {
				add("provider %s: %s", label, msg)
			}
		}
		switch {
		case bad("protocol"):
		case p.Protocol == "":
			add("provider %s: protocol fehlt", label)
		case p.Protocol != "ssh" && p.Protocol != "https":
			add("provider %s: protocol ungültig (erlaubt: ssh, https)", label)
		}
		switch {
		case bad("token_env"):
		case p.TokenEnv == "":
			add("provider %s: token_env fehlt", label)
		case !looksLikeEnvName(p.TokenEnv):
			add("provider %s: token_env muss der Name einer Umgebungsvariable sein (z. B. GITHUB_TOKEN)", label)
		case p.Token() == "":
			add("provider %s: die in token_env angegebene Umgebungsvariable ist nicht gesetzt", label)
		}
	}
	return errors.Join(errs...)
}

const maxLabelLen = 40

var (
	envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	labelRe   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// tokenPrefixes sind bekannte Token-Präfixe; so beginnende Werte gelten
	// weder als Variablenname noch als harmloser Providername.
	tokenPrefixes = []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat"}
)

func hasTokenPrefix(s string) bool {
	s = strings.ToLower(s)
	for _, prefix := range tokenPrefixes {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// looksLikeEnvName prüft, ob s wie der Name einer Umgebungsvariable aussieht
// und nicht wie ein Token.
func looksLikeEnvName(s string) bool {
	return envNameRe.MatchString(s) && !hasTokenPrefix(s)
}

// providerLabel ist die Bezeichnung des Providers in Meldungen: sein Name,
// wenn er harmlos ist (höchstens 40 Zeichen, nur A-Z a-z 0-9 _ -, kein
// bekanntes Token-Präfix), sonst die Position "#N" (1-basiert).
func providerLabel(name string, pos int) string {
	if name != "" && len(name) <= maxLabelLen && labelRe.MatchString(name) && !hasTokenPrefix(name) {
		return name
	}
	return fmt.Sprintf("#%d", pos)
}

// checkBaseURL prüft, dass base_url eine Server-Adresse ohne API-Pfad ist.
// Ein abschließender "/" ist erlaubt. Gibt bei Fehlern die Meldung zurück.
// Die URL selbst wird nie ausgegeben, da sie Zugangsdaten enthalten könnte.
func checkBaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "base_url ist keine gültige URL"
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "base_url muss mit http:// oder https:// beginnen"
	}
	if u.User != nil {
		return "base_url darf keine Zugangsdaten (user:passwort@) enthalten, Tokens gehören in die Umgebungsvariable aus token_env"
	}
	host := u.Hostname()
	if host == "" {
		return "base_url enthält keinen Host"
	}
	if strings.EqualFold(strings.TrimRight(host, "."), "api.github.com") {
		return "base_url ist die API-Adresse von GitHub; stattdessen https://github.com verwenden"
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if strings.EqualFold(seg, "api") {
			return "base_url enthält einen API-Pfad: base_url ist die Server-Adresse ohne API-Pfad (z. B. https://github.com, nicht .../api/v3)"
		}
	}
	return ""
}

const example = `# Konfiguration für checkout-cli.
# Lokale Ergänzungen: .checkout-cli/config.yaml im Startordner.
# Provider mit gleichem Namen ersetzen dort den Eintrag aus dieser Datei.

# Ordner für alle Checkouts (~ und Pfade relativ zu dieser Datei erlaubt).
target_dir: ~/Projects

providers:
  - name: github
    type: github
    base_url: https://github.com   # Server-Adresse, ohne API-Pfad
    token_env: GITHUB_TOKEN
    protocol: ssh          # ssh | https
    # orgs: [meine-org]    # optional
  - name: gitlab
    type: gitlab
    base_url: https://gitlab.com
    token_env: GITLAB_TOKEN
    protocol: ssh
    # groups: [meine-gruppe]  # optional
`

func writeExample(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(example), 0o644)
}
