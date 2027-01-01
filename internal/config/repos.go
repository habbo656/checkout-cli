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

// Repo is an entry of the repo list (section `repos:` of the local config). All
// fields are required.
type Repo struct {
	// Provider is the name of the provider from the config.
	Provider string
	// Path is the full path at the provider, e.g. "sample/foo" or
	// "group/subgroup/foo".
	Path string
	// Dir is the directory name in the start directory (unique, a simple
	// directory name).
	Dir string
	// SSHURL and HTTPSURL are the clone URLs.
	SSHURL, HTTPSURL string
}

var repoFields = []string{"provider", "path", "dir", "ssh_url", "https_url"}

// HasProvider reports whether the config contains a provider with this name. A
// repo entry with an unknown provider is not an error when loading; the views
// use this method to mark it.
func (c *Config) HasProvider(name string) bool {
	for _, p := range c.Providers {
		if p.Name == name {
			return true
		}
	}
	return false
}

// localPath is the local config in the start directory. The repo list belongs
// to the start directory and is always stored there, even with --config.
func localPath(workDir string) string { return filepath.Join(workDir, LocalFile) }

// LoadRepos reads the repo list (`repos:`) from the local config in the start
// directory. If the file or the section is missing, the list is empty. All
// errors in the entries are reported together, without values from the file.
func LoadRepos(workDir string) ([]Repo, error) {
	path := localPath(workDir)
	_, doc, err := readDoc(path)
	if err != nil {
		return nil, err
	}
	return reposFromDoc(path, doc)
}

// reposSection returns the value of the document's key repos and its position
// in top.Content (-1 if it is missing). A duplicate key is an error. top is nil
// if the document is empty.
func reposSection(path string, doc *yaml.Node) (top, value *yaml.Node, idx int, err error) {
	if doc == nil || len(doc.Content) == 0 {
		return nil, nil, -1, nil
	}
	top = deref(doc.Content[0])
	if isNull(top) {
		return top, nil, -1, nil
	}
	if top.Kind != yaml.MappingNode {
		return nil, nil, -1, fmt.Errorf("config %s: the top level must be a mapping", path)
	}
	idx = -1
	for i := 0; i+1 < len(top.Content); i += 2 {
		if k := top.Content[i]; k.Kind == yaml.ScalarNode && k.Value == "repos" {
			if idx >= 0 {
				return nil, nil, -1, fmt.Errorf("config %s: line %d: field repos given more than once", path, k.Line)
			}
			idx, value = i, top.Content[i+1]
		}
	}
	return top, value, idx, nil
}

// reposFromDoc evaluates the repos section of a document.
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
		return nil, fmt.Errorf("config %s: line %d: field repos does not have the expected type (expected a list)", path, n.Line)
	}

	r := &docReader{path: path}
	var repos []Repo
	var lines []int
	for i, item := range n.Content {
		item = deref(item)
		prefix := fmt.Sprintf("repos #%d: ", i+1)
		if item.Kind != yaml.MappingNode {
			r.add(item.Line, prefix, "entry must be a mapping")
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
				r.add(item.Line, prefix, "%s missing", s.field)
				continue
			}
			val, good := r.str(v, prefix, s.field)
			if !good {
				continue
			}
			if val == "" {
				r.add(deref(v).Line, prefix, "%s is empty", s.field)
				continue
			}
			*s.dst = val
		}
		// Check the contents as when saving; line of the entry.
		for _, msg := range entryProblems(e, true) {
			r.add(item.Line, prefix, "%s", msg)
		}
		repos = append(repos, e)
		lines = append(lines, item.Line)
	}
	for _, d := range duplicateDirs(repos) {
		r.add(lines[d.idx], fmt.Sprintf("repos #%d: ", d.idx+1), "duplicate dir (same as repos #%d)", d.first+1)
	}
	if len(r.errs) > 0 {
		return nil, errors.Join(r.errs...)
	}
	return repos, nil
}

// entryProblems checks the contents of an entry: dir and the clone URLs. Empty
// fields are not reported here if skipEmpty is set (loading reports them
// already). The messages contain no values.
func entryProblems(e Repo, skipEmpty bool) []string {
	var out []string
	if e.Dir != "" && !validDir(e.Dir) {
		out = append(out, "dir is not a simple directory name (no /, \\, . or .. and no control characters)")
	}
	for _, u := range []struct {
		name, val string
		check     func(string) string
	}{{"ssh_url", e.SSHURL, CheckSSHURL}, {"https_url", e.HTTPSURL, CheckHTTPURL}} {
		if u.val == "" && skipEmpty {
			continue
		}
		if reason := u.check(u.val); reason != "" {
			out = append(out, fmt.Sprintf("%s is not a usable clone URL (%s)", u.name, reason))
		}
	}
	return out
}

