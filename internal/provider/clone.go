package provider

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"checkout-cli/internal/config"
	"checkout-cli/internal/git"
)

// Clone is the clone address of a repo together with the matching git
// transport. The two belong together: the transport goes into
// git.Command.Transport, so that git allows only https for https and enforces
// BatchMode for ssh.
type Clone struct {
	URL       string
	Transport git.Transport
}

// ErrInvalidCloneURL reports a missing or unusable clone URL.
var ErrInvalidCloneURL = errors.New("not a usable clone URL")

// TransportFor returns the git transport for the configured `protocol` ("ssh"
// or "https").
func TransportFor(protocol string) (git.Transport, error) {
	switch protocol {
	case "ssh":
		return git.TransportSSH, nil
	case "https":
		return git.TransportHTTPS, nil
	}
	return git.TransportUnknown, fmt.Errorf("unknown clone protocol (expected ssh or https)")
}

// CloneSpec picks the clone URL for the configured `protocol` ("ssh" or
// "https") and returns it together with the transport. The URL is checked: it
// must not be empty, must not start with "-" (option injection), and must not
// contain whitespace, control characters or credentials; https URLs must have
// the scheme https and contain neither a query nor a fragment, ssh URLs must
// have `ssh://` or the form `user@host:path`. Error messages do not print the
// URL.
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

// CloneRepo clones an entry of the repo list to <startDir>/<repo.Dir>. Clone
// URL and transport come from the provider's `protocol` (CloneSpec); for https,
// the provider's token is passed on for this clone only and for its host only
// (see git.Credential).
func CloneRepo(ctx context.Context, g *git.Runner, startDir string, p config.Provider, repo config.Repo) error {
	spec, err := Repo{Name: repo.Path, SSHURL: repo.SSHURL, HTTPSURL: repo.HTTPSURL}.CloneSpec(p.Protocol)
	if err != nil {
		return err
	}
	return g.Clone(ctx, startDir, repo.Dir, spec.URL, spec.Transport, git.Credential{BaseURL: p.BaseURL, Token: p.Token()})
}

// remoteAccess returns transport and credential for commands with a remote
// (fetch, pull) in the clone dir. The transport matches the URL git uses for
// remote, because the clone may have been made with another `protocol`. If that
// URL is neither https nor ssh (e.g. http), the provider's `protocol` applies.
func remoteAccess(ctx context.Context, g *git.Runner, dir, remote string, p config.Provider) (git.Transport, git.Credential, error) {
	tr, err := TransportFor(p.Protocol)
	if err != nil {
		return git.TransportUnknown, git.Credential{}, err
	}
	url, err := g.EffectiveRemoteURL(ctx, dir, remote)
	if err != nil {
		return git.TransportUnknown, git.Credential{}, err
	}
	switch {
	case strings.HasPrefix(url, "https://"):
		tr = git.TransportHTTPS
	case config.CheckSSHURL(url) == "":
		tr = git.TransportSSH
	}
	return tr, git.Credential{BaseURL: p.BaseURL, Token: p.Token()}, nil
}

// FetchRepo fetches the remote of a cloned entry in <startDir>/<repo.Dir> and
// refreshes `origin/HEAD` (git.Runner.Fetch). The transport comes from the
// existing `origin` (which stays unchanged), not from the provider's
// `protocol`. Git gets the token only for https and only for the provider's
// host; it is not stored. For an empty remote the error is git.ErrEmptyRemote.
func FetchRepo(ctx context.Context, g *git.Runner, startDir string, p config.Provider, repo config.Repo) error {
	dir := filepath.Join(startDir, repo.Dir)
	tr, cred, err := remoteAccess(ctx, g, dir, "origin", p)
	if err != nil {
		return err
	}
	return g.Fetch(ctx, dir, tr, cred)
}

// PullRepo runs `pull --rebase --autostash` in <startDir>/<repo.Dir>
// (git.Runner.Pull). Transport and token as for FetchRepo, but matching the
// remote of the current branch, because that is what git contacts for a pull.
// Without anything to pull, the error is git.ErrNoUpstream or
// git.ErrUpstreamGone.
func PullRepo(ctx context.Context, g *git.Runner, startDir string, p config.Provider, repo config.Repo) error {
	dir := filepath.Join(startDir, repo.Dir)
	remote, err := g.PullRemote(ctx, dir)
	if err != nil {
		return err
	}
	tr, cred, err := remoteAccess(ctx, g, dir, remote, p)
	if err != nil {
		return err
	}
	return g.Pull(ctx, dir, tr, cred)
}
