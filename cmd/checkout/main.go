package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"checkout-cli/internal/config"
	"checkout-cli/internal/tui"
)

// version is set by .github/release/build.sh.
var version = "dev"

func main() {
	configPath := flag.String("config", "", "path to a config file; replaces the local and root config")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("checkout", version)
		return
	}

	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	// Der Startordner gilt auch bei --config als Ordner für die Repos.
	workDir, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := checkConfigFlag(configPath, workDir); err != nil {
		return err
	}
	opts, err := resolveOptions(configPath, func() (string, error) { return workDir, nil }, config.DefaultRootPath)
	if err != nil {
		return err
	}
	cfg, err := config.Load(opts)
	if errors.Is(err, config.ErrExampleCreated) {
		fmt.Printf("No config found. Example created at %s\nPlease edit it and start again.\n", opts.RootPath)
		return nil
	}
	if err != nil {
		return fmt.Errorf("invalid config:\n%w", err)
	}
	cfg.WorkDir = workDir
	return tui.Run(cfg)
}

// resolveOptions ermittelt die Config-Optionen. Mit --config (configPath)
// werden für das Laden weder Arbeitsverzeichnis noch Root-Pfad gebraucht.
func resolveOptions(configPath string, getwd, rootPath func() (string, error)) (config.Options, error) {
	if configPath != "" {
		return config.Options{ExplicitPath: configPath}, nil
	}
	workDir, err := getwd()
	if err != nil {
		return config.Options{}, err
	}
	root, err := rootPath()
	if err != nil {
		return config.Options{}, err
	}
	return config.Options{WorkDir: workDir, RootPath: root}, nil
}

// checkConfigFlag lehnt ein --config ab, das auf die lokale Config des
// Startordners zeigt: Sie enthält die Repo-Liste und gehört nicht als
// alleinige Config angegeben (repos: ist in einer --config-Datei nicht erlaubt).
func checkConfigFlag(configPath, workDir string) error {
	if configPath == "" {
		return nil
	}
	given, err := os.Stat(configPath)
	if err != nil {
		return nil // Load meldet die nicht lesbare Datei
	}
	local, err := os.Stat(filepath.Join(workDir, config.LocalFile))
	if err == nil && os.SameFile(given, local) {
		return errors.New("--config must not point to .checkout-cli/config.yaml; start without --config")
	}
	return nil
}
