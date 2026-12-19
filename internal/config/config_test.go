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
	work, root, target string
}

func setup(t *testing.T) env {
	t.Helper()
	dir := t.TempDir()
	e := env{
		work:   filepath.Join(dir, "work"),
		root:   filepath.Join(dir, "xdg", "checkout-cli", "config.yaml"),
		target: filepath.Join(dir, "target"),
	}
	for _, d := range []string{e.work, e.target} {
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
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML)

	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TargetDir != e.target || len(cfg.Providers) != 1 || cfg.Providers[0].Token() != "secret" {
		t.Fatalf("unerwartete Config: %+v", cfg)
	}
}

func TestLoadLocalOnlyRelativeTargetDir(t *testing.T) {
	e := setup(t)
	writeFile(t, filepath.Join(e.work, LocalFile), "target_dir: ..\n"+providerYAML)

	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TargetDir != e.work {
		t.Fatalf("target_dir = %s, erwartet %s", cfg.TargetDir, e.work)
	}
}

func TestLoadMerge(t *testing.T) {
	e := setup(t)
	t.Setenv("TEST_GL_TOKEN", "secret")
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML+`
  - name: gl
    type: gitlab
    base_url: https://gitlab.com
    token_env: TEST_GL_TOKEN
    protocol: ssh
`)
	writeFile(t, filepath.Join(e.work, LocalFile), `
target_dir: ..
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
	if cfg.TargetDir != e.work {
		t.Errorf("target_dir = %s, erwartet lokalen Wert %s", cfg.TargetDir, e.work)
	}
	names := []string{}
	for _, p := range cfg.Providers {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "gh,gl,gh2" {
		t.Fatalf("Provider = %v", names)
	}
	gl := cfg.Providers[1]
	if gl.BaseURL != "https://gitlab.example.com" || gl.Protocol != "https" || len(gl.Groups) != 1 {
		t.Errorf("gl nicht vollständig ersetzt: %+v", gl)
	}
}

func TestLoadExplicitPathIgnoresOthers(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: /gibt/es/nicht\n")
	writeFile(t, filepath.Join(e.work, LocalFile), "target_dir: /gibt/es/nicht\n")
	explicit := filepath.Join(e.work, "other.yaml")
	writeFile(t, explicit, "target_dir: "+e.target+providerYAML)

	o := e.opts()
	o.ExplicitPath = explicit
	cfg, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TargetDir != e.target {
		t.Fatalf("target_dir = %s", cfg.TargetDir)
	}
}

func TestLoadExplicitPathMissing(t *testing.T) {
	e := setup(t)
	o := e.opts()
	o.ExplicitPath = filepath.Join(e.work, "fehlt.yaml")
	if _, err := Load(o); err == nil {
		t.Fatal("Fehler erwartet")
	}
	if _, err := os.Stat(e.root); err == nil {
		t.Fatal("bei --config darf keine Beispiel-Config angelegt werden")
	}
}

func TestLoadCreatesExample(t *testing.T) {
	e := setup(t)
	_, err := Load(e.opts())
	if !errors.Is(err, ErrExampleCreated) {
		t.Fatalf("ErrExampleCreated erwartet, bekam %v", err)
	}
	if _, err := os.Stat(e.root); err != nil {
		t.Fatalf("Beispiel-Config fehlt: %v", err)
	}
	if _, err := readFile(e.root); err != nil {
		t.Fatalf("Beispiel-Config nicht lesbar: %v", err)
	}
}

func TestLoadUnknownField(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+"\ntarget: x\n"+providerYAML)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "Zeile 2: unbekanntes Feld") {
		t.Fatalf("Fehler für unbekanntes Feld erwartet, bekam %v", err)
	}
	if strings.Contains(err.Error(), "target:") || strings.Contains(err.Error(), `"target"`) {
		t.Fatalf("Feldname darf nicht ausgegeben werden: %v", err)
	}
}

func TestValidateReportsAllErrors(t *testing.T) {
	t.Setenv("TEST_UNSET", "")
	cfg := &Config{
		TargetDir: "/gibt/es/nicht",
		Providers: []Provider{
			{Name: "a", Type: "bitbucket", BaseURL: "ftp://x", TokenEnv: "TEST_UNSET", Protocol: "git"},
			{Name: "b", Type: "github", Groups: []string{"x"}},
			{Name: "b", Type: "gitlab", Orgs: []string{"x"}, BaseURL: "https://gitlab.com", TokenEnv: "TEST_UNSET", Protocol: "ssh"},
			{},
		},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	for _, want := range []string{
		"target_dir existiert nicht oder ist kein Verzeichnis",
		"provider a: type ungültig (erlaubt: github, gitlab)",
		"provider a: base_url muss mit http:// oder https:// beginnen",
		"provider a: protocol ungültig (erlaubt: ssh, https)",
		"provider a: die in token_env angegebene Umgebungsvariable ist nicht gesetzt",
		"provider b: groups gilt nur für gitlab",
		"provider b: base_url fehlt",
		"provider b: protocol fehlt",
		"provider b: token_env fehlt",
		"provider b: name doppelt vergeben",
		"provider b: orgs gilt nur für github",
		"provider b: die in token_env angegebene Umgebungsvariable ist nicht gesetzt",
		"provider #4: name fehlt",
		"provider #4: type fehlt",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"/gibt/es/nicht", "bitbucket", "ftp", "TEST_UNSET", `"git"`} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("Config-Wert %q darf nicht in der Meldung stehen:\n%s", unwanted, err)
		}
	}
}

func TestValidateNoProviders(t *testing.T) {
	cfg := &Config{}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "target_dir fehlt") || !strings.Contains(err.Error(), "keine providers") {
		t.Fatalf("unerwartet: %v", err)
	}
}

func TestResolveDirHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	got, err := resolveDir("~/x", "/base")
	if err != nil || got != filepath.Join(home, "x") {
		t.Fatalf("got %s, %v", got, err)
	}
}

func TestLoadTrimsTrailingSlashOfBaseURL(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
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
		t.Fatalf("base_url = %q, erwartet ohne abschließenden /", got)
	}
}

func TestLoadRejectsAPIPathInBaseURL(t *testing.T) {
	for _, tc := range []struct{ typ, url string }{
		{"github", "https://github.example.com/api/v3"},
		{"github", "https://github.example.com/api/v3/"},
		{"gitlab", "https://gitlab.example.com/api/v4"},
	} {
		e := setup(t)
		writeFile(t, e.root, "target_dir: "+e.target+`
providers:
  - name: p
    type: `+tc.typ+`
    base_url: `+tc.url+`
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
		_, err := Load(e.opts())
		if err == nil || !strings.Contains(err.Error(), "provider p: base_url") || !strings.Contains(err.Error(), "ohne API-Pfad") {
			t.Errorf("%s: Fehler zu API-Pfad erwartet, bekam %v", tc.url, err)
		}
	}
}

