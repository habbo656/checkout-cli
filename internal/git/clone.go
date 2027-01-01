package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
)

// tokenEnv ist die Variable, über die der Credential-Helper den Token liest.
const tokenEnv = "CHECKOUT_CLI_TOKEN"

// ErrPartialClone meldet, dass der Ordner eines abgebrochenen Klons nicht
// gelöscht werden konnte.
var ErrPartialClone = errors.New("the directory of the aborted clone could not be removed; delete it before the next run")

// Credential ist der Token für https-Aufrufe eines Providers.
type Credential struct {
	// BaseURL ist die `base_url` des Providers. Der Token wird nur an
	// Anfragen an deren Schema und Host (samt Port) gegeben.
	BaseURL string
	// Token ist der Personal Access Token. Leer: kein Credential-Helper.
	Token string
}

// httpsAuth liefert die GlobalArgs und Env für den eigenen Credential-Helper
// (siehe Package-Doku). Der Helper gilt nur bei TransportHTTPS und nur für den
// Host des Providers; der Token steht weder in Argumenten noch in der Config
// des Repos.
func (c Credential) httpsAuth(tr Transport) (globalArgs, env []string, err error) {
	if tr != TransportHTTPS || c.Token == "" {
		return nil, nil, nil
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, nil, fmt.Errorf("the provider's base_url cannot be parsed")
	}
	helper := `!f() { echo username=x-access-token; echo "password=$` + tokenEnv + `"; }; f`
	return []string{"-c", "credential." + u.Scheme + "://" + u.Host + ".helper=" + helper},
		[]string{tokenEnv + "=" + c.Token}, nil
}

// Clone klont cloneURL nach <startDir>/<dir>. tr ist der Transport aus dem
// `protocol` des Providers (siehe provider.Clone). Bei TransportHTTPS wird der
// Token aus cred nur für den Klon übergeben und nicht in .git/config
// gespeichert.
//
// Wird ctx während des Klonens abgebrochen, bleibt kein halber Klon zurück:
// Was git nicht selbst aufräumt, löscht Clone (sonst ErrPartialClone). Ein
// Ordner, den es vorher schon gab, wird nie gelöscht.
func (r *Runner) Clone(ctx context.Context, startDir, dir, cloneURL string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	path := filepath.Join(startDir, dir)
	// Nur wenn der Ordner sicher fehlt, stammt er danach von diesem Klon.
	_, statErr := os.Lstat(path)
	created := errors.Is(statErr, fs.ErrNotExist)
	_, err = r.Run(ctx, Command{
		Dir:        startDir,
		GlobalArgs: global,
		Subcommand: "clone",
		Args:       []string{"--", cloneURL, dir},
		Transport:  tr,
		Env:        env,
	})
	if err != nil && ctx.Err() != nil && created {
		if rmErr := os.RemoveAll(path); rmErr != nil {
			return fmt.Errorf("%w; %w", err, ErrPartialClone)
		}
	}
	return err
}
