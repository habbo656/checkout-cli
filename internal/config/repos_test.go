package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var sampleRepos = []Repo{
	{Provider: "github", Path: "sample/foo", Dir: "foo", SSHURL: "git@github.com:sample/foo.git", HTTPSURL: "https://github.com/sample/foo.git"},
	{Provider: "sample-gitlab", Path: "group/subgroup/foo", Dir: "foo-gitlab", SSHURL: "git@gitlab.example.com:group/subgroup/foo.git", HTTPSURL: "https://gitlab.example.com/group/subgroup/foo.git"},
}

func localFile(workDir string) string { return filepath.Join(workDir, LocalFile) }

func TestReposRoundtripCreatesFileAndDir(t *testing.T) {
	work := t.TempDir()
	if err := SaveRepos(work, sampleRepos); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(localFile(work))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("permissions = %v, want 0644", fi.Mode().Perm())
	}
	got, err := LoadRepos(work)
	if err != nil || !reflect.DeepEqual(got, sampleRepos) {
		t.Fatalf("LoadRepos = %+v, %v", got, err)
	}
	// Writing twice changes nothing.
	first, _ := os.ReadFile(localFile(work))
	if err := SaveRepos(work, got); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(localFile(work)); string(first) != string(second) {
		t.Errorf("the second write changes the file:\n%s\n---\n%s", first, second)
	}
	// No temporary files left.
	entries, _ := os.ReadDir(filepath.Dir(localFile(work)))
	if len(entries) != 1 {
		t.Errorf("the directory contains %d entries, want 1", len(entries))
	}
}

func TestReposMissingFileOrSectionIsEmpty(t *testing.T) {
	work := t.TempDir()
	if got, err := LoadRepos(work); err != nil || got != nil {
		t.Errorf("without a file: %v, %v", got, err)
	}
	writeFile(t, localFile(work), providerYAML)
	if got, err := LoadRepos(work); err != nil || got != nil {
		t.Errorf("without a section: %v, %v", got, err)
	}
	writeFile(t, localFile(work), "repos:\n")
	if got, err := LoadRepos(work); err != nil || got != nil {
		t.Errorf("empty section: %v, %v", got, err)
	}
}

func TestSaveReposKeepsOtherContentAndComments(t *testing.T) {
	work := t.TempDir()
	original := `# header comment
providers:
  # the provider
  - name: gh   # Name
    type: github
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
# before repos
repos:
  - provider: gh
    path: old/repo
    dir: repo
    ssh_url: git@github.com:old/repo.git
    https_url: https://github.com/old/repo.git
# end
extra: 1
`
	path := localFile(work)
	writeFile(t, path, original)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveRepos(work, sampleRepos); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(path)
	s := string(out)
	for _, want := range []string{"# header comment", "# the provider", "# Name", "# before repos", "# end", "extra: 1", "token_env: TEST_GH_TOKEN", "path: sample/foo"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing:\n%s", want, s)
		}
	}
	if strings.Contains(s, "old/repo") {
		t.Errorf("old entry still present:\n%s", s)
	}
	if strings.Index(s, "providers:") > strings.Index(s, "repos:") || strings.Index(s, "repos:") > strings.Index(s, "extra:") {
		t.Errorf("order of the sections changed:\n%s", s)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("permissions = %v, want 0600", fi.Mode().Perm())
	}
	got, err := LoadRepos(work)
	if err != nil || !reflect.DeepEqual(got, sampleRepos) {
		t.Fatalf("LoadRepos = %+v, %v", got, err)
	}
}

func TestSaveReposAppendsToExistingFile(t *testing.T) {
	work := t.TempDir()
	writeFile(t, localFile(work), "# just a comment\nproviders: []\n")
	if err := SaveRepos(work, sampleRepos[:1]); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(localFile(work))
	if !strings.HasPrefix(string(out), "# just a comment\nproviders: []\nrepos:\n") {
		t.Errorf("content:\n%s", out)
	}
	// A file with only comments keeps them.
	work = t.TempDir()
	writeFile(t, localFile(work), "# only a comment")
	if err := SaveRepos(work, sampleRepos[:1]); err != nil {
		t.Fatal(err)
	}
	out, _ = os.ReadFile(localFile(work))
	if !strings.HasPrefix(string(out), "# only a comment\nrepos:\n") {
		t.Errorf("content:\n%s", out)
	}
	if got, err := LoadRepos(work); err != nil || len(got) != 1 {
		t.Errorf("LoadRepos = %v, %v", got, err)
	}
}