func TestValidateBaseURL(t *testing.T) {
	t.Setenv("TEST_GH_TOKEN", "secret")
	for _, tc := range []struct {
		url  string
		want string // leer = gültig
	}{
		{"https://github.com", ""},
		{"https://github.com:8443", ""},
		{"http://localhost:8080", ""},
		{"https://gitlab.example.com/gitlab", ""},
		{"ftp://x", "muss mit http:// oder https:// beginnen"},
		{"github.com", "muss mit http:// oder https:// beginnen"},
		{"https://", "enthält keinen Host"},
		{"https://:443", "enthält keinen Host"},
		{"https://api.github.com", "https://github.com verwenden"},
		{"https://API.GitHub.com/", "https://github.com verwenden"},
		{"https://api.github.com.", "https://github.com verwenden"},
		{"https://API.GitHub.com.:443/", "https://github.com verwenden"},
		{"https://api.github.com/api/v3", "https://github.com verwenden"},
		{"https://user:pw@github.com", "keine Zugangsdaten"},
		{"https://ghp_token@github.com", "keine Zugangsdaten"},
		{"https:///api/v3", "enthält keinen Host"},
		{"https://github.example.com/api/v3", "ohne API-Pfad"},
		{"https://gitlab.example.com/api/v4", "ohne API-Pfad"},
		{"https://exa mple.com", "keine gültige URL"},
	} {
		cfg := &Config{
			TargetDir: t.TempDir(),
			Providers: []Provider{{Name: "p", Type: "github", BaseURL: tc.url, TokenEnv: "TEST_GH_TOKEN", Protocol: "ssh"}},
		}
		err := cfg.Validate()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: kein Fehler erwartet, bekam %v", tc.url, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), "provider p: base_url") || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: Fehler mit %q erwartet, bekam %v", tc.url, tc.want, err)
		}
	}
}

