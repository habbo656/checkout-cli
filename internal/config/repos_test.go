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
	{Provider: "sample-gitlab", Path: "gruppe/untergruppe/foo", Dir: "foo-gitlab", SSHURL: "git@gitlab.example.com:gruppe/untergruppe/foo.git", HTTPSURL: "https://gitlab.example.com/gruppe/untergruppe/foo.git"},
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
		t.Errorf("Rechte = %v, erwartet 0644", fi.Mode().Perm())
	}
	got, err := LoadRepos(work)
	if err != nil || !reflect.DeepEqual(got, sampleRepos) {
		t.Fatalf("LoadRepos = %+v, %v", got, err)
	}
	// Zweimal schreiben ändert nichts.
	first, _ := os.ReadFile(localFile(work))
	if err := SaveRepos(work, got); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(localFile(work)); string(first) != string(second) {
		t.Errorf("zweites Schreiben ändert die Datei:\n%s\n---\n%s", first, second)
	}
	// Keine temporären Dateien übrig.
	entries, _ := os.ReadDir(filepath.Dir(localFile(work)))
	if len(entries) != 1 {
		t.Errorf("Ordner enthält %d Einträge, erwartet 1", len(entries))
	}
}

func TestReposMissingFileOrSectionIsEmpty(t *testing.T) {
	work := t.TempDir()
	if got, err := LoadRepos(work); err != nil || got != nil {
		t.Errorf("ohne Datei: %v, %v", got, err)
	}
	writeFile(t, localFile(work), providerYAML)
	if got, err := LoadRepos(work); err != nil || got != nil {
		t.Errorf("ohne Abschnitt: %v, %v", got, err)
	}
	writeFile(t, localFile(work), "repos:\n")
	if got, err := LoadRepos(work); err != nil || got != nil {
		t.Errorf("leerer Abschnitt: %v, %v", got, err)
	}
}