func TestSaveReposEmptyListAndSpecialCharacters(t *testing.T) {
	work := t.TempDir()
	odd := []Repo{{Provider: "p", Path: "a: b/#c", Dir: "ä ö-1", SSHURL: "git@h:'x\".git", HTTPSURL: "https://h/x%20y.git"}}
	if err := SaveRepos(work, odd); err != nil {
		t.Fatal(err)
	}
	got, err := LoadRepos(work)
	if err != nil || !reflect.DeepEqual(got, odd) {
		t.Fatalf("LoadRepos = %+v, %v", got, err)
	}
	if err := SaveRepos(work, nil); err != nil {
		t.Fatal(err)
	}
	got, err = LoadRepos(work)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty list: %+v, %v", got, err)
	}
	if out, _ := os.ReadFile(localFile(work)); !strings.Contains(string(out), "repos: []") {
		t.Errorf("content:\n%s", out)
	}
}

func TestSaveReposRejectsInvalidAndDoesNotTouchFile(t *testing.T) {
	work := t.TempDir()
	writeFile(t, localFile(work), "providers: []\n")
	good := sampleRepos[0]
	bad := [][]Repo{
		{{Provider: "p"}},
		{{Provider: "p", Path: "a/b", Dir: "../x", SSHURL: "s", HTTPSURL: "h"}},
		{good, {Provider: "p", Path: "a/b", Dir: "FOO", SSHURL: "s", HTTPSURL: "h"}},
	}
	for i, repos := range bad {
		if err := SaveRepos(work, repos); err == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
	if out, _ := os.ReadFile(localFile(work)); string(out) != "providers: []\n" {
		t.Errorf("file changed:\n%s", out)
	}
}

func TestLoadReposInvalidEntries(t *testing.T) {
	const secret = "secret-value-123"
	tests := []struct {
		name string
		body string
		want []string
	}{
		{"missing fields", "repos:\n  - provider: gh\n", []string{"repos #1: path missing", "repos #1: dir missing", "repos #1: ssh_url missing", "repos #1: https_url missing"}},
		{"empty field", "repos:\n  - {provider: gh, path: '', dir: a, ssh_url: s, https_url: h}\n", []string{"repos #1: path is empty"}},
		{"duplicate dir", "repos:\n  - {provider: gh, path: a/x, dir: x, ssh_url: s, https_url: h}\n  - {provider: gh, path: b/x, dir: X, ssh_url: s, https_url: h}\n", []string{"repos #2: duplicate dir (same as repos #1)"}},
		{"unknown field", "repos:\n  - {provider: gh, path: a/x, dir: x, ssh_url: s, https_url: h, " + secret + ": 1}\n", []string{"unknown field"}},
		{"type error", "repos:\n  - {provider: gh, path: 12, dir: x, ssh_url: s, https_url: h}\n", []string{"field path does not have the expected type"}},
		{"entry is not a mapping", "repos:\n  - " + secret + "\n", []string{"repos #1: entry must be a mapping"}},
		{"repos is not a list", "repos: " + secret + "\n", []string{"field repos does not have the expected type"}},
		{"syntax error", "repos: [\n", []string{"not valid YAML"}},
		{"several documents", "repos: []\n---\nx: 1\n", []string{"multiple YAML documents"}},
	}
	for _, d := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", "a\nb", "a\x1bb"} {
		tests = append(tests, struct {
			name, body string
			want       []string
		}{"invalid dir " + strings.NewReplacer("\x00", "NUL", "\n", "LF", "\x1b", "ESC").Replace(d),
			"repos:\n  - {provider: gh, path: a/x, dir: " + yamlQuote(d) + ", ssh_url: s, https_url: h}\n",
			[]string{"repos #1: dir is not a simple directory name", "repos #1: dir is empty"}[boolIdx(d == ""):][:1]})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localFile(work), tt.body)
			got, err := LoadRepos(work)
			if err == nil || got != nil {
				t.Fatalf("expected an error, got %v, %v", got, err)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("message is missing %q:\n%s", w, err)
				}
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("value in the message:\n%s", err)
			}
		})
	}
}

