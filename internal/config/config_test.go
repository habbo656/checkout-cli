package config

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const providerYAML = `
providers:
  - name: gh
    type: github
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
`

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type env struct {
	work, root string
}

func setup(t *testing.T) env {
	t.Helper()
	dir := t.TempDir()
	e := env{
		work: filepath.Join(dir, "work"),
		root: filepath.Join(dir, "xdg", "checkout-cli", "config.yaml"),
	}
	for _, d := range []string{e.work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TEST_GH_TOKEN", "secret")
	return e
}

func (e env) opts() Options { return Options{WorkDir: e.work, RootPath: e.root} }

func TestLoadRootOnly(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML)

	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].Token() != "secret" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadMerge(t *testing.T) {
	e := setup(t)
	t.Setenv("TEST_GL_TOKEN", "secret")
	writeFile(t, e.root, providerYAML+`
  - name: gl
    type: gitlab
    base_url: https://gitlab.com
    token_env: TEST_GL_TOKEN
    protocol: ssh
`)
	writeFile(t, filepath.Join(e.work, LocalFile), `
providers:
  - name: gl
    type: gitlab
    base_url: https://gitlab.example.com
    token_env: TEST_GL_TOKEN
    protocol: https
    groups: [team-a]
  - name: gh2
    type: github
    base_url: https://github.example.com
    token_env: TEST_GH_TOKEN
    protocol: https
`)

	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, p := range cfg.Providers {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "gh,gl,gh2" {
		t.Fatalf("providers = %v", names)
	}
	gl := cfg.Providers[1]
	if gl.BaseURL != "https://gitlab.example.com" || gl.Protocol != "https" || len(gl.Groups) != 1 {
		t.Errorf("gl not fully replaced: %+v", gl)
	}
}

func TestLoadExplicitPathIgnoresOthers(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "broken: [\n")
	writeFile(t, filepath.Join(e.work, LocalFile), "broken: [\n")
	explicit := filepath.Join(e.work, "other.yaml")
	writeFile(t, explicit, providerYAML)

	o := e.opts()
	o.ExplicitPath = explicit
	cfg, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Providers) != 1 {
		t.Fatalf("providers = %+v", cfg.Providers)
	}
}

func TestLoadExplicitPathMissing(t *testing.T) {
	e := setup(t)
	o := e.opts()
	o.ExplicitPath = filepath.Join(e.work, "missing.yaml")
	if _, err := Load(o); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := os.Stat(e.root); err == nil {
		t.Fatal("with --config no example config may be created")
	}
}

func TestLoadCreatesExample(t *testing.T) {
	e := setup(t)
	_, err := Load(e.opts())
	if !errors.Is(err, ErrExampleCreated) {
		t.Fatalf("want ErrExampleCreated, got %v", err)
	}
	if _, err := os.Stat(e.root); err != nil {
		t.Fatalf("example config is missing: %v", err)
	}
	if _, err := readFile(e.root, false); err != nil {
		t.Fatalf("example config not readable: %v", err)
	}
	data, err := os.ReadFile(e.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Configuration for checkout-cli.", "start directory", "without API path", "orgs: [my-org]", "groups: [my-group]"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%q is missing in the example config:\n%s", want, data)
		}
	}
}

func TestLoadUnknownField(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "\ntarget: x\n"+providerYAML)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "line 2: unknown field") {
		t.Fatalf("expected an error for an unknown field, got %v", err)
	}
	if strings.Contains(err.Error(), "target:") || strings.Contains(err.Error(), `"target"`) {
		t.Fatalf("the field name must not be printed: %v", err)
	}
}

