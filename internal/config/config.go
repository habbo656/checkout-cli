// Package config loads and validates the configuration of checkout-cli.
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

// LocalFile is the path of the local config relative to the start directory.
const LocalFile = ".checkout-cli/config.yaml"

// ErrExampleCreated is returned when no config existed and an example config
// was created.
var ErrExampleCreated = errors.New("example config created")

type Config struct {
	Providers []Provider

	// WorkDir is the start directory. It holds the repos
	// (<WorkDir>/<directory>) and the local config. It is set by the caller
	// (main), not from a file; Load does not fill it in.
	WorkDir string
}

type Provider struct {
	Name     string
	Type     string
	BaseURL  string
	TokenEnv string
	Protocol string
	Orgs     []string
	Groups   []string

	// orgsSet and groupsSet tell a field that is set explicitly (even if empty)
	// from a missing one.
	orgsSet, groupsSet bool
	// badFields holds fields that were already reported as faulty (wrong type)
	// while reading; Validate does not report them again.
	badFields map[string]bool
	// dupReported: the duplicate name was already reported while reading.
	dupReported bool
}

// Label is what messages call the provider: its name if that is harmless (see
// providerLabel), otherwise its position pos (1-based) as "#N".
func (p Provider) Label(pos int) string { return providerLabel(p.Name, pos) }

// Token returns the token from the configured environment variable.
func (p Provider) Token() string { return os.Getenv(p.TokenEnv) }

type Options struct {
	// ExplicitPath (flag --config) replaces the local and the root config.
	ExplicitPath string
	// WorkDir is the start directory in which the local config is looked up.
	WorkDir string
	// RootPath is the path of the root config.
	RootPath string
}

// DefaultRootPath returns $XDG_CONFIG_HOME/checkout-cli/config.yaml, or else
// ~/.config/checkout-cli/config.yaml.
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

// Load loads, merges and validates the config. Errors from files and from
// validation are reported together where possible.
func Load(opts Options) (*Config, error) {
	var errs []error
	fatal := false
	read := func(path string, optional, allowRepos bool) *Config {
		var c *Config
		var err error
		if optional {
			c, err = readOptional(path, allowRepos)
		} else {
			c, err = readFile(path, allowRepos)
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
		cfg = read(opts.ExplicitPath, false, false)
		if fatal {
			return nil, errors.Join(errs...)
		}
	} else {
		root := read(opts.RootPath, true, false)
		local := read(filepath.Join(opts.WorkDir, LocalFile), true, true)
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

// readOptional reads a file that may be missing. If it is, the result is (nil,
// nil).
func readOptional(path string, allowRepos bool) (*Config, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return readFile(path, allowRepos)
}

// readFile reads a config file. If the result is not nil, the config is
// (partly) usable, and an additional error holds the collected file errors
// (unknown fields, wrong types, duplicate providers, several documents). If it
// is nil, the file cannot be read or is not valid YAML.
//
// The file is read as a yaml.Node and evaluated field by field. This way
// several errors per provider can be reported, and no values from the file end
// up in error messages.
func readFile(path string, allowRepos bool) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config %s cannot be read: %w", path, err)
	}
	r := &docReader{path: path, allowRepos: allowRepos}
	multiDocErr := fmt.Errorf("config %s: contains multiple YAML documents (---), only one is allowed", path)

	var cfg *Config
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	switch err := dec.Decode(&doc); {
	case errors.Is(err, io.EOF):
		cfg = &Config{}
	case err != nil:
		errs := []error{syntaxError(path, err)}
		if hasExtraDocuments(data) {
			// Heuristic: the file could not be parsed.
			errs = append(errs, fmt.Errorf("config %s: possibly multiple YAML documents (---), only one is allowed", path))
		}
		return nil, errors.Join(errs...)
	default:
		cfg = r.config(&doc)
		r.checkDuplicates(cfg)
		var extra yaml.Node
		if err := dec.Decode(&extra); err == nil {
			r.errs = append(r.errs, multiDocErr)
		} else if !errors.Is(err, io.EOF) {
			// The first document is usable and is validated (and merged, if
			// applicable) anyway; the errors are reported together.
			r.errs = append(r.errs, multiDocErr, syntaxError(path, err))
		}
	}
	return cfg, errors.Join(r.errs...)
}

var (
	yamlLineRe = regexp.MustCompile(`line (\d+)`)
	docMarkRe  = regexp.MustCompile(`^---([ \t].*)?$`)
)

// syntaxError reports a YAML syntax error without printing contents of the file
// (the decoder's text can contain values).
func syntaxError(path string, err error) error {
	if m := yamlLineRe.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("config %s is not valid YAML (line %s)", path, m[1])
	}
	return fmt.Errorf("config %s is not valid YAML", path)
}

// hasExtraDocuments detects a second document start (---) line by line, even if
// the file cannot be parsed because of a syntax error.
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

