package git

import (
	"context"
	"fmt"
	"net/url"
)

// tokenEnv ist die Variable, über die der Credential-Helper den Token liest.
const tokenEnv = "CHECKOUT_CLI_TOKEN"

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
		return nil, nil, fmt.Errorf("base_url des Providers ist nicht auswertbar")
	}
	helper := `!f() { echo username=x-access-token; echo "password=$` + tokenEnv + `"; }; f`
	return []string{"-c", "credential." + u.Scheme + "://" + u.Host + ".helper=" + helper},
		[]string{tokenEnv + "=" + c.Token}, nil
}

// Clone klont cloneURL nach <startDir>/<dir>. tr ist der Transport aus dem
// `protocol` des Providers (siehe provider.Clone). Bei TransportHTTPS wird der
// Token aus cred nur für den Klon übergeben und nicht in .git/config
// gespeichert.
func (r *Runner) Clone(ctx context.Context, startDir, dir, cloneURL string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	_, err = r.Run(ctx, Command{
		Dir:        startDir,
		GlobalArgs: global,
		Subcommand: "clone",
		Args:       []string{"--", cloneURL, dir},
		Transport:  tr,
		Env:        env,
	})
	return err
}