func TestLoadGitLabSubpath(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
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

// leakValues sind synthetische Werte: kurz und ohne bekanntes Präfix, mit
// bekanntem Präfix, lang.
var leakValues = []string{
	"ABCDEF1234567890XYZ",
	"ghp_example",
	secret,
	"x9Zq-opaque-value-0123456789ABCDEFGHIJKLMNOPQRSTUV",
}

type leakCase struct {
	name      string
	target    string            // ersetzt target_dir, wenn nicht leer
	overrides map[string]string // ersetzt Standardfelder des Providers
	extra     string            // zusätzliche Zeilen im Provider
	provRaw   string            // ersetzt den ganzen Providerblock, wenn nicht leer
}

func leakCases(v string) []leakCase {
	return []leakCase{
		{name: "token_env", overrides: map[string]string{"token_env": v}},
		{name: "type", overrides: map[string]string{"type": v}},
		{name: "protocol", overrides: map[string]string{"protocol": v}},
		{name: "base_url", overrides: map[string]string{"base_url": v}},
		{name: "base_url Userinfo", overrides: map[string]string{"base_url": "https://" + v + "@github.com"}},
		{name: "base_url user:pass", overrides: map[string]string{"base_url": "https://user:" + v + "@github.com"}},
		{name: "base_url Pfad", overrides: map[string]string{"base_url": "https://github.com/" + v + "/api"}},
		{name: "base_url Host", overrides: map[string]string{"base_url": "https://" + v + "@:443"}},
		{name: "target_dir", target: "/gibt/es/nicht/" + v},
		{name: "orgs bei gitlab", overrides: map[string]string{"type": "gitlab"}, extra: "orgs: [" + v + "]"},
		{name: "groups bei github", extra: "groups: [" + v + "]"},
		{name: "orgs falscher Typ", extra: "orgs: " + v},
		{name: "orgs Eintrag falscher Typ", extra: "orgs: [{" + v + ": 1}]"},
		{name: "unbekanntes Feld", extra: v + ": 1"},
		{name: "unbekanntes Feld mit Leerzeichen", extra: "\"" + v + " x\": 1"},
		{name: "Syntaxfehler", extra: "orgs: [" + v},
		{name: "Providereintrag Text", provRaw: "  - " + v + "\n"},
		{name: "name doppelt", provRaw: "  - {name: " + v + ", type: github}\n  - {name: " + v + ", type: github}\n"},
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
					t.Skip("harmloser Providername darf ausgegeben werden")
				}
				e := setup(t)
				target := e.target
				if c.target != "" {
					target = c.target
				}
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
				writeFile(t, e.root, "target_dir: "+target+"\nproviders:\n"+prov)
				_, err := Load(e.opts())
				if err == nil {
					t.Fatal("Fehler erwartet")
				}
				if strings.Contains(err.Error(), v) || strings.Contains(err.Error(), v[:8]) {
					t.Fatalf("Config-Wert %q in Fehlermeldung:\n%s", v, err)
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
		{"mein github", "#3"},
		{"name:x", "#3"},
		{"ghp_abc", "#3"},
		{"GHP_abc", "#3"},
		{"github_pat_abc", "#3"},
		{"glpat-abc", "#3"},
	} {
		if got := providerLabel(tc.name, 3); got != tc.want {
			t.Errorf("providerLabel(%q) = %q, erwartet %q", tc.name, got, tc.want)
		}
	}
}

func TestProviderNameShownWhenHarmless(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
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
	if err == nil || !strings.Contains(err.Error(), "provider gh-1: type ungültig") ||
		!strings.Contains(err.Error(), "provider #2: type ungültig") || strings.Contains(err.Error(), "secretname") {
		t.Fatalf("unerwartet: %v", err)
	}
}

func TestTokenEnvMustBeVariableName(t *testing.T) {
	for _, v := range []string{secret, "ghp_example", "github_pat_x", "mit Leerzeichen", "a-b"} {
		cfg := &Config{
			TargetDir: t.TempDir(),
			Providers: []Provider{{Name: "p", Type: "github", BaseURL: "https://github.com", TokenEnv: v, Protocol: "ssh"}},
		}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "provider p: token_env muss der Name einer Umgebungsvariable sein") {
			t.Fatalf("%q: unerwartet: %v", v, err)
		}
	}
}