func TestValidateReportsAllErrors(t *testing.T) {
	t.Setenv("TEST_UNSET", "")
	cfg := &Config{
		Providers: []Provider{
			{Name: "a", Type: "bitbucket", BaseURL: "ftp://x", TokenEnv: "TEST_UNSET", Protocol: "git"},
			{Name: "b", Type: "github", Groups: []string{"x"}},
			{Name: "b", Type: "gitlab", Orgs: []string{"x"}, BaseURL: "https://gitlab.com", TokenEnv: "TEST_UNSET", Protocol: "ssh"},
			{},
		},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"provider a: type invalid (allowed: github, gitlab)",
		"provider a: base_url must start with http:// or https://",
		"provider a: protocol invalid (allowed: ssh, https)",
		"provider a: the environment variable named in token_env is not set",
		"provider b: groups is only valid for gitlab",
		"provider b: base_url missing",
		"provider b: protocol missing",
		"provider b: token_env missing",
		"provider b: duplicate name",
		"provider b: orgs is only valid for github",
		"provider b: the environment variable named in token_env is not set",
		"provider #4: name missing",
		"provider #4: type missing",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"bitbucket", "ftp", "TEST_UNSET", `"git"`} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("config value %q must not be in the message:\n%s", unwanted, err)
		}
	}
}

func TestValidateNoProviders(t *testing.T) {
	cfg := &Config{}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "no providers") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestLoadTrimsTrailingSlashOfBaseURL(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
providers:
  - name: gh
    type: github
    base_url: https://github.example.com/
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Providers[0].BaseURL; got != "https://github.example.com" {
		t.Fatalf("base_url = %q, want it without a trailing /", got)
	}
}

