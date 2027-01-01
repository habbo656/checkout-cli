package git

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrDetachedHEAD meldet, dass das Repo auf keinem Branch steht.
var ErrDetachedHEAD = errors.New("no branch checked out (detached HEAD)")

// ErrNoDefaultBranch meldet, dass `origin/HEAD` fehlt (kein origin oder noch
// nie gefetcht bzw. geklont). Ein Fetch (mit `remote set-head --auto`) legt
// die Referenz an.
var ErrNoDefaultBranch = errors.New("default branch unknown (origin/HEAD is missing)")

// ErrConflict meldet einen Konflikt bei `pull --rebase` oder `stash pop`. Der
// Konfliktzustand bleibt im Repo bestehen; der Fehler umhüllt zusätzlich den
// *ExitError von git (soweit git fehlschlug), dessen Details den git-Text
// liefern.
var ErrConflict = errors.New("conflict")

// ErrStashMissing meldet, dass der gesuchte Stash nicht (mehr) existiert.
var ErrStashMissing = errors.New("the stash created by this tool no longer exists")

// CurrentBranch liefert den Namen des ausgecheckten Branches in dir. Steht das
// Repo auf keinem Branch, ist der Fehler ErrDetachedHEAD.
func (r *Runner) CurrentBranch(ctx context.Context, dir string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "symbolic-ref", Args: []string{"--quiet", "HEAD"}})
	var ee *ExitError
	if errors.As(err, &ee) && ee.ExitCode == 1 {
		return "", ErrDetachedHEAD
	}
	if err != nil {
		return "", err
	}
	// Ohne --short: Bei einem gleichnamigen Tag käme sonst "heads/<name>".
	return strings.TrimPrefix(strings.TrimSpace(res.Stdout), "refs/heads/"), nil
}

// Head liefert den Commit (SHA), auf den HEAD in dir zeigt. Hat das Repo noch
// keinen Commit (leeres Repo), ist das Ergebnis "" ohne Fehler.
func (r *Runner) Head(ctx context.Context, dir string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "rev-parse", Args: []string{"--verify", "--quiet", "HEAD"}})
	var ee *ExitError
	if errors.As(err, &ee) && ee.ExitCode == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// DefaultBranch liefert den Default-Branch aus der lokalen Referenz
// `origin/HEAD` (ohne Netzwerkzugriff), z. B. "main". Fehlt die Referenz oder
// zeigt sie nicht auf einen Branch von origin, ist der Fehler
// ErrNoDefaultBranch.
func (r *Runner) DefaultBranch(ctx context.Context, dir string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "symbolic-ref", Args: []string{"--quiet", "refs/remotes/origin/HEAD"}})
	var ee *ExitError
	if errors.As(err, &ee) && ee.ExitCode == 1 {
		return "", ErrNoDefaultBranch
	}
	if err != nil {
		return "", err
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(res.Stdout), "refs/remotes/origin/")
	if !ok || branch == "" {
		return "", ErrNoDefaultBranch
	}
	return branch, nil
}

// HasChanges meldet, ob dir uncommittete Änderungen an versionierten Dateien
// hat (staged oder unstaged, auch Konflikte). Unversionierte Dateien zählen
// nicht: `stash` und `--autostash` fassen sie ohnehin nicht an.
func (r *Runner) HasChanges(ctx context.Context, dir string) (bool, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "status", Args: []string{"--porcelain", "--untracked-files=no"}})
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(res.Stdout) != "", nil
}