func boolIdx(b bool) int {
	if b {
		return 1
	}
	return 0
}

// yamlQuote returns s as YAML text in double quotes.
func yamlQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20:
			b.WriteString(`\x` + strings.ToUpper(string("0123456789abcdef"[r>>4])+string("0123456789abcdef"[r&15])))
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TestReposInRootConfigIsAnError(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML+"repos: []\n")
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "repos is only allowed in the local config (.checkout-cli/config.yaml in the start directory)") {
		t.Fatalf("unexpected: %v", err)
	}
	// With --config as well.
	explicit := filepath.Join(e.work, "other.yaml")
	writeFile(t, explicit, providerYAML+"repos: []\n")
	o := e.opts()
	o.ExplicitPath = explicit
	if _, err := Load(o); err == nil || !strings.Contains(err.Error(), "repos is only allowed in the local config") {
		t.Fatalf("--config: unexpected: %v", err)
	}
}

func TestReposInLocalConfigIsAllowedAndUnknownProviderIsNoError(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML)
	writeFile(t, localFile(e.work), "repos:\n  - {provider: does-not-exist, path: a/x, dir: x, ssh_url: \"git@h:a/x.git\", https_url: \"https://h/a/x.git\"}\n  - {provider: gh, path: a/y, dir: y, ssh_url: \"git@h:a/y.git\", https_url: \"https://h/a/y.git\"}\n")
	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	repos, err := LoadRepos(e.work)
	if err != nil || len(repos) != 2 {
		t.Fatalf("LoadRepos = %v, %v", repos, err)
	}
	if cfg.HasProvider(repos[0].Provider) || !cfg.HasProvider(repos[1].Provider) {
		t.Errorf("HasProvider: unknown=%v known=%v", cfg.HasProvider(repos[0].Provider), cfg.HasProvider(repos[1].Provider))
	}
}

// With --config, the repo list still belongs to the local config of the start
// directory.
func TestReposWithExplicitConfigUseLocalFileOfWorkDir(t *testing.T) {
	e := setup(t)
	explicit := filepath.Join(e.work, "other.yaml")
	writeFile(t, explicit, providerYAML)
	if err := SaveRepos(e.work, sampleRepos); err != nil {
		t.Fatal(err)
	}
	o := e.opts()
	o.ExplicitPath = explicit
	if _, err := Load(o); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadRepos(e.work); err != nil || !reflect.DeepEqual(got, sampleRepos) {
		t.Fatalf("LoadRepos = %v, %v", got, err)
	}
	if out, _ := os.ReadFile(explicit); string(out) != providerYAML {
		t.Errorf("the --config file was changed:\n%s", out)
	}
}

func TestSaveReposErrorsOnBrokenFile(t *testing.T) {
	work := t.TempDir()
	writeFile(t, localFile(work), "providers: [\n")
	if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), "not valid YAML") {
		t.Errorf("unexpected: %v", err)
	}
	if out, _ := os.ReadFile(localFile(work)); string(out) != "providers: [\n" {
		t.Errorf("file changed:\n%s", out)
	}
	writeFile(t, localFile(work), "- a\n- b\n")
	if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), "mapping") {
		t.Errorf("unexpected: %v", err)
	}
}

// Valid base data for entries in the following tests.
const okURLs = `ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git"`