// docReader evaluates a YAML node tree and collects errors. Messages contain
// only fixed field names, line numbers and the provider name (if harmless),
// never values from the file.
type docReader struct {
	path string
	errs []error
	// allowRepos: the repos section is allowed (only in the local config). Its
	// contents are checked by LoadRepos; Load ignores them.
	allowRepos bool
}

func (r *docReader) add(line int, prefix, format string, a ...any) {
	r.errs = append(r.errs, fmt.Errorf("config %s: line %d: %s%s", r.path, line, prefix, fmt.Sprintf(format, a...)))
}

// checkDuplicates reports duplicate provider names within the file. The second
// entry is kept and fully validated later; its flag only prevents the duplicate
// message in Validate. It also strips a trailing "/" from base_url.
func (r *docReader) checkDuplicates(cfg *Config) {
	seen := map[string]bool{}
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		p.BaseURL = strings.TrimRight(p.BaseURL, "/")
		if p.Name != "" && seen[p.Name] {
			p.dupReported = true
			r.errs = append(r.errs, fmt.Errorf("config %s: provider %s: duplicate name", r.path, providerLabel(p.Name, i+1)))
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

// isText checks whether n is a text value (tag !!str, so also in quotes).
// Numbers, booleans, !!binary and other tags are not text.
func isText(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" }

var (
	configFields   = []string{"target_dir", "providers", "repos"} // target_dir only to reject it specifically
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
		r.add(top.Line, "", "the top level must be a mapping with providers")
		return cfg
	}
	f := r.fields(top, configFields, "")
	if n, ok := f["target_dir"]; ok {
		r.add(n.Line, "", "target_dir is no longer supported; repos live in the start directory")
	}
	if n, ok := f["repos"]; ok && !r.allowRepos {
		r.add(n.Line, "", "repos is only allowed in the local config (%s in the start directory)", LocalFile)
	}
	n, ok := f["providers"]
	if !ok {
		return cfg
	}
	n = deref(n)
	switch {
	case isNull(n):
	case n.Kind != yaml.SequenceNode:
		r.add(n.Line, "", "field providers does not have the expected type (expected a list)")
	default:
		for i, item := range n.Content {
			item = deref(item)
			if item.Kind != yaml.MappingNode {
				r.add(item.Line, "", "provider #%d: entry must be a mapping", i+1)
				cfg.Providers = append(cfg.Providers, Provider{badFields: map[string]bool{"name": true, "type": true, "base_url": true, "token_env": true, "protocol": true}})
				continue
			}
			cfg.Providers = append(cfg.Providers, r.provider(item, i+1))
		}
	}
	return cfg
}

// fields returns the fields of a mapping. Unknown keys and keys given more than
// once are reported; unknown keys never by name.
func (r *docReader) fields(n *yaml.Node, known []string, prefix string) map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.ScalarNode && k.ShortTag() == "!!merge" {
			r.add(k.Line, prefix, "YAML merge key << is not supported")
			continue
		}
		if k.Kind != yaml.ScalarNode || !contains(known, k.Value) {
			r.add(k.Line, prefix, "unknown field")
			continue
		}
		if _, dup := out[k.Value]; dup {
			r.add(k.Line, prefix, "field %s given more than once", k.Value)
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

// str reads a text field. An empty/null field yields "" (set, but empty).
func (r *docReader) str(n *yaml.Node, prefix, field string) (string, bool) {
	n = deref(n)
	if isNull(n) {
		return "", true
	}
	if !isText(n) {
		r.add(n.Line, prefix, "field %s does not have the expected type (expected text)", field)
		return "", false
	}
	return n.Value, true
}

// list reads a list of texts.
func (r *docReader) list(n *yaml.Node, prefix, field string) ([]string, bool) {
	n = deref(n)
	if isNull(n) {
		return nil, true
	}
	if n.Kind != yaml.SequenceNode {
		r.add(n.Line, prefix, "field %s does not have the expected type (expected a list)", field)
		return nil, false
	}
	var out []string
	ok := true
	for _, item := range n.Content {
		item = deref(item)
		if !isText(item) {
			r.add(item.Line, prefix, "field %s does not have the expected type (expected a list of text values)", field)
			ok = false
			continue
		}
		out = append(out, item.Value)
	}
	return out, ok
}

func (r *docReader) provider(n *yaml.Node, idx int) Provider {
	p := Provider{badFields: map[string]bool{}}
	// Read the name first, so that all messages can name the provider.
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

// merge: providers with the same name are replaced completely, new ones are
// added.
func merge(root, local *Config) *Config {
	if root == nil {
		return local
	}
	if local == nil {
		return root
	}
	out := &Config{}
	idx := map[string]int{}
	for _, p := range root.Providers {
		idx[p.Name] = len(out.Providers)
		out.Providers = append(out.Providers, p)
	}
	replaced := map[int]bool{}
	for _, p := range local.Providers {
		// A second local entry with the same name does not replace the first
		// one, so that it is validated as well.
		if i, ok := idx[p.Name]; ok && p.Name != "" && !replaced[i] {
			out.Providers[i] = p
			replaced[i] = true
			continue
		}
		out.Providers = append(out.Providers, p)
	}
	return out
}

// Validate checks all fields and reports all errors together. Messages print no
// config values (except a harmless provider name), so that tokens entered by
// mistake do not show up anywhere.
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if len(c.Providers) == 0 {
		add("no providers configured")
	}
	seen := map[string]bool{}
	for i, p := range c.Providers {
		label := providerLabel(p.Name, i+1)
		bad := func(field string) bool { return p.badFields[field] }

		if p.Name == "" {
			if !bad("name") {
				add("provider %s: name missing", label)
			}
		} else if label != p.Name {
			// A name that is not harmless (too long, special characters, token
			// prefix): it could otherwise get into messages and into the repo
			// list.
			add("provider #%d: name must be 1–40 characters: letters, digits, - and _", i+1)
		} else if seen[p.Name] && !p.dupReported {
			add("provider %s: duplicate name", label)
		}
		seen[p.Name] = true

		switch {
		case bad("type"):
		case p.Type == "":
			add("provider %s: type missing", label)
		case p.Type == "github":
			if p.groupsSet || len(p.Groups) > 0 {
				add("provider %s: groups is only valid for gitlab, use orgs for github", label)
			}
		case p.Type == "gitlab":
			if p.orgsSet || len(p.Orgs) > 0 {
				add("provider %s: orgs is only valid for github, use groups for gitlab", label)
			}
		default:
			add("provider %s: type invalid (allowed: github, gitlab)", label)
		}
		switch {
		case bad("base_url"):
		case p.BaseURL == "":
			add("provider %s: base_url missing", label)
		default:
			if msg := checkBaseURL(p.BaseURL); msg != "" {
				add("provider %s: %s", label, msg)
			}
		}
		switch {
		case bad("protocol"):
		case p.Protocol == "":
			add("provider %s: protocol missing", label)
		case p.Protocol != "ssh" && p.Protocol != "https":
			add("provider %s: protocol invalid (allowed: ssh, https)", label)
		}
		switch {
		case bad("token_env"):
		case p.TokenEnv == "":
			add("provider %s: token_env missing", label)
		case !looksLikeEnvName(p.TokenEnv):
			add("provider %s: token_env must be the name of an environment variable (e.g. GITHUB_TOKEN)", label)
		case p.Token() == "":
			add("provider %s: the environment variable named in token_env is not set", label)
		}
	}
	return errors.Join(errs...)
}

const maxLabelLen = 40

var (
	envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	labelRe   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// tokenPrefixes are known token prefixes; values that start with one count
	// neither as a variable name nor as a harmless provider name.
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

// looksLikeEnvName checks whether s looks like the name of an environment
// variable and not like a token.
func looksLikeEnvName(s string) bool {
	return envNameRe.MatchString(s) && !hasTokenPrefix(s)
}

// providerLabel is what messages call the provider: its name if that is
// harmless (at most 40 characters, only A-Z a-z 0-9 _ -, no known token
// prefix), otherwise the position "#N" (1-based).
func providerLabel(name string, pos int) string {
	if name != "" && len(name) <= maxLabelLen && labelRe.MatchString(name) && !hasTokenPrefix(name) {
		return name
	}
	return fmt.Sprintf("#%d", pos)
}

// checkBaseURL checks that base_url is a server address without an API path. A
// trailing "/" is allowed. Returns the message if there is an error. The URL
// itself is never printed, because it could contain credentials.
func checkBaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "base_url is not a valid URL"
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "base_url must start with http:// or https://"
	}
	if u.User != nil {
		return "base_url must not contain credentials (user:password@), tokens belong in the environment variable named in token_env"
	}
	host := u.Hostname()
	if host == "" {
		return "base_url has no host"
	}
	if strings.EqualFold(strings.TrimRight(host, "."), "api.github.com") {
		return "base_url is the API address of GitHub; use https://github.com instead"
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if strings.EqualFold(seg, "api") {
			return "base_url contains an API path: base_url is the server address without an API path (e.g. https://github.com, not .../api/v3)"
		}
	}
	return ""
}

const example = `# Configuration for checkout-cli.
# Local additions: .checkout-cli/config.yaml in the start directory.
# A provider with the same name there replaces the entry from this file.

providers:
  - name: github
    type: github
    base_url: https://github.com   # server address, without API path
    token_env: GITHUB_TOKEN
    protocol: ssh          # ssh | https
    # orgs: [my-org]       # optional
  - name: gitlab
    type: gitlab
    base_url: https://gitlab.com
    token_env: GITLAB_TOKEN
    protocol: ssh
    # groups: [my-group]   # optional
`

func writeExample(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(example), 0o644)
}