func TestTokenEnvUnsetDoesNotPrintName(t *testing.T) {
	t.Setenv("TEST_NOT_SET_VAR", "")
	cfg := &Config{
		TargetDir: t.TempDir(),
		Providers: []Provider{{Name: "p", Type: "github", BaseURL: "https://github.com", TokenEnv: "TEST_NOT_SET_VAR", Protocol: "ssh"}},
	}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "provider p: die in token_env angegebene Umgebungsvariable ist nicht gesetzt") ||
		strings.Contains(err.Error(), "TEST_NOT_SET_VAR") {
		t.Fatalf("unerwartet: %v", err)
	}
}

func TestLoadReportsDecodeAndFieldErrorsTogether(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
unbekannt: 1
providers:
  - name: a
    type: github
    base_url: https://github.com/api/v3
    token_env: TEST_GH_TOKEN
    protocol: ssh
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	for _, want := range []string{"Zeile 2: unbekanntes Feld", "provider a: base_url enthält einen API-Pfad", e.root} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
}

func TestLoadProviderErrorsAreNotSwallowed(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
providers:
  - name: a
    type: github
    base_url: https://github.com
    protokol: ssh
    protocol: svn
  - name: b
    type: github
    base_url: https://github.com
    protocol: ssh
    token_env: [x]
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	for _, want := range []string{
		"Zeile 6: provider a: unbekanntes Feld",
		"provider a: protocol ungültig",
		"provider a: token_env fehlt",
		"provider b: Feld token_env hat nicht den erwarteten Typ",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"keine providers", "provider b: token_env fehlt"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("unerwartete Meldung %q\nbekam:\n%s", unwanted, err)
		}
	}
}

func TestLoadDuplicateKeys(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+"\ntarget_dir: "+e.target+providerYAML)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "Zeile 2: Feld target_dir mehrfach angegeben") {
		t.Fatalf("unerwartet: %v", err)
	}
}

func TestLoadLeadingDocumentMarkerIsFine(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "---\n# Kommentar\ntarget_dir: "+e.target+providerYAML)
	if _, err := Load(e.opts()); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRejectsMultipleDocuments(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML+"---\ntarget_dir: /x\n")
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "mehrere YAML-Dokumente") {
		t.Fatalf("unerwartet: %v", err)
	}
}

func TestLoadRejectsMultipleDocumentsWhenFirstIsBroken(t *testing.T) {
	for name, body := range map[string]string{
		"Syntaxfehler": "target_dir: [\n---\ntarget_dir: x\n",
		"Typfehler":    "target_dir: x\nunbekannt: 1\nproviders: foo\n---\ntarget_dir: y\n",
		"Kopf":         "---\ntarget_dir: [\n---\ntarget_dir: y\n",
	} {
		e := setup(t)
		writeFile(t, e.root, body)
		_, err := Load(e.opts())
		if err == nil || !strings.Contains(err.Error(), "mehrere YAML-Dokumente") {
			t.Errorf("%s: unerwartet: %v", name, err)
		}
		if name != "Typfehler" && (err == nil || !strings.Contains(err.Error(), "möglicherweise mehrere YAML-Dokumente")) {
			t.Errorf("%s: heuristische Erkennung muss als unsicher formuliert sein: %v", name, err)
		}
	}
}

