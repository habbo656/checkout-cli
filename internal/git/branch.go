package git

import (
	"context"
	"errors"
	"strings"
)

// ErrNotMerged reports that a branch was not deleted because its work is not in
// the default branch on the remote.
var ErrNotMerged = errors.New("branch is not merged")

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

// DeleteBranch deletes the local branch branch in dir if it is merged: its work
// is in `origin/<default branch>`, also through a squash or rebase merge (see
// isMerged). What counts is the local state of the remote branches, without
// network access; the branch's upstream plays no role. If the branch is not
// merged, the error is ErrNotMerged. With any error the branch is kept, e.g. if
// the check fails (ErrNoDefaultBranch, *ExitError), or if the branch is checked
// out or does not exist (*ExitError).
func (r *Runner) DeleteBranch(ctx context.Context, dir, branch string) error {
	tip, err := r.refCommit(ctx, dir, "refs/heads/"+branch)
	if err != nil {
		return err
	}
	// git's own check compares with the upstream or HEAD, so it must not decide.
	// Only for a missing branch, -d is left to report the error.
	option := "-d"
	if tip != "" {
		def, err := r.defaultBranchCommit(ctx, dir)
		if err != nil {
			return err
		}
		merged, err := r.isMerged(ctx, dir, tip, def)
		if err != nil {
			return err
		}
		if !merged {
			return ErrNotMerged
		}
		option = "-D"
	}
	_, err = r.Run(ctx, Command{Dir: dir, Subcommand: "branch", Args: []string{option, "--", branch}})
	return err
}