func TestLoadRejectsAPIPathInBaseURL(t *testing.T) {
	for _, tc := range []struct{ typ, url string }{
		{"github", "https://github.example.com/api/v3"},
		{"github", "https://github.example.com/api/v3/"},
		{"gitlab", "https://gitlab.example.com/api/v4"},
	} {
		e := setup(t)
		writeFile(t, e.root, `
providers:
  - name: p
    type: `+tc.typ+`
    base_url: `+tc.url+`
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
		_, err := Load(e.opts())
		if err == nil || !strings.Contains(err.Error(), "provider p: base_url") || !strings.Contains(err.Error(), "without an API path") {
			t.Errorf("%s: expected an error about the API path, got %v", tc.url, err)
		}
	}
}

func TestValidateBaseURL(t *testing.T) {
	t.Setenv("TEST_GH_TOKEN", "secret")
	for _, tc := range []struct {
		url  string
		want string // empty = valid
	}{
		{"https://github.com", ""},
		{"https://github.com:8443", ""},
		{"http://localhost:8080", ""},
		{"https://gitlab.example.com/gitlab", ""},
		{"ftp://x", "must start with http:// or https://"},
		{"github.com", "must start with http:// or https://"},
		{"https://", "has no host"},
		{"https://:443", "has no host"},
		{"https://api.github.com", "use https://github.com"},
		{"https://API.GitHub.com/", "use https://github.com"},
		{"https://api.github.com.", "use https://github.com"},
		{"https://API.GitHub.com.:443/", "use https://github.com"},
		{"https://api.github.com/api/v3", "use https://github.com"},
		{"https://user:pw@github.com", "must not contain credentials"},
		{"https://ghp_token@github.com", "must not contain credentials"},
		{"https:///api/v3", "has no host"},
		{"https://github.example.com/api/v3", "without an API path"},
		{"https://gitlab.example.com/api/v4", "without an API path"},
		{"https://exa mple.com", "not a valid URL"},
	} {
		cfg := &Config{
			Providers: []Provider{{Name: "p", Type: "github", BaseURL: tc.url, TokenEnv: "TEST_GH_TOKEN", Protocol: "ssh"}},
		}
		err := cfg.Validate()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: expected no error, got %v", tc.url, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), "provider p: base_url") || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: expected an error with %q, got %v", tc.url, tc.want, err)
		}
	}
}

func TestLoadGitLabSubpath(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
providers:
  - name: gl
    type: gitlab
    base_url: https://example.com/gitlab/
    token_env: TEST_GH_TOKEN
    protocol: https
`)
	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Providers[0].BaseURL; got != "https://example.com/gitlab" {
		t.Fatalf("base_url = %q", got)
	}
}

const secret = "ghp_SYNTHETIC0123456789secretTOKEN"

// leakValues are synthetic values: short and without a known prefix, with a
// known prefix, long.
var leakValues = []string{
	"ABCDEF1234567890XYZ",
	"ghp_example",
	secret,
	"x9Zq-opaque-value-0123456789ABCDEFGHIJKLMNOPQRSTUV",
}

type leakCase struct {
	name      string
	overrides map[string]string // replaces default fields of the provider
	extra     string            // additional lines in the provider
	provRaw   string            // replaces the whole provider block if not empty
}

func leakCases(v string) []leakCase {
	return []leakCase{
		{name: "token_env", overrides: map[string]string{"token_env": v}},
		{name: "type", overrides: map[string]string{"type": v}},
		{name: "protocol", overrides: map[string]string{"protocol": v}},
		{name: "base_url", overrides: map[string]string{"base_url": v}},
		{name: "base_url userinfo", overrides: map[string]string{"base_url": "https://" + v + "@github.com"}},
		{name: "base_url user:pass", overrides: map[string]string{"base_url": "https://user:" + v + "@github.com"}},
		{name: "base_url path", overrides: map[string]string{"base_url": "https://github.com/" + v + "/api"}},
		{name: "base_url host", overrides: map[string]string{"base_url": "https://" + v + "@:443"}},
		{name: "orgs for gitlab", overrides: map[string]string{"type": "gitlab"}, extra: "orgs: [" + v + "]"},
		{name: "groups for github", extra: "groups: [" + v + "]"},
		{name: "orgs wrong type", extra: "orgs: " + v},
		{name: "orgs entry wrong type", extra: "orgs: [{" + v + ": 1}]"},
		{name: "unknown field", extra: v + ": 1"},
		{name: "unknown field with a space", extra: "\"" + v + " x\": 1"},
		{name: "syntax error", extra: "orgs: [" + v},
		{name: "provider entry is text", provRaw: "  - " + v + "\n"},
		{name: "name duplicated", provRaw: "  - {name: " + v + ", type: github}\n  - {name: " + v + ", type: github}\n"},
		{name: "name", overrides: map[string]string{"name": v, "type": "bitbucket"}},
	}
}

func TestErrorsNeverContainConfigValues(t *testing.T) {
	order := []string{"name", "type", "base_url", "token_env", "protocol"}
	defaults := map[string]string{"name": "p", "type": "github", "base_url": "https://github.com", "token_env": "TEST_GH_TOKEN", "protocol": "ssh"}
	for _, v := range leakValues {
		for _, c := range leakCases(v) {
			t.Run(c.name+"/"+v[:4], func(t *testing.T) {
				if strings.HasPrefix(c.name, "name") && providerLabel(v, 1) == v {
					t.Skip("a harmless provider name may be printed")
				}
				e := setup(t)
				var prov string
				if c.provRaw != "" {
					prov = c.provRaw
				} else {
					prov = "  - name: " + c.valueOrDefault("name", defaults) + "\n"
					for _, k := range order[1:] {
						prov += "    " + k + ": " + c.valueOrDefault(k, defaults) + "\n"
					}
					if c.extra != "" {
						prov += "    " + c.extra + "\n"
					}
				}
				writeFile(t, e.root, "providers:\n"+prov)
				_, err := Load(e.opts())
				if err == nil {
					t.Fatal("expected an error")
				}
				if strings.Contains(err.Error(), v) || strings.Contains(err.Error(), v[:8]) {
					t.Fatalf("config value %q in the error message:\n%s", v, err)
				}
			})
		}
	}
}

func (c leakCase) valueOrDefault(k string, defaults map[string]string) string {
	if v, ok := c.overrides[k]; ok {
		return v
	}
	return defaults[k]
}

func TestProviderLabel(t *testing.T) {
	for _, tc := range []struct {
		name, want string
	}{
		{"github", "github"},
		{"sample-gitlab_2", "sample-gitlab_2"},
		{"", "#3"},
		{strings.Repeat("a", 40), strings.Repeat("a", 40)},
		{strings.Repeat("a", 41), "#3"},
		{"my github", "#3"},
		{"name:x", "#3"},
		{"ghp_abc", "#3"},
		{"GHP_abc", "#3"},
		{"github_pat_abc", "#3"},
		{"glpat-abc", "#3"},
	} {
		if got := providerLabel(tc.name, 3); got != tc.want {
			t.Errorf("providerLabel(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestProviderNameShownWhenHarmless(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
providers:
  - name: gh-1
    type: bitbucket
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
  - name: ghp_secretname
    type: bitbucket
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "provider gh-1: type invalid") ||
		!strings.Contains(err.Error(), "provider #2: type invalid") || strings.Contains(err.Error(), "secretname") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestTokenEnvMustBeVariableName(t *testing.T) {
	for _, v := range []string{secret, "ghp_example", "github_pat_x", "with spaces", "a-b"} {
		cfg := &Config{
			Providers: []Provider{{Name: "p", Type: "github", BaseURL: "https://github.com", TokenEnv: v, Protocol: "ssh"}},
		}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "provider p: token_env must be the name of an environment variable") {
			t.Fatalf("%q: unexpected: %v", v, err)
		}
	}
}

func TestTokenEnvUnsetDoesNotPrintName(t *testing.T) {
	t.Setenv("TEST_NOT_SET_VAR", "")
	cfg := &Config{
		Providers: []Provider{{Name: "p", Type: "github", BaseURL: "https://github.com", TokenEnv: "TEST_NOT_SET_VAR", Protocol: "ssh"}},
	}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "provider p: the environment variable named in token_env is not set") ||
		strings.Contains(err.Error(), "TEST_NOT_SET_VAR") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestLoadReportsDecodeAndFieldErrorsTogether(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
mystery: 1
providers:
  - name: a
    type: github
    base_url: https://github.com/api/v3
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"line 2: unknown field", "provider a: base_url contains an API path", e.root} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
}

func TestLoadProviderErrorsAreNotSwallowed(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
providers:
  - name: a
    type: github
    base_url: https://github.com
    protocl: ssh
    protocol: svn
  - name: b
    type: github
    base_url: https://github.com
    protocol: ssh
    token_env: [x]
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"line 6: provider a: unknown field",
		"provider a: protocol invalid",
		"provider a: token_env missing",
		"provider b: field token_env does not have the expected type",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"no providers", "provider b: token_env missing"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("unexpected message %q\ngot:\n%s", unwanted, err)
		}
	}
}