func TestReposURLChecks(t *testing.T) {
	const token = "ghp_SYNTHETICTOKEN"
	bad := map[string]string{
		"https with token as user":  `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://` + token + `@h/a/x.git"}`,
		"https with user:pass":      `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://u:` + token + `@h/a/x.git"}`,
		"https with query":          `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git?t=` + token + `"}`,
		"https with fragment":       `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git#` + token + `"}`,
		"https_url with ssh scheme": `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "ssh://git@h/a/x.git"}`,
		"http with credentials":     `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "http://u:` + token + `@h/a/x.git"}`,
		"http with query":           `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "http://h/a/x.git?t=` + token + `"}`,
		"ssh with password":         `{provider: gh, path: a/x, dir: x, ssh_url: "ssh://git:` + token + `@h/a/x.git", https_url: "https://h/a/x.git"}`,
		"ssh with query":            `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git?t=` + token + `", https_url: "https://h/a/x.git"}`,
		"ssh helper syntax":         `{provider: gh, path: a/x, dir: x, ssh_url: "ext::sh -c ` + token + `", https_url: "https://h/a/x.git"}`,
		"option injection":          `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "--upload-pack=` + token + `"}`,
	}
	for name, entry := range bad {
		t.Run("load/"+name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localFile(work), "repos:\n  - "+entry+"\n")
			got, err := LoadRepos(work)
			if err == nil || got != nil {
				t.Fatalf("expected an error, got %v, %v", got, err)
			}
			if strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "not a usable clone URL") {
				t.Errorf("message = %v", err)
			}
		})
	}
	for name, r := range map[string]Repo{
		"https with token":  {Provider: "gh", Path: "a/x", Dir: "x", SSHURL: "git@h:a/x.git", HTTPSURL: "https://" + token + "@h/a/x.git"},
		"https with query":  {Provider: "gh", Path: "a/x", Dir: "x", SSHURL: "git@h:a/x.git", HTTPSURL: "https://h/a/x.git?t=" + token},
		"ssh with password": {Provider: "gh", Path: "a/x", Dir: "x", SSHURL: "ssh://git:" + token + "@h/a/x.git", HTTPSURL: "https://h/a/x.git"},
	} {
		t.Run("save/"+name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localFile(work), "providers: []\n")
			err := SaveRepos(work, []Repo{r})
			if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "not a usable clone URL") {
				t.Fatalf("message = %v", err)
			}
			if out, _ := os.ReadFile(localFile(work)); string(out) != "providers: []\n" {
				t.Errorf("file changed:\n%s", out)
			}
		})
	}
	// Valid forms.
	work := t.TempDir()
	ok := []Repo{
		{Provider: "gh", Path: "a/x", Dir: "x", SSHURL: "git@github.com:a/x.git", HTTPSURL: "https://github.com/a/x.git"},
		{Provider: "gl", Path: "g/u/y", Dir: "y", SSHURL: "ssh://git@host.example:2222/g/u/y.git", HTTPSURL: "https://host.example:8443/gitlab/g/u/y.git"},
		{Provider: "gl", Path: "g/z", Dir: "z", SSHURL: "host.example:g/z.git", HTTPSURL: "https://host.example/g/z.git"},
	}
	if err := SaveRepos(work, ok); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadRepos(work); err != nil || !reflect.DeepEqual(got, ok) {
		t.Fatalf("LoadRepos = %v, %v", got, err)
	}
}

func TestReposDirUniquenessUsesCaseFolding(t *testing.T) {
	// Σ, σ and ς are equal under case folding, and so are ä/Ä.
	pairs := [][2]string{{"Σ", "σ"}, {"σ", "ς"}, {"ΟΔΟΣ", "οδος"}, {"Ärger", "ärger"}, {"Foo", "FOO"}}
	// Different letters (Turkish ı) are not duplicates.
	distinct := [][2]string{{"I", "ı"}, {"i", "ı"}, {"foo", "foo2"}}
	for _, p := range pairs {
		a := Repo{Provider: "gh", Path: "a/1", Dir: p[0], SSHURL: "git@h:a/1.git", HTTPSURL: "https://h/a/1.git"}
		b := Repo{Provider: "gh", Path: "a/2", Dir: p[1], SSHURL: "git@h:a/2.git", HTTPSURL: "https://h/a/2.git"}

		work := t.TempDir()
		if err := SaveRepos(work, []Repo{a, b}); err == nil || !strings.Contains(err.Error(), "duplicate dir") {
			t.Errorf("save %q/%q: unexpected: %v", p[0], p[1], err)
		}
		writeFile(t, localFile(work), "repos:\n  - {provider: gh, path: a/1, dir: "+yamlQuote(p[0])+", "+okURLs+"}\n  - {provider: gh, path: a/2, dir: "+yamlQuote(p[1])+", "+okURLs+"}\n")
		if _, err := LoadRepos(work); err == nil || !strings.Contains(err.Error(), "repos #2: duplicate dir (same as repos #1)") {
			t.Errorf("load %q/%q: unexpected: %v", p[0], p[1], err)
		}
	}
	for _, p := range distinct {
		a := Repo{Provider: "gh", Path: "a/1", Dir: p[0], SSHURL: "git@h:a/1.git", HTTPSURL: "https://h/a/1.git"}
		b := Repo{Provider: "gh", Path: "a/2", Dir: p[1], SSHURL: "git@h:a/2.git", HTTPSURL: "https://h/a/2.git"}
		work := t.TempDir()
		if err := SaveRepos(work, []Repo{a, b}); err != nil {
			t.Errorf("save %q/%q: %v", p[0], p[1], err)
			continue
		}
		if got, err := LoadRepos(work); err != nil || len(got) != 2 {
			t.Errorf("load %q/%q: %v, %v", p[0], p[1], got, err)
		}
	}
}

