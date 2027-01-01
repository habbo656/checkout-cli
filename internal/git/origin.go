package git

import (
	"context"
	"errors"
	"strings"
)

// OriginURL liefert die URL des Remotes `origin` aus der Config des Repos in
// dir (ohne Netzwerkzugriff). Hat das Repo kein origin, ist der Fehler ein
// *ExitError mit Exit-Code 1.
func (r *Runner) OriginURL(ctx context.Context, dir string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "config", Args: []string{"--local", "--get", "remote.origin.url"}})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// EffectiveRemoteURL liefert die URL, die git für remote (Name oder URL) in dir
// tatsächlich benutzt, also nach `url.<neu>.insteadOf` (ohne Netzwerkzugriff).
func (r *Runner) EffectiveRemoteURL(ctx context.Context, dir, remote string) (string, error) {
	// `ls-remote --get-url` spricht kein Remote an. TransportHTTPS vermeidet nur
	// die SSH-Absicherung, die sonst vor jedem `ls-remote` liefe und scheitern kann.
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "ls-remote", Args: []string{"--get-url", "--", remote}, Transport: TransportHTTPS})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// PullRemote liefert das Remote, das `git pull` in dir anspricht: das des
// aktuellen Branches, sonst `origin`.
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
