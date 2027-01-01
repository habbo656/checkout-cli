package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveOptionsExplicitSkipsLookups(t *testing.T) {
	fail := func() (string, error) { return "", errors.New("must not be called") }
	opts, err := resolveOptions("/path/config.yaml", fail, fail)
	if err != nil {
		t.Fatal(err)
	}
	if opts.ExplicitPath != "/path/config.yaml" || opts.WorkDir != "" || opts.RootPath != "" {
		t.Fatalf("unexpected options: %+v", opts)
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
		t.Fatalf("unexpected options: %+v", opts)
	}
}

func TestResolveOptionsLookupErrors(t *testing.T) {
	ok := func() (string, error) { return "x", nil }
	bad := func() (string, error) { return "", errors.New("broken") }
	if _, err := resolveOptions("", bad, ok); err == nil {
		t.Error("expected an error from getwd")
	}
	if _, err := resolveOptions("", ok, bad); err == nil {
		t.Error("expected an error from rootPath")
	}
}

func TestCheckConfigFlag(t *testing.T) {
	work := t.TempDir()
	local := filepath.Join(work, ".checkout-cli", "config.yaml")
	other := filepath.Join(work, "other.yaml")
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
		"absolute":      local,
		"relative":      ".checkout-cli/config.yaml",
		"with a detour": filepath.Join(work, "x", "..", ".checkout-cli", "config.yaml"),
		"symlink":       link,
	} {
		if name == "with a detour" {
			if err := os.MkdirAll(filepath.Join(work, "x"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		err := checkConfigFlag(path, work)
		if err == nil || !strings.Contains(err.Error(), "--config must not point to .checkout-cli/config.yaml; start without --config") {
			t.Errorf("%s: unexpected: %v", name, err)
		}
	}
	for name, path := range map[string]string{
		"no flag":      "",
		"other file":   other,
		"missing file": filepath.Join(work, "missing.yaml"),
	} {
		if err := checkConfigFlag(path, work); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Without a local config in the start directory there is nothing to
	// compare.
	if err := checkConfigFlag(other, t.TempDir()); err != nil {
		t.Errorf("without a local config: %v", err)
	}
}
