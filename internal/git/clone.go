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

// tokenEnv is the variable the credential helper reads the token from.
const tokenEnv = "CHECKOUT_CLI_TOKEN"

// ErrPartialClone reports that the directory of an aborted clone could not be
// deleted.
var ErrPartialClone = errors.New("the directory of the aborted clone could not be removed; delete it before the next run")

// Credential is the token for a provider's https calls.
type Credential struct {
	// BaseURL is the provider's `base_url`. The token is only given to requests
	// to its scheme and host (including the port).
	BaseURL string
	// Token is the personal access token. Empty: no credential helper.
	Token string
}

// httpsAuth returns the GlobalArgs and Env for our own credential helper (see
// the package documentation). The helper applies only for TransportHTTPS and
// only to the provider's host; the token is neither in the arguments nor in the
// repo's config.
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

// Clone clones cloneURL to <startDir>/<dir>. tr is the transport from the
// provider's `protocol` (see provider.CloneRepo). For TransportHTTPS, the token
// from cred is passed on for the clone only and not stored in .git/config.
//
// If ctx is cancelled while cloning, no partial clone is left behind: Clone
// deletes whatever git does not clean up itself (otherwise ErrPartialClone). A
// directory that existed before is never deleted.
func (r *Runner) Clone(ctx context.Context, startDir, dir, cloneURL string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	path := filepath.Join(startDir, dir)
	// Only if the directory is certain not to exist does it come from this
	// clone afterwards.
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
