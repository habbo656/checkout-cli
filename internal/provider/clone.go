package provider

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

// Clone ist die Klon-Adresse eines Repos samt passendem git-Transport. Beides
// gehört zusammen: Der Transport gehört in git.Command.Transport, damit git bei
// https nur https zulässt und bei ssh BatchMode erzwingt.
type Clone struct {
	URL       string
	Transport git.Transport
}

// ErrInvalidCloneURL meldet eine fehlende oder unbrauchbare Klon-URL.
var ErrInvalidCloneURL = errors.New("keine brauchbare Klon-URL")

// TransportFor liefert den git-Transport zum konfigurierten `protocol`
// ("ssh" oder "https").
func TransportFor(protocol string) (git.Transport, error) {
	switch protocol {
	case "ssh":
		return git.TransportSSH, nil
	case "https":
		return git.TransportHTTPS, nil
	}
	return git.TransportUnknown, fmt.Errorf("unbekanntes Klon-Protokoll (erwartet ssh oder https)")
}

// CloneSpec wählt die Klon-URL zum konfigurierten `protocol` ("ssh" oder
// "https") und liefert sie zusammen mit dem Transport. Die URL wird geprüft:
// Sie darf nicht leer sein, nicht mit "-" beginnen (Optionsinjektion), keine
// Leer- oder Steuerzeichen und keine Zugangsdaten enthalten; https-URLs
// müssen das Schema https haben und dürfen weder Query noch Fragment enthalten, ssh-URLs `ssh://` oder die Form
// `user@host:pfad`. Fehlermeldungen geben die URL nicht aus.
func (r Repo) CloneSpec(protocol string) (Clone, error) {
	tr, err := TransportFor(protocol)
	if err != nil {
		return Clone{}, err
	}
	raw, check := r.HTTPSURL, config.CheckHTTPSURL
	if tr == git.TransportSSH {
		raw, check = r.SSHURL, config.CheckSSHURL
	}
	if reason := check(raw); reason != "" {
		return Clone{}, fmt.Errorf("%s: %w (%s, %s)", r.FullName(), ErrInvalidCloneURL, protocol, reason)
	}
	return Clone{URL: raw, Transport: tr}, nil
}

// CloneRepo klont einen Eintrag der Repo-Liste nach <startDir>/<repo.Dir>.
// Klon-URL und Transport kommen aus dem `protocol` des Providers (CloneSpec);
// bei https wird dessen Token nur für diesen Klon und nur für seinen Host
// übergeben (siehe git.Credential).
func CloneRepo(ctx context.Context, g *git.Runner, startDir string, p config.Provider, repo config.Repo) error {
	spec, err := Repo{Name: repo.Path, SSHURL: repo.SSHURL, HTTPSURL: repo.HTTPSURL}.CloneSpec(p.Protocol)
	if err != nil {
		return err
	}
	return g.Clone(ctx, startDir, repo.Dir, spec.URL, spec.Transport, git.Credential{BaseURL: p.BaseURL, Token: p.Token()})
}

// remoteAccess liefert Transport und Credential für Befehle mit Remote
// (fetch, pull) aus dem `protocol` des Providers, wie beim Klonen.
func remoteAccess(p config.Provider) (git.Transport, git.Credential, error) {
	tr, err := TransportFor(p.Protocol)
	if err != nil {
		return git.TransportUnknown, git.Credential{}, err
	}
	return tr, git.Credential{BaseURL: p.BaseURL, Token: p.Token()}, nil
}

// FetchRepo holt das Remote eines geklonten Eintrags in <startDir>/<repo.Dir>
// und frischt `origin/HEAD` auf (git.Runner.Fetch). Transport und Token kommen
// aus dem Provider wie bei CloneRepo; der Token wird nicht gespeichert.
func FetchRepo(ctx context.Context, g *git.Runner, startDir string, p config.Provider, repo config.Repo) error {
	tr, cred, err := remoteAccess(p)
	if err != nil {
		return err
	}
	return g.Fetch(ctx, filepath.Join(startDir, repo.Dir), tr, cred)
}

// PullRepo führt in <startDir>/<repo.Dir> `pull --rebase --autostash` aus
// (git.Runner.Pull). Transport und Token wie bei FetchRepo.
func PullRepo(ctx context.Context, g *git.Runner, startDir string, p config.Provider, repo config.Repo) error {
	tr, cred, err := remoteAccess(p)
	if err != nil {
		return err
	}
	return g.Pull(ctx, filepath.Join(startDir, repo.Dir), tr, cred)
}
