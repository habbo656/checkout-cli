package git

import (
	"context"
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

// EffectiveOriginURL liefert die URL, die git für `origin` in dir tatsächlich
// benutzt, also nach `url.<neu>.insteadOf` (ohne Netzwerkzugriff).
func (r *Runner) EffectiveOriginURL(ctx context.Context, dir string) (string, error) {
	// `remote get-url` spricht kein Remote an. TransportHTTPS vermeidet nur
	// die SSH-Absicherung, die sonst vor jedem `remote` liefe und scheitern kann.
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "remote", Args: []string{"get-url", "origin"}, Transport: TransportHTTPS})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}