// Fetch holt immer das Remote `origin`, auch wenn der aktuelle Branch einem
// anderen Remote folgt, und frischt danach mit `remote set-head
// origin --auto` die Referenz `origin/HEAD` (Default-Branch) auf. tr und cred
// wie bei Clone: Bei TransportHTTPS geht der Token nur für diesen Aufruf an
// den Host des Providers und wird nicht gespeichert.
func (r *Runner) Fetch(ctx context.Context, dir string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	for _, args := range [][]string{{"fetch", "origin"}, {"remote", "set-head", "origin", "--auto"}} {
		c := Command{Dir: dir, GlobalArgs: global, Subcommand: args[0], Args: args[1:], Transport: tr, Env: env}
		if _, err := r.Run(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

// Checkout wechselt in dir auf den Branch branch. Gibt es ihn lokal nicht, aber
// als einziger `origin/<branch>`, legt git ihn an.
func (r *Runner) Checkout(ctx context.Context, dir, branch string) error {
	_, err := r.Run(ctx, Command{Dir: dir, Subcommand: "checkout", Args: []string{branch, "--"}})
	return err
}

// Stash legt die uncommitteten Änderungen in dir in einen Stash und liefert
// dessen Commit (SHA) für StashPop. Legt git nichts an, ist das Ergebnis "" ohne
// Fehler. Das kommt auch vor, wenn HasChanges Änderungen meldet: Änderungen in
// Submodulen fasst `git stash` nicht an, endet aber erfolgreich.
func (r *Runner) Stash(ctx context.Context, dir string) (string, error) {
	before, err := r.topStash(ctx, dir)
	if err != nil {
		return "", err
	}
	if _, err := r.Run(ctx, Command{Dir: dir, Subcommand: "stash"}); err != nil {
		return "", err
	}
	after, err := r.topStash(ctx, dir)
	if err != nil {
		return "", err
	}
	if after == before {
		return "", nil
	}
	return after, nil
}

// topStash liefert den Commit des obersten Stashes, "" ohne Stash.
func (r *Runner) topStash(ctx context.Context, dir string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "rev-parse", Args: []string{"--verify", "--quiet", "refs/stash"}})
	var ee *ExitError
	if errors.As(err, &ee) && ee.ExitCode == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// StashPop holt den Stash mit dem Commit stash (siehe Stash) zurück, auch wenn
// inzwischen andere Stashes darüber liegen. Gibt es ihn nicht mehr, ist der
// Fehler ErrStashMissing und kein anderer Stash wird angefasst. Bei einem
// Konflikt ist der Fehler ErrConflict (der Stash bleibt dann erhalten, die
// Konfliktmarkierungen im Arbeitsverzeichnis); siehe DiscardConflict.
func (r *Runner) StashPop(ctx context.Context, dir, stash string) error {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "stash", Args: []string{"list", "--format=%H"}})
	if err != nil {
		return err
	}
	idx := slices.Index(strings.Fields(res.Stdout), stash)
	if idx < 0 {
		return ErrStashMissing
	}
	_, err = r.Run(ctx, Command{Dir: dir, Subcommand: "stash", Args: []string{"pop", fmt.Sprintf("stash@{%d}", idx)}})
	return r.asConflict(ctx, dir, err)
}

// StashApply wendet den Stash-Commit stash an, auch wenn er nicht mehr in der
// Stash-Liste steht (z. B. nach StashPop). Konflikte wie bei StashPop.
func (r *Runner) StashApply(ctx context.Context, dir, stash string) error {
	_, err := r.Run(ctx, Command{Dir: dir, Subcommand: "stash", Args: []string{"apply", stash}})
	return r.asConflict(ctx, dir, err)
}

// DiscardConflict verwirft einen Konflikt nach StashPop: Das Arbeitsverzeichnis
// wird auf HEAD zurückgesetzt. Der Stash bleibt erhalten. Nur nach einem
// StashPop-Konflikt aufrufen, wenn vorher alles committet oder gestasht war.
func (r *Runner) DiscardConflict(ctx context.Context, dir string) error {
	_, err := r.Run(ctx, Command{Dir: dir, Subcommand: "reset", Args: []string{"--hard", "HEAD"}})
	return err
}

// Pull führt `pull --rebase --autostash` aus. tr und cred wie bei Fetch.
// Gibt es einen Konflikt (Rebase oder Zurückholen des Autostash), ist der
// Fehler ErrConflict und der Konfliktzustand bleibt im Repo; das Tool bricht den
// Rebase nicht ab.
func (r *Runner) Pull(ctx context.Context, dir string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	_, err = r.Run(ctx, Command{
		Dir:        dir,
		GlobalArgs: global,
		Subcommand: "pull",
		Args:       []string{"--rebase", "--autostash"},
		Transport:  tr,
		Env:        env,
	})
	return r.asConflict(ctx, dir, err)
}

// asConflict macht aus err ErrConflict, wenn dir nicht aufgelöste Dateien hat.
// Das gilt auch bei err == nil: Schlägt das Zurückholen des Autostash nach
// einem Pull fehl, endet git ohne Fehler, lässt aber Konflikte zurück.
func (r *Runner) asConflict(ctx context.Context, dir string, err error) error {
	if ctx.Err() != nil {
		return err
	}
	res, uerr := r.Run(ctx, Command{Dir: dir, Subcommand: "diff", Args: []string{"--name-only", "--diff-filter=U"}})
	if uerr != nil || strings.TrimSpace(res.Stdout) == "" {
		return err
	}
	if err == nil {
		return ErrConflict
	}
	return fmt.Errorf("%w: %w", ErrConflict, err)
}