type dirDup struct{ idx, first int }

// duplicateDirs returns all entries whose dir already occurred in an earlier
// entry, compared in pairs with strings.EqualFold (Unicode case folding, e.g.
// Σ, σ and ς are equal, I and ı are not), because some file systems (macOS,
// Windows) ignore case in this way. Empty dirs are skipped.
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

// validDir checks that dir is a simple directory name.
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

// validateRepos checks entries before writing, by the same rules as when
// loading. Messages give only the position.
func validateRepos(repos []Repo) error {
	var errs []error
	for i, e := range repos {
		pos := fmt.Sprintf("repos #%d", i+1)
		for _, f := range []struct{ name, val string }{{"provider", e.Provider}, {"path", e.Path}, {"dir", e.Dir}, {"ssh_url", e.SSHURL}, {"https_url", e.HTTPSURL}} {
			if f.val == "" {
				errs = append(errs, fmt.Errorf("%s: %s missing", pos, f.name))
			}
		}
		for _, msg := range entryProblems(e, true) {
			errs = append(errs, fmt.Errorf("%s: %s", pos, msg))
		}
	}
	for _, d := range duplicateDirs(repos) {
		errs = append(errs, fmt.Errorf("repos #%d: duplicate dir (same as repos #%d)", d.idx+1, d.first+1))
	}
	return errors.Join(errs...)
}

// ValidateRepos checks entries by the same rules as SaveRepos (required fields,
// dir, clone URLs, unique dir). The messages contain no values.
func ValidateRepos(repos []Repo) error { return validateRepos(repos) }

// SaveRepos writes the repo list to the `repos:` section of the local config in
// the start directory. Only this node is replaced or appended; the remaining
// content and comments are preserved. If the file or directory is missing, it
// is created. The file is replaced atomically (temporary file in the same
// directory, then rename); the permissions of an existing file are preserved,
// new files get 0644. If the local config is a symlink, the link stays and the
// file it finally points to is replaced; a link without an existing target is an
// error.
func SaveRepos(workDir string, repos []Repo) error {
	if err := validateRepos(repos); err != nil {
		return fmt.Errorf("invalid repo list: %w", err)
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
		// The file is missing, empty or contains only comments: keep the
		// existing text and append the section.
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
			return fmt.Errorf("config %s: the top level must be a mapping", path)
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
	// The result must be readable the way Load/LoadRepos would read it and
	// yield the same list (this fails, for example, for an anchor from the
	// replaced section that is referenced elsewhere). Otherwise the original
	// stays untouched.
	if err := verifyRepos(path, out, repos); err != nil {
		return fmt.Errorf("config was not written, the result would be invalid: %w", err)
	}
	return writeAtomic(path, out)
}

func encode(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("config could not be encoded: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readDoc reads the file as a yaml.Node. If it is missing or contains no
// document (empty, only comments), doc is nil. data is the file content.
func readDoc(path string) (data []byte, doc *yaml.Node, err error) {
	data, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("config %s cannot be read: %w", path, err)
	}
	doc, err = decodeDoc(path, data)
	return data, doc, err
}

// decodeDoc parses data as exactly one YAML document (nil for empty content).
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
		return nil, fmt.Errorf("config %s: contains multiple YAML documents (---), only one is allowed", path)
	}
	if len(d.Content) == 0 {
		return nil, nil
	}
	return &d, nil
}

// verifyRepos reads data like LoadRepos and checks that the result is want.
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
		return fmt.Errorf("config %s: repo list cannot be read after writing", path)
	}
	for i := range got {
		if got[i] != want[i] {
			return fmt.Errorf("config %s: repo list cannot be read after writing", path)
		}
	}
	return nil
}

// writeAtomic writes data through a temporary file in the same directory and
// renames it. The permissions of an existing file are preserved. If path is a
// symlink, its final target is replaced instead of the link.
func writeAtomic(path string, data []byte) error {
	target := path
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if target, err = filepath.EvalSymlinks(path); err != nil {
			return fmt.Errorf("config %s cannot be written, its symlink cannot be resolved: %w", path, err)
		}
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("directory %s cannot be created: %w", dir, err)
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("config %s cannot be written: %w", path, err)
	}
	defer os.Remove(tmp.Name()) // no effect after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("config %s cannot be written: %w", path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("config %s cannot be written: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("config %s cannot be written: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config %s cannot be written: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return fmt.Errorf("config %s cannot be written: %w", path, err)
	}
	return nil
}