func TestSaveReposKeepsOtherContentAndComments(t *testing.T) {
	work := t.TempDir()
	original := `# Kopfkommentar
providers:
  # der Provider
  - name: gh   # Name
    type: github
    base_url: https://github.com
    token_env: TEST_GH_TOKEN
    protocol: ssh
# vor repos
repos:
  - provider: gh
    path: alt/repo
    dir: repo
    ssh_url: git@github.com:alt/repo.git
    https_url: https://github.com/alt/repo.git
# Schluss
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
	for _, want := range []string{"# Kopfkommentar", "# der Provider", "# Name", "# vor repos", "# Schluss", "extra: 1", "token_env: TEST_GH_TOKEN", "path: sample/foo"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q fehlt:\n%s", want, s)
		}
	}
	if strings.Contains(s, "alt/repo") {
		t.Errorf("alter Eintrag noch vorhanden:\n%s", s)
	}
	if strings.Index(s, "providers:") > strings.Index(s, "repos:") || strings.Index(s, "repos:") > strings.Index(s, "extra:") {
		t.Errorf("Reihenfolge der Abschnitte geändert:\n%s", s)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("Rechte = %v, erwartet 0600", fi.Mode().Perm())
	}
	got, err := LoadRepos(work)
	if err != nil || !reflect.DeepEqual(got, sampleRepos) {
		t.Fatalf("LoadRepos = %+v, %v", got, err)
	}
}

func TestSaveReposAppendsToExistingFile(t *testing.T) {
	work := t.TempDir()
	writeFile(t, localFile(work), "# nur ein Kommentar\nproviders: []\n")
	if err := SaveRepos(work, sampleRepos[:1]); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(localFile(work))
	if !strings.HasPrefix(string(out), "# nur ein Kommentar\nproviders: []\nrepos:\n") {
		t.Errorf("Inhalt:\n%s", out)
	}
	// Nur Kommentare in der Datei bleiben erhalten.
	work = t.TempDir()
	writeFile(t, localFile(work), "# nur Kommentar")
	if err := SaveRepos(work, sampleRepos[:1]); err != nil {
		t.Fatal(err)
	}
	out, _ = os.ReadFile(localFile(work))
	if !strings.HasPrefix(string(out), "# nur Kommentar\nrepos:\n") {
		t.Errorf("Inhalt:\n%s", out)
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
		t.Fatalf("leere Liste: %+v, %v", got, err)
	}
	if out, _ := os.ReadFile(localFile(work)); !strings.Contains(string(out), "repos: []") {
		t.Errorf("Inhalt:\n%s", out)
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
			t.Errorf("Fall %d: Fehler erwartet", i)
		}
	}
	if out, _ := os.ReadFile(localFile(work)); string(out) != "providers: []\n" {
		t.Errorf("Datei verändert:\n%s", out)
	}
}

func TestLoadReposInvalidEntries(t *testing.T) {
	const secret = "geheimer-wert-123"
	tests := []struct {
		name string
		body string
		want []string
	}{
		{"fehlende Felder", "repos:\n  - provider: gh\n", []string{"repos #1: path fehlt", "repos #1: dir fehlt", "repos #1: ssh_url fehlt", "repos #1: https_url fehlt"}},
		{"leeres Feld", "repos:\n  - {provider: gh, path: '', dir: a, ssh_url: s, https_url: h}\n", []string{"repos #1: path ist leer"}},
		{"doppeltes dir", "repos:\n  - {provider: gh, path: a/x, dir: x, ssh_url: s, https_url: h}\n  - {provider: gh, path: b/x, dir: X, ssh_url: s, https_url: h}\n", []string{"repos #2: dir doppelt vergeben (wie repos #1)"}},
		{"unbekanntes Feld", "repos:\n  - {provider: gh, path: a/x, dir: x, ssh_url: s, https_url: h, " + secret + ": 1}\n", []string{"unbekanntes Feld"}},
		{"Typfehler", "repos:\n  - {provider: gh, path: 12, dir: x, ssh_url: s, https_url: h}\n", []string{"Feld path hat nicht den erwarteten Typ"}},
		{"Eintrag kein Mapping", "repos:\n  - " + secret + "\n", []string{"repos #1: Eintrag muss ein Mapping sein"}},
		{"repos kein Liste", "repos: " + secret + "\n", []string{"Feld repos hat nicht den erwarteten Typ"}},
		{"Syntaxfehler", "repos: [\n", []string{"kein gültiges YAML"}},
		{"mehrere Dokumente", "repos: []\n---\nx: 1\n", []string{"mehrere YAML-Dokumente"}},
	}
	for _, d := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", "a\nb", "a\x1bb"} {
		tests = append(tests, struct {
			name, body string
			want       []string
		}{"ungültiges dir " + strings.NewReplacer("\x00", "NUL", "\n", "LF", "\x1b", "ESC").Replace(d),
			"repos:\n  - {provider: gh, path: a/x, dir: " + yamlQuote(d) + ", ssh_url: s, https_url: h}\n",
			[]string{"repos #1: dir ist kein einfacher Ordnername", "repos #1: dir ist leer"}[boolIdx(d == ""):][:1]})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localFile(work), tt.body)
			got, err := LoadRepos(work)
			if err == nil || got != nil {
				t.Fatalf("Fehler erwartet, bekam %v, %v", got, err)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("Meldung fehlt %q:\n%s", w, err)
				}
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("Wert in der Meldung:\n%s", err)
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

// yamlQuote liefert s als YAML-Text in doppelten Anführungszeichen.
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
	if err == nil || !strings.Contains(err.Error(), "repos ist nur in der lokalen Config (.checkout-cli/config.yaml im Startordner) erlaubt") {
		t.Fatalf("unerwartet: %v", err)
	}
	// Auch bei --config.
	explicit := filepath.Join(e.work, "other.yaml")
	writeFile(t, explicit, providerYAML+"repos: []\n")
	o := e.opts()
	o.ExplicitPath = explicit
	if _, err := Load(o); err == nil || !strings.Contains(err.Error(), "repos ist nur in der lokalen Config") {
		t.Fatalf("--config: unerwartet: %v", err)
	}
}

func TestReposInLocalConfigIsAllowedAndUnknownProviderIsNoError(t *testing.T) {
	e := setup(t)
	writeFile(t, e.root, providerYAML)
	writeFile(t, localFile(e.work), "repos:\n  - {provider: gibt-es-nicht, path: a/x, dir: x, ssh_url: \"git@h:a/x.git\", https_url: \"https://h/a/x.git\"}\n  - {provider: gh, path: a/y, dir: y, ssh_url: \"git@h:a/y.git\", https_url: \"https://h/a/y.git\"}\n")
	cfg, err := Load(e.opts())
	if err != nil {
		t.Fatal(err)
	}
	repos, err := LoadRepos(e.work)
	if err != nil || len(repos) != 2 {
		t.Fatalf("LoadRepos = %v, %v", repos, err)
	}
	if cfg.HasProvider(repos[0].Provider) || !cfg.HasProvider(repos[1].Provider) {
		t.Errorf("HasProvider: unbekannt=%v bekannt=%v", cfg.HasProvider(repos[0].Provider), cfg.HasProvider(repos[1].Provider))
	}
}

// Bei --config gehört die Repo-Liste trotzdem zur lokalen Config des Startordners.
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
		t.Errorf("--config-Datei wurde verändert:\n%s", out)
	}
}

func TestSaveReposErrorsOnBrokenFile(t *testing.T) {
	work := t.TempDir()
	writeFile(t, localFile(work), "providers: [\n")
	if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), "kein gültiges YAML") {
		t.Errorf("unerwartet: %v", err)
	}
	if out, _ := os.ReadFile(localFile(work)); string(out) != "providers: [\n" {
		t.Errorf("Datei verändert:\n%s", out)
	}
	writeFile(t, localFile(work), "- a\n- b\n")
	if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), "Mapping") {
		t.Errorf("unerwartet: %v", err)
	}
}

// Gültige Basisdaten für Einträge in den folgenden Tests.
const okURLs = `ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git"`

func TestReposURLChecks(t *testing.T) {
	const token = "ghp_SYNTHETISCHERTOKEN"
	bad := map[string]string{
		"https mit Token als Benutzer": `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://` + token + `@h/a/x.git"}`,
		"https mit user:pass":          `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://u:` + token + `@h/a/x.git"}`,
		"https mit Query":              `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git?t=` + token + `"}`,
		"https mit Fragment":           `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git#` + token + `"}`,
		"https_url mit ssh-Schema":     `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "ssh://git@h/a/x.git"}`,
		"http mit Zugangsdaten":        `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "http://u:` + token + `@h/a/x.git"}`,
		"http mit Query":               `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "http://h/a/x.git?t=` + token + `"}`,
		"ssh mit Passwort":             `{provider: gh, path: a/x, dir: x, ssh_url: "ssh://git:` + token + `@h/a/x.git", https_url: "https://h/a/x.git"}`,
		"ssh mit Query":                `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git?t=` + token + `", https_url: "https://h/a/x.git"}`,
		"ssh Helper-Syntax":            `{provider: gh, path: a/x, dir: x, ssh_url: "ext::sh -c ` + token + `", https_url: "https://h/a/x.git"}`,
		"Optionsinjektion":             `{provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "--upload-pack=` + token + `"}`,
	}
	for name, entry := range bad {
		t.Run("laden/"+name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localFile(work), "repos:\n  - "+entry+"\n")
			got, err := LoadRepos(work)
			if err == nil || got != nil {
				t.Fatalf("Fehler erwartet, bekam %v, %v", got, err)
			}
			if strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "keine brauchbare Klon-URL") {
				t.Errorf("Meldung = %v", err)
			}
		})
	}
	for name, r := range map[string]Repo{
		"https mit Token":  {Provider: "gh", Path: "a/x", Dir: "x", SSHURL: "git@h:a/x.git", HTTPSURL: "https://" + token + "@h/a/x.git"},
		"https mit Query":  {Provider: "gh", Path: "a/x", Dir: "x", SSHURL: "git@h:a/x.git", HTTPSURL: "https://h/a/x.git?t=" + token},
		"ssh mit Passwort": {Provider: "gh", Path: "a/x", Dir: "x", SSHURL: "ssh://git:" + token + "@h/a/x.git", HTTPSURL: "https://h/a/x.git"},
	} {
		t.Run("speichern/"+name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localFile(work), "providers: []\n")
			err := SaveRepos(work, []Repo{r})
			if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "keine brauchbare Klon-URL") {
				t.Fatalf("Meldung = %v", err)
			}
			if out, _ := os.ReadFile(localFile(work)); string(out) != "providers: []\n" {
				t.Errorf("Datei verändert:\n%s", out)
			}
		})
	}
	// Gültige Formen.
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
	// Σ, σ und ς sind bei Case-Folding gleich; ebenso ä/Ä.
	pairs := [][2]string{{"Σ", "σ"}, {"σ", "ς"}, {"ΟΔΟΣ", "οδος"}, {"Ärger", "ärger"}, {"Foo", "FOO"}}
	// Verschiedene Buchstaben (türkisches ı) sind keine Duplikate.
	distinct := [][2]string{{"I", "ı"}, {"i", "ı"}, {"foo", "foo2"}}
	for _, p := range pairs {
		a := Repo{Provider: "gh", Path: "a/1", Dir: p[0], SSHURL: "git@h:a/1.git", HTTPSURL: "https://h/a/1.git"}
		b := Repo{Provider: "gh", Path: "a/2", Dir: p[1], SSHURL: "git@h:a/2.git", HTTPSURL: "https://h/a/2.git"}

		work := t.TempDir()
		if err := SaveRepos(work, []Repo{a, b}); err == nil || !strings.Contains(err.Error(), "dir doppelt vergeben") {
			t.Errorf("speichern %q/%q: unerwartet: %v", p[0], p[1], err)
		}
		writeFile(t, localFile(work), "repos:\n  - {provider: gh, path: a/1, dir: "+yamlQuote(p[0])+", "+okURLs+"}\n  - {provider: gh, path: a/2, dir: "+yamlQuote(p[1])+", "+okURLs+"}\n")
		if _, err := LoadRepos(work); err == nil || !strings.Contains(err.Error(), "repos #2: dir doppelt vergeben (wie repos #1)") {
			t.Errorf("laden %q/%q: unerwartet: %v", p[0], p[1], err)
		}
	}
	for _, p := range distinct {
		a := Repo{Provider: "gh", Path: "a/1", Dir: p[0], SSHURL: "git@h:a/1.git", HTTPSURL: "https://h/a/1.git"}
		b := Repo{Provider: "gh", Path: "a/2", Dir: p[1], SSHURL: "git@h:a/2.git", HTTPSURL: "https://h/a/2.git"}
		work := t.TempDir()
		if err := SaveRepos(work, []Repo{a, b}); err != nil {
			t.Errorf("speichern %q/%q: %v", p[0], p[1], err)
			continue
		}
		if got, err := LoadRepos(work); err != nil || len(got) != 2 {
			t.Errorf("laden %q/%q: %v, %v", p[0], p[1], got, err)
		}
	}
}