func TestLoadSyntaxErrorAborts(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: [\n")
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "kein gültiges YAML") || !strings.Contains(err.Error(), e.root) {
		t.Fatalf("unerwartet: %v", err)
	}
}

func TestLoadEmptyLocalTargetDirIsError(t *testing.T) {
	for _, local := range []string{`target_dir: ""`, "target_dir:"} {
		e := setup(t)
		writeFile(t, e.root, "target_dir: "+e.target+providerYAML)
		writeFile(t, filepath.Join(e.work, LocalFile), local+"\n")
		_, err := Load(e.opts())
		if err == nil || !strings.Contains(err.Error(), "target_dir ist leer") {
			t.Errorf("%q: Fehler erwartet, bekam %v", local, err)
		}
	}
}

func TestLoadMissingLocalTargetDirKeepsRoot(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML)
	writeFile(t, filepath.Join(e.work, LocalFile), "providers: []\n")
	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TargetDir != e.target {
		t.Fatalf("target_dir = %s", cfg.TargetDir)
	}
}

func TestLoadDuplicateProviderNamesInOneFile(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML)
	local := filepath.Join(e.work, LocalFile)
	writeFile(t, local, providerYAML+`
  - name: gh
    type: github
    base_url: https://github.example.com
    token_env: TEST_GH_TOKEN
    protocol: https
`)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), local) || strings.Count(err.Error(), "name doppelt vergeben") != 1 {
		t.Fatalf("genau eine Meldung mit Dateipfad erwartet, bekam %v", err)
	}
}

func TestValidateEmptyOrgsGroupsAreErrors(t *testing.T) {
	for typ, field := range map[string]string{"github": "groups", "gitlab": "orgs"} {
		e := setup(t)
		writeFile(t, e.root, "target_dir: "+e.target+`
providers:
  - name: p
    type: `+typ+`
    base_url: https://example.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
    `+field+`: []
`)
		_, err := Load(e.opts())
		if err == nil || !strings.Contains(err.Error(), "provider p: "+field+" gilt nur für") {
			t.Errorf("%s/%s: Fehler erwartet, bekam %v", typ, field, err)
		}
	}
}

func TestNameWithNonTextTagIsNeverPrinted(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(secret))
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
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
		t.Fatal("Fehler erwartet")
	}
	for _, unwanted := range []string{b64, secret, "12345"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Fatalf("Wert %q darf nicht in der Meldung stehen:\n%s", unwanted, err)
		}
	}
	for _, want := range []string{
		"provider #1: Feld name hat nicht den erwarteten Typ",
		"provider #1: type ungültig",
		"provider #2: Feld name hat nicht den erwarteten Typ",
		"provider #2: Feld type hat nicht den erwarteten Typ",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"name fehlt", "type fehlt"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("unerwartete Meldung %q\nbekam:\n%s", unwanted, err)
		}
	}
}

func TestLoadNonTextValuesAreTypeErrors(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: 123\nproviders:\n  - name: p\n    type: github\n    base_url: https://github.com\n    token_env: TEST_GH_TOKEN\n    protocol: true\n    orgs: [1, a]\n")
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	for _, want := range []string{
		"Feld target_dir hat nicht den erwarteten Typ",
		"provider p: Feld protocol hat nicht den erwarteten Typ",
		"provider p: Feld orgs hat nicht den erwarteten Typ",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"target_dir fehlt", "target_dir ist leer", "protocol fehlt"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("unerwartete Meldung %q\nbekam:\n%s", unwanted, err)
		}
	}
}