// https_url may be http (self-hosted GitLab); the clone requires https.
func TestReposAllowHTTPAlternative(t *testing.T) {
	work := t.TempDir()
	r := []Repo{{Provider: "gl-ssh", Path: "g/x", Dir: "x", SSHURL: "git@internal:g/x.git", HTTPSURL: "http://internal/g/x.git"}}
	if err := SaveRepos(work, r); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadRepos(work); err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("LoadRepos = %v, %v", got, err)
	}
	if CheckHTTPSURL("http://internal/g/x.git") == "" {
		t.Error("CheckHTTPSURL must still reject http")
	}
	if CheckHTTPURL("ftp://internal/g/x.git") == "" || CheckHTTPURL("http://u:p@internal/x") == "" {
		t.Error("CheckHTTPURL: ftp and credentials must be rejected")
	}
}

func TestDuplicateReposKeyIsAnError(t *testing.T) {
	work := t.TempDir()
	body := "repos: []\nproviders: []\nrepos: []\n"
	writeFile(t, localFile(work), body)
	if _, err := LoadRepos(work); err == nil || !strings.Contains(err.Error(), "line 3: field repos given more than once") {
		t.Errorf("LoadRepos: unexpected: %v", err)
	}
	if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), "field repos given more than once") {
		t.Errorf("SaveRepos: unexpected: %v", err)
	}
	if out, _ := os.ReadFile(localFile(work)); string(out) != body {
		t.Errorf("file changed:\n%s", out)
	}
}

// An anchor in the replaced section that is referenced elsewhere would break
// the file: the original must stay untouched.
func TestSaveReposDoesNotWriteInvalidResult(t *testing.T) {
	work := t.TempDir()
	body := `repos: &list
  - {provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git"}
copy: *list
`
	path := localFile(work)
	writeFile(t, path, body)
	if got, err := LoadRepos(work); err != nil || len(got) != 1 {
		t.Fatalf("the initial file should be readable: %v, %v", got, err)
	}
	err := SaveRepos(work, sampleRepos)
	if err == nil || !strings.Contains(err.Error(), "not written") {
		t.Fatalf("unexpected: %v", err)
	}
	if out, _ := os.ReadFile(path); string(out) != body {
		t.Errorf("original changed:\n%s", out)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary file left over: %v", entries)
	}
}

// symlink creates a symlink at path and the directory it lives in.
func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func checkLink(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.Readlink(path); err != nil || got != want {
		t.Errorf("link %s points to %q (%v), want %q", path, got, err, want)
	}
}

func checkDirEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s contains %q, want %q", dir, got, want)
	}
}

// readOnlyDir makes dir read-only until the test ends.
func readOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root may write to read-only directories")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

func TestSaveReposWritesThroughSymlink(t *testing.T) {
	// Every case links .checkout-cli/config.yaml to dotfiles/checkout.yaml. The
	// links are given as path and destination, relative to the base directory; a
	// destination starting with "/" becomes an absolute path below it.
	for name, links := range map[string][][2]string{
		"absolute link": {{"work/.checkout-cli/config.yaml", "/dotfiles/checkout.yaml"}},
		"relative link": {{"work/.checkout-cli/config.yaml", "../../dotfiles/checkout.yaml"}},
		"chain of links": {
			{"work/.checkout-cli/config.yaml", "../../between/link.yaml"},
			{"between/link.yaml", "/dotfiles/checkout.yaml"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			work := filepath.Join(base, "work")
			target := filepath.Join(base, "dotfiles", "checkout.yaml")
			writeFile(t, target, "# my comment\nproviders: []\nrepos: []\n")
			if err := os.Chmod(target, 0o640); err != nil {
				t.Fatal(err)
			}
			dest := func(d string) string {
				if strings.HasPrefix(d, "/") {
					return filepath.Join(base, d)
				}
				return d
			}
			for _, l := range links {
				symlink(t, dest(l[1]), filepath.Join(base, l[0]))
			}

			if err := SaveRepos(work, sampleRepos); err != nil {
				t.Fatal(err)
			}

			for _, l := range links {
				path := filepath.Join(base, l[0])
				checkLink(t, path, dest(l[1]))
				checkDirEntries(t, filepath.Dir(path), filepath.Base(path))
			}
			checkDirEntries(t, filepath.Dir(target), "checkout.yaml")
			out, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if s := string(out); !strings.HasPrefix(s, "# my comment\nproviders: []\nrepos:\n") || !strings.Contains(s, "path: sample/foo") {
				t.Errorf("content of the target:\n%s", s)
			}
			if fi, err := os.Lstat(target); err != nil || fi.Mode() != 0o640 {
				t.Errorf("target: %v, %v, want a regular file with 0640", fi, err)
			}
			if got, err := LoadRepos(work); err != nil || !reflect.DeepEqual(got, sampleRepos) {
				t.Errorf("LoadRepos = %+v, %v", got, err)
			}
		})
	}
}