func TestLoadDuplicateKeys(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "\nproviders: []\n"+providerYAML)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "line 4: field providers given more than once") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestLoadLeadingDocumentMarkerIsFine(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "---\n# comment"+providerYAML)
	if _, err := Load(e.opts()); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRejectsMultipleDocuments(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML+"---\nproviders: []\n")
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "multiple YAML documents") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestLoadRejectsMultipleDocumentsWhenFirstIsBroken(t *testing.T) {
	for name, body := range map[string]string{
		"syntax error": "providers: [\n---\nproviders: x\n",
		"type error":   "mystery: 1\nproviders: foo\n---\nproviders: y\n",
		"header":       "---\nproviders: [\n---\nproviders: y\n",
	} {
		e := setup(t)
		writeFile(t, e.root, body)
		_, err := Load(e.opts())
		if err == nil || !strings.Contains(err.Error(), "multiple YAML documents") {
			t.Errorf("%s: unexpected: %v", name, err)
		}
		if name != "type error" && (err == nil || !strings.Contains(err.Error(), "possibly multiple YAML documents")) {
			t.Errorf("%s: the heuristic detection must be worded as uncertain: %v", name, err)
		}
	}
}

func TestLoadSyntaxErrorAborts(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "providers: [\n")
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "not valid YAML") || !strings.Contains(err.Error(), e.root) {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestLoadDuplicateProviderNamesInOneFile(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML)
	local := filepath.Join(e.work, LocalFile)
	writeFile(t, local, providerYAML+`
  - name: gh
    type: github
    base_url: https://github.example.com
    token_env: TEST_GH_TOKEN
    protocol: https
`)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), local) || strings.Count(err.Error(), "duplicate name") != 1 {
		t.Fatalf("expected exactly one message with the file path, got %v", err)
	}
}

