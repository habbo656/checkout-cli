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
	opts, err := resolveOptions(configPath, os.Getwd, config.DefaultRootPath)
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
	return tui.Run(cfg)
}

// resolveOptions ermittelt die Config-Optionen. Mit --config (configPath)
// werden Arbeitsverzeichnis und Root-Pfad weder ermittelt noch gebraucht.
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
