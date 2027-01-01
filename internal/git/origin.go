package git

import (
	"context"
	"errors"
	"strings"
)

// OriginURL returns the URL of the remote `origin` from the config of the repo
// in dir (without network access). If the repo has no origin, the error is an
// *ExitError with exit code 1.
func (r *Runner) OriginURL(ctx context.Context, dir string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "config", Args: []string{"--local", "--get", "remote.origin.url"}})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// EffectiveRemoteURL returns the URL git actually uses for remote (a name or a
// URL) in dir, that is, after `url.<new>.insteadOf` (without network access).
func (r *Runner) EffectiveRemoteURL(ctx context.Context, dir, remote string) (string, error) {
	// `ls-remote --get-url` does not contact a remote. TransportHTTPS only
	// avoids securing ssh, which would otherwise happen before every
	// `ls-remote` and can fail.
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "ls-remote", Args: []string{"--get-url", "--", remote}, Transport: TransportHTTPS})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// PullRemote returns the remote that `git pull` contacts in dir: that of the
// current branch, otherwise `origin`.
func (r *Runner) PullRemote(ctx context.Context, dir string) (string, error) {
	branch, err := r.CurrentBranch(ctx, dir)
	if errors.Is(err, ErrDetachedHEAD) {
		return "origin", nil
	}
	if err != nil {
		return "", err
	}
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "config", Args: []string{"--get", "branch." + branch + ".remote"}})
	var ee *ExitError
	if errors.As(err, &ee) && ee.ExitCode == 1 {
		return "origin", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}