// https_url darf http sein (selbst gehosteter GitLab); der Klon verlangt https.
func TestReposAllowHTTPAlternative(t *testing.T) {
	work := t.TempDir()
	r := []Repo{{Provider: "gl-ssh", Path: "g/x", Dir: "x", SSHURL: "git@intern:g/x.git", HTTPSURL: "http://intern/g/x.git"}}
	if err := SaveRepos(work, r); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadRepos(work); err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("LoadRepos = %v, %v", got, err)
	}
	if CheckHTTPSURL("http://intern/g/x.git") == "" {
		t.Error("CheckHTTPSURL muss http weiter ablehnen")
	}
	if CheckHTTPURL("ftp://intern/g/x.git") == "" || CheckHTTPURL("http://u:p@intern/x") == "" {
		t.Error("CheckHTTPURL: ftp bzw. Zugangsdaten müssen abgelehnt werden")
	}
}

func TestDuplicateReposKeyIsAnError(t *testing.T) {
	work := t.TempDir()
	body := "repos: []\nproviders: []\nrepos: []\n"
	writeFile(t, localFile(work), body)
	if _, err := LoadRepos(work); err == nil || !strings.Contains(err.Error(), "Zeile 3: Feld repos mehrfach angegeben") {
		t.Errorf("LoadRepos: unerwartet: %v", err)
	}
	if err := SaveRepos(work, sampleRepos); err == nil || !strings.Contains(err.Error(), "Feld repos mehrfach angegeben") {
		t.Errorf("SaveRepos: unerwartet: %v", err)
	}
	if out, _ := os.ReadFile(localFile(work)); string(out) != body {
		t.Errorf("Datei verändert:\n%s", out)
	}
}

// Ein Anker im ersetzten Abschnitt, auf den anderswo verwiesen wird, würde die
// Datei kaputt machen: Das Original muss unangetastet bleiben.
func TestSaveReposDoesNotWriteInvalidResult(t *testing.T) {
	work := t.TempDir()
	body := `repos: &liste
  - {provider: gh, path: a/x, dir: x, ssh_url: "git@h:a/x.git", https_url: "https://h/a/x.git"}
kopie: *liste
`
	path := localFile(work)
	writeFile(t, path, body)
	if got, err := LoadRepos(work); err != nil || len(got) != 1 {
		t.Fatalf("Ausgangsdatei sollte lesbar sein: %v, %v", got, err)
	}
	err := SaveRepos(work, sampleRepos)
	if err == nil || !strings.Contains(err.Error(), "nicht geschrieben") {
		t.Fatalf("unerwartet: %v", err)
	}
	if out, _ := os.ReadFile(path); string(out) != body {
		t.Errorf("Original verändert:\n%s", out)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporäre Datei übrig: %v", entries)
	}
}
