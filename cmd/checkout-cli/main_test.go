package main

import (
	"errors"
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
