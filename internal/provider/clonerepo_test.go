package provider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

// recordingGit ist ein "git", das Argumente und Umgebung des Aufrufs in eine
// Datei schreibt. `config --get core.sshCommand` meldet "nicht gesetzt".
func recordingGit(t *testing.T) (r *git.Runner, record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	script := "#!/bin/sh\n" +
		`[ "$1" = config ] && exit 1` + "\n" +
		`printf '%s\n' "$@" > '` + record + "'\n" +
		`env | grep -E '^(GIT_ALLOW_PROTOCOL|GIT_SSH_COMMAND|CHECKOUT_CLI_TOKEN)=' >> '` + record + "'\n"
	p := filepath.Join(dir, "git")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &git.Runner{Path: p}, record
}

func TestCloneRepoTransportFromProtocol(t *testing.T) {
	repo := config.Repo{
		Provider: "p", Path: "grp/foo", Dir: "foo",
		SSHURL:   "git@example.com:grp/foo.git",
		HTTPSURL: "https://example.com/grp/foo.git",
	}

	t.Run("ssh", func(t *testing.T) {
		g, record := recordingGit(t)
		p := config.Provider{Name: "p", BaseURL: "https://example.com", Protocol: "ssh"}
		if err := CloneRepo(context.Background(), g, t.TempDir(), p, repo); err != nil {
			t.Fatal(err)
		}
		got := readRecord(t, record)
		for _, want := range []string{"clone\n--\ngit@example.com:grp/foo.git\nfoo\n", "GIT_SSH_COMMAND=ssh -o BatchMode=yes"} {
			if !strings.Contains(got, want) {
				t.Errorf("%q fehlt in:\n%s", want, got)
			}
		}
		if strings.Contains(got, "GIT_ALLOW_PROTOCOL") || strings.Contains(got, "CHECKOUT_CLI_TOKEN") {
			t.Errorf("bei ssh weder https-Beschränkung noch Token erwartet:\n%s", got)
		}
	})

	t.Run("https", func(t *testing.T) {
		t.Setenv("TEST_CLONE_TOKEN", "synth")
		g, record := recordingGit(t)
		p := config.Provider{Name: "p", BaseURL: "https://example.com", TokenEnv: "TEST_CLONE_TOKEN", Protocol: "https"}
		if err := CloneRepo(context.Background(), g, t.TempDir(), p, repo); err != nil {
			t.Fatal(err)
		}
		got := readRecord(t, record)
		for _, want := range []string{
			"clone\n--\nhttps://example.com/grp/foo.git\nfoo\n",
			"credential.https://example.com.helper=",
			"GIT_ALLOW_PROTOCOL=https",
			"CHECKOUT_CLI_TOKEN=synth",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%q fehlt in:\n%s", want, got)
			}
		}
		if strings.Contains(got, "GIT_SSH_COMMAND") {
			t.Errorf("bei https keine ssh-Absicherung erwartet:\n%s", got)
		}
		if strings.Count(got, "synth") != 1 {
			t.Errorf("Token darf nur in der Umgebung stehen:\n%s", got)
		}
	})
}

func TestCloneRepoInvalidProtocolOrURL(t *testing.T) {
	g, record := recordingGit(t)
	repo := config.Repo{Provider: "p", Path: "a/b", Dir: "b", SSHURL: "git@example.com:a/b.git", HTTPSURL: "http://example.com/a/b.git"}

	for _, protocol := range []string{"ftp", "https"} { // https-Repo-URL ist hier http
		p := config.Provider{Name: "p", BaseURL: "https://example.com", Protocol: protocol}
		if err := CloneRepo(context.Background(), g, t.TempDir(), p, repo); err == nil {
			t.Errorf("Protokoll %q: Fehler erwartet", protocol)
		}
	}
	if _, err := os.Stat(record); err == nil {
		t.Error("git darf nicht gestartet werden")
	}
}

func readRecord(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