func TestLoadDuplicateProviderIsStillValidated(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML+`
  - name: gh
    type: gitlab
    base_url: https://gitlab.com/api/v4
    protocol: git
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	if n := strings.Count(err.Error(), "name doppelt vergeben"); n != 1 {
		t.Errorf("genau eine Duplikat-Meldung erwartet, %d:\n%s", n, err)
	}
	for _, want := range []string{"provider gh: base_url enthält einen API-Pfad", "provider gh: protocol ungültig", "provider gh: token_env fehlt"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
}

func TestLoadDuplicateInLocalReplacingRootIsStillValidated(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML)
	writeFile(t, filepath.Join(e.work, LocalFile), providerYAML+`
  - name: gh
    type: github
    base_url: https://github.com
    protocol: ssh
`)
	_, err := Load(e.opts())
	if err == nil || !strings.Contains(err.Error(), "provider gh: token_env fehlt") || strings.Count(err.Error(), "name doppelt vergeben") != 1 {
		t.Fatalf("unerwartet: %v", err)
	}
}

func TestLoadSyntaxErrorInSecondDocumentKeepsEarlierErrors(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
unbekannt: 1
providers:
  - name: a
    type: github
    base_url: https://github.com
    protocol: svn
---
target_dir: [
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	for _, want := range []string{
		"Zeile 2: unbekanntes Feld",
		"provider a: protocol ungültig",
		"provider a: token_env fehlt",
		"enthält mehrere YAML-Dokumente",
		"kein gültiges YAML",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
	if strings.Contains(err.Error(), "möglicherweise") {
		t.Errorf("sichere Erkennung darf nicht als unsicher gemeldet werden:\n%s", err)
	}
}

func TestLoadSyntaxErrorInSecondDocumentWithMerge(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+providerYAML)
	writeFile(t, filepath.Join(e.work, LocalFile), `
providers:
  - name: gh
    type: github
    base_url: https://github.com
    protocol: svn
---
target_dir: [
`)
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	for _, want := range []string{"provider gh: protocol ungültig", "provider gh: token_env fehlt", "enthält mehrere YAML-Dokumente", "kein gültiges YAML"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
}

func TestLoadMergeKeyNotSupported(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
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
	if err == nil || !strings.Contains(err.Error(), "Zeile 5: provider p: YAML-Merge-Key << wird nicht unterstützt") {
		t.Fatalf("unerwartet: %v", err)
	}
	if strings.Contains(err.Error(), "Zeile 5: provider p: unbekanntes Feld") {
		t.Errorf("Merge-Key darf nicht als unbekanntes Feld gemeldet werden: %v", err)
	}
}

func TestLoadAliasesForValuesWork(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, "target_dir: "+e.target+`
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
		t.Fatalf("Alias nicht aufgelöst: %+v", p)
	}
}

func TestLoadTargetDirResolveErrorKeepsCollectedErrors(t *testing.T) {
	e := setup(t)
	t.Setenv("HOME", "")
	writeFile(t, e.root, "target_dir: ~/repos-geheim\n"+providerYAML+"---\ntarget_dir: [\n")
	_, err := Load(e.opts())
	if err == nil {
		t.Fatal("Fehler erwartet")
	}
	for _, want := range []string{"target_dir lässt sich nicht auflösen", "enthält mehrere YAML-Dokumente", "kein gültiges YAML"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Meldung fehlt: %q\nbekam:\n%s", want, err)
		}
	}
	for _, unwanted := range []string{"repos-geheim", "target_dir fehlt", "target_dir ist leer"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("unerwartet: %q\nbekam:\n%s", unwanted, err)
		}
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
		{"mit leerzeichen", 4, "#4"},
		{"", 5, "#5"},
	}
	for _, tt := range tests {
		if got := (Provider{Name: tt.name}).Label(tt.pos); got != tt.want {
			t.Errorf("Label(%q, %d) = %q, erwartet %q", tt.name, tt.pos, got, tt.want)
		}
	}
}
