package git

import (
	"context"
	"errors"
	"strings"
)

// ErrNotMerged reports that `git branch -d` did not delete a branch because it
// is not fully merged. The error wraps git's *ExitError, whose Details return
// the text from git.
var ErrNotMerged = errors.New("branch is not merged")

// notMergedError is ErrNotMerged with the cause from git.
type notMergedError struct{ err error }

func (e *notMergedError) Error() string        { return ErrNotMerged.Error() }
func (e *notMergedError) Unwrap() error        { return e.err }
func (e *notMergedError) Is(target error) bool { return target == ErrNotMerged }

// Branches returns the names of the local branches in dir, sorted
// alphabetically. The current branch and the default branch are included;
// protecting them is up to the caller (see CurrentBranch, DefaultBranch). A
// repo without commits has no branches (empty list).
//
// refname:short does not work here: if there is a tag with the same name, git
// returns "heads/<name>" for it.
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

// DeleteBranch deletes the local branch branch in dir with `git branch -d`
// (merged branches only). If the branch is not merged, the error is
// ErrNotMerged and the branch is kept. Other errors (e.g. the branch is checked
// out or does not exist) are git's *ExitError.
func (r *Runner) DeleteBranch(ctx context.Context, dir, branch string) error {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "branch", Args: []string{"-d", "--", branch}})
	var ee *ExitError
	if errors.As(err, &ee) && strings.Contains(res.Stderr, "not fully merged") {
		return &notMergedError{err: err}
	}
	return err
}