func TestValidateEmptyOrgsGroupsAreErrors(t *testing.T) {
	for typ, field := range map[string]string{"github": "groups", "gitlab": "orgs"} {
		e := setup(t)
		writeFile(t, e.root, `
providers:
  - name: p
    type: `+typ+`
    base_url: https://example.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
    `+field+`: []
`)
		_, err := Load(e.opts())
		if err == nil || !strings.Contains(err.Error(), "provider p: "+field+" is only valid for") {
			t.Errorf("%s/%s: expected an error, got %v", typ, field, err)
		}
	}
}

func TestNameWithNonTextTagIsNeverPrinted(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(secret))
	e := setup(t)
	writeFile(t, e.root, `
providers:
  - name: !!binary `+b64+`
    type: bitbucket
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
  - name: 12345
    type: !!binary `+b64+`
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, unwanted := range []string{b64, secret, "12345"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Fatalf("value %q must not be in the message:\n%s", unwanted, err)
		}
	}
	for _, want := range []string{
		"provider #1: field name does not have the expected type",
		"provider #1: type invalid",
		"provider #2: field name does not have the expected type",
		"provider #2: field type does not have the expected type",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"name missing", "type missing"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("unexpected message %q\ngot:\n%s", unwanted, err)
		}
	}
}

func TestLoadNonTextValuesAreTypeErrors(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "providers:\n  - name: p\n    type: github\n    base_url: https://github.com\n    token_env: TEST_GH_TOKEN\n    protocol: true\n    orgs: [1, a]\n")
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"provider p: field protocol does not have the expected type",
		"provider p: field orgs does not have the expected type",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"protocol missing"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("unexpected message %q\ngot:\n%s", unwanted, err)
		}
	}
}

func TestLoadDuplicateProviderIsStillValidated(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML+`
  - name: gh
    type: gitlab
    base_url: https://gitlab.com/api/v4
    protocol: git
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("expected an error")
	}
	if n := strings.Count(err.Error(), "duplicate name"); n != 1 {
		t.Errorf("expected exactly one duplicate message, got %d:\n%s", n, err)
	}
	for _, want := range []string{"provider gh: base_url contains an API path", "provider gh: protocol invalid", "provider gh: token_env missing"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
}

