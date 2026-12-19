package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveOptionsExplicitSkipsLookups(t *testing.T) {
	fail := func() (string, error) { return "", errors.New("darf nicht aufgerufen werden") }
	opts, err := resolveOptions("/pfad/config.yaml", fail, fail)
	if err != nil {
		t.Fatal(err)
	}
	if opts.ExplicitPath != "/pfad/config.yaml" || opts.WorkDir != "" || opts.RootPath != "" {
		t.Fatalf("unerwartete Optionen: %+v", opts)
	}
}

func TestResolveOptionsDefault(t *testing.T) {
	opts, err := resolveOptions("",
		func() (string, error) { return "/work", nil },
		func() (string, error) { return "/root/config.yaml", nil })
	if err != nil {
		t.Fatal(err)
	}
	if opts.ExplicitPath != "" || opts.WorkDir != "/work" || opts.RootPath != "/root/config.yaml" {
		t.Fatalf("unerwartete Optionen: %+v", opts)
	}
}

func TestResolveOptionsLookupErrors(t *testing.T) {
	ok := func() (string, error) { return "x", nil }
	bad := func() (string, error) { return "", errors.New("kaputt") }
	if _, err := resolveOptions("", bad, ok); err == nil {
		t.Error("Fehler von getwd erwartet")
	}
	if _, err := resolveOptions("", ok, bad); err == nil {
		t.Error("Fehler von rootPath erwartet")
	}
}

func TestCheckConfigFlag(t *testing.T) {
	work := t.TempDir()
	local := filepath.Join(work, ".checkout-cli", "config.yaml")
	other := filepath.Join(work, "andere.yaml")
	for _, p := range []string{local, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("providers: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(work, "link.yaml")
	if err := os.Symlink(local, link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)

	for name, path := range map[string]string{
		"absolut":   local,
		"relativ":   ".checkout-cli/config.yaml",
		"mit Umweg": filepath.Join(work, "x", "..", ".checkout-cli", "config.yaml"),
		"Symlink":   link,
	} {
		if name == "mit Umweg" {
			if err := os.MkdirAll(filepath.Join(work, "x"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		err := checkConfigFlag(path, work)
		if err == nil || !strings.Contains(err.Error(), "--config darf nicht auf .checkout-cli/config.yaml zeigen; ohne --config starten") {
			t.Errorf("%s: unerwartet: %v", name, err)
		}
	}
	for name, path := range map[string]string{
		"ohne Flag":      "",
		"andere Datei":   other,
		"fehlende Datei": filepath.Join(work, "fehlt.yaml"),
	} {
		if err := checkConfigFlag(path, work); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Ohne lokale Config im Startordner gibt es nichts zu vergleichen.
	if err := checkConfigFlag(other, t.TempDir()); err != nil {
		t.Errorf("ohne lokale Config: %v", err)
	}
}