func TestSaveReposBrokenSymlinkIsAnErrorAndCreatesNothing(t *testing.T) {
	for name, dest := range map[string]string{
		"missing file":      "../../dotfiles/checkout.yaml",
		"missing directory": "../../dotfiles/missing/checkout.yaml",
		"loop":              "config.yaml",
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			work := filepath.Join(base, "work")
			dotfiles := filepath.Join(base, "dotfiles")
			if err := os.Mkdir(dotfiles, 0o755); err != nil {
				t.Fatal(err)
			}
			symlink(t, dest, localFile(work))

			if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), localFile(work)) {
				t.Errorf("unexpected: %v", err)
			}

			checkLink(t, localFile(work), dest)
			checkDirEntries(t, filepath.Dir(localFile(work)), "config.yaml")
			checkDirEntries(t, dotfiles)
		})
	}
}

// The temporary file must be next to the target: only then is the rename
// atomic when the target is on another file system.
func TestSaveReposWritesOnlyInDirectoryOfSymlinkTarget(t *testing.T) {
	work, dotfiles := t.TempDir(), t.TempDir()
	target := filepath.Join(dotfiles, "checkout.yaml")
	writeFile(t, target, "repos: []\n")
	symlink(t, target, localFile(work))
	before, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	readOnlyDir(t, filepath.Dir(localFile(work)))

	if err := SaveRepos(work, sampleRepos); err != nil {
		t.Fatal(err)
	}

	if after, err := os.Stat(target); err != nil || os.SameFile(before, after) {
		t.Errorf("target was not replaced by a rename (%v)", err)
	}
	if got, err := LoadRepos(work); err != nil || !reflect.DeepEqual(got, sampleRepos) {
		t.Errorf("LoadRepos = %+v, %v", got, err)
	}
}

func TestSaveReposSymlinkTargetInReadOnlyDirectoryIsAnError(t *testing.T) {
	work, dotfiles := t.TempDir(), t.TempDir()
	target := filepath.Join(dotfiles, "checkout.yaml")
	writeFile(t, target, "repos: []\n")
	symlink(t, target, localFile(work))
	readOnlyDir(t, dotfiles)

	if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), "cannot be written") {
		t.Errorf("unexpected: %v", err)
	}

	checkLink(t, localFile(work), target)
	checkDirEntries(t, filepath.Dir(localFile(work)), "config.yaml")
	if out, _ := os.ReadFile(target); string(out) != "repos: []\n" {
		t.Errorf("target changed:\n%s", out)
	}
}

func TestSaveReposKeepsSymlinkedConfigDirectory(t *testing.T) {
	work, dotfiles := t.TempDir(), t.TempDir()
	dir := filepath.Dir(localFile(work))
	symlink(t, dotfiles, dir)
	// The first save creates the file, the second replaces it.
	for _, repos := range [][]Repo{sampleRepos[:1], sampleRepos} {
		if err := SaveRepos(work, repos); err != nil {
			t.Fatal(err)
		}
		checkLink(t, dir, dotfiles)
		checkDirEntries(t, dotfiles, "config.yaml")
		if got, err := LoadRepos(work); err != nil || !reflect.DeepEqual(got, repos) {
			t.Errorf("LoadRepos = %+v, %v", got, err)
		}
	}
}
