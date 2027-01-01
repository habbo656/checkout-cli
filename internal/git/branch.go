package git

import (
	"context"
	"errors"
	"strings"
)

// ErrNotMerged meldet, dass `git branch -d` einen Branch nicht löschte, weil er
// nicht vollständig gemergt ist. Der Fehler umhüllt den *ExitError von git,
// dessen Details den git-Text liefern.
var ErrNotMerged = errors.New("branch is not merged")

// notMergedError ist ErrNotMerged mit der Ursache von git.
type notMergedError struct{ err error }

func (e *notMergedError) Error() string        { return ErrNotMerged.Error() }
func (e *notMergedError) Unwrap() error        { return e.err }
func (e *notMergedError) Is(target error) bool { return target == ErrNotMerged }

// Branches liefert die Namen der lokalen Branches in dir, alphabetisch
// sortiert. Der aktuelle Branch und der Default-Branch sind enthalten; deren
// Schutz ist Sache des Aufrufers (siehe CurrentBranch, DefaultBranch). Ein
// Repo ohne Commits hat keine Branches (leere Liste).
//
// refname:short taugt hier nicht: Gibt es ein gleichnamiges Tag, liefert git
// damit "heads/<name>".
func (r *Runner) Branches(ctx context.Context, dir string) ([]string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "for-each-ref", Args: []string{"--format=%(refname:lstrip=2)", "refs/heads"}})
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, line := range strings.Split(res.Stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			branches = append(branches, line)
		}
	}
	return branches, nil
}

// DeleteBranch löscht den lokalen Branch branch in dir mit `git branch -d`
// (nur gemergte Branches). Ist der Branch nicht gemergt, ist der Fehler
// ErrNotMerged und der Branch bleibt bestehen. Andere Fehler (z. B. der Branch
// ist ausgecheckt oder existiert nicht) sind der *ExitError von git.
func (r *Runner) DeleteBranch(ctx context.Context, dir, branch string) error {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "branch", Args: []string{"-d", "--", branch}})
	var ee *ExitError
	if errors.As(err, &ee) && strings.Contains(res.Stderr, "not fully merged") {
		return &notMergedError{err: err}
	}
	return err
}