func TestLoadDuplicateInLocalReplacingRootIsStillValidated(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML)
	writeFile(t, filepath.Join(e.work, LocalFile), providerYAML+`
  - name: gh
    type: github
    base_url: https://github.com
    protocol: ssh
`)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "provider gh: token_env missing") || strings.Count(err.Error(), "duplicate name") != 1 {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestLoadSyntaxErrorInSecondDocumentKeepsEarlierErrors(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
mystery: 1
providers:
  - name: a
    type: github
    base_url: https://github.com
    protocol: svn
---
providers: [
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{
		"line 2: unknown field",
		"provider a: protocol invalid",
		"provider a: token_env missing",
		"contains multiple YAML documents",
		"not valid YAML",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
	if strings.Contains(err.Error(), "possibly") {
		t.Errorf("a certain detection must not be reported as uncertain:\n%s", err)
	}
}

func TestLoadSyntaxErrorInSecondDocumentWithMerge(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML)
	writeFile(t, filepath.Join(e.work, LocalFile), `
providers:
  - name: gh
    type: github
    base_url: https://github.com
    protocol: svn
---
providers: [
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"provider gh: protocol invalid", "provider gh: token_env missing", "contains multiple YAML documents", "not valid YAML"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message missing: %q\ngot:\n%s", want, err)
		}
	}
}

func TestLoadMergeKeyNotSupported(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
base: &base
  type: github
providers:
  - <<: *base
    name: p
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "line 5: provider p: YAML merge key << is not supported") {
		t.Fatalf("unexpected: %v", err)
	}
	if strings.Contains(err.Error(), "line 5: provider p: unknown field") {
		t.Errorf("a merge key must not be reported as an unknown field: %v", err)
	}
}

func TestLoadAliasesForValuesWork(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, `
providers:
  - name: gh
    type: github
    base_url: &url https://github.com
    token_env: &tok TEST_GH_TOKEN
    protocol: ssh
    orgs: &orgs [a, b]
  - name: gh2
    type: github
    base_url: *url
    token_env: *tok
    protocol: https
    orgs: *orgs
`)
	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Providers[1]; p.BaseURL != "https://github.com" || p.TokenEnv != "TEST_GH_TOKEN" || len(p.Orgs) != 2 {
		t.Fatalf("alias not resolved: %+v", p)
	}
}

func TestProviderLabelMethod(t *testing.T) {
	tests := []struct {
		name string
		pos  int
		want string
	}{
		{"github", 1, "github"},
		{"sample-gitlab", 2, "sample-gitlab"},
		{"ghp_AbCdEf0123456789", 3, "#3"},
		{"with spaces", 4, "#4"},
		{"", 5, "#5"},
	}
	for _, tt := range tests {
		if got := (Provider{Name: tt.name}).Label(tt.pos); got != tt.want {
			t.Errorf("Label(%q, %d) = %q, want %q", tt.name, tt.pos, got, tt.want)
		}
	}
}

func TestLoadTargetDirIsRejected(t *testing.T) {
	for name, body := range map[string]string{
		"value": "target_dir: /somewhere\n" + providerYAML,
		"empty": "target_dir:\n" + providerYAML,
		"type":  "target_dir: 123\n" + providerYAML,
		"list":  "target_dir: [a]\n" + providerYAML,
	} {
		for _, where := range []string{"root", "local"} {
			e := setup(t)
			path := e.root
			if where == "local" {
				path = filepath.Join(e.work, LocalFile)
				writeFile(t, e.root, providerYAML)
			}
			writeFile(t, path, body)
			_, err := Load(e.opts())
			if err == nil || !strings.Contains(err.Error(), "target_dir is no longer supported; repos live in the start directory") {
				t.Errorf("%s/%s: unexpected: %v", name, where, err)
				continue
			}
			if strings.Contains(err.Error(), "somewhere") {
				t.Errorf("%s/%s: value in the message: %v", name, where, err)
			}
		}
	}
}

func TestExampleConfigHasNoTargetDir(t *testing.T) {
	if strings.Contains(example, "target_dir") {
		t.Error("the example config must not contain target_dir")
	}
}

func TestProviderNameMustBeHarmless(t *testing.T) {
	long := strings.Repeat("a", 41)
	for _, name := range []string{"ghp_AbCdEf0123456789", "github_pat_x", "glpat-abc", long, "with spaces", "path/x", "ä", "a:b"} {
		cfg := &Config{Providers: []Provider{
			{Name: "ok", Type: "github", BaseURL: "https://github.com", TokenEnv: "TEST_GH_TOKEN", Protocol: "ssh"},
			{Name: name, Type: "github", BaseURL: "https://github.com", TokenEnv: "TEST_GH_TOKEN", Protocol: "ssh"},
		}}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "provider #2: name must be 1–40 characters: letters, digits, - and _") {
			t.Errorf("%q: unexpected: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), name) {
			t.Errorf("name in the message: %v", err)
		}
	}
	for _, name := range []string{"github", "sample-gitlab_2", strings.Repeat("a", 40), "A1"} {
		cfg := &Config{Providers: []Provider{{Name: name, Type: "github", BaseURL: "https://github.com", TokenEnv: "TEST_GH_TOKEN", Protocol: "ssh"}}}
		t.Setenv("TEST_GH_TOKEN", "x")
		if err := cfg.Validate(); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}
