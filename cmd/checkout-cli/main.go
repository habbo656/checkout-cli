package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"checkout-cli/internal/config"
	"checkout-cli/internal/tui"
)

func main() {
	configPath := flag.String("config", "", "Pfad zu einer Config-Datei; ersetzt lokale und Root-Config")
	flag.Parse()

	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	// Der Startordner gilt auch bei --config als Ordner für die Repos.
	workDir, err := os.Getwd()
	if err != nil {
		return err
	}
	opts, err := resolveOptions(configPath, func() (string, error) { return workDir, nil }, config.DefaultRootPath)
	if err != nil {
		return err
	}
	cfg, err := config.Load(opts)
	if errors.Is(err, config.ErrExampleCreated) {
		fmt.Printf("Keine Config gefunden. Beispiel angelegt unter %s\nBitte anpassen und erneut starten.\n", opts.RootPath)
		return nil
	}
	if err != nil {
		return fmt.Errorf("Config ungültig:\n%w", err)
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
