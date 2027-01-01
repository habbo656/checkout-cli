package git

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// UnpushedBranch is a local branch with commits that are nowhere in the remote.
type UnpushedBranch struct {
	// Name is the branch name, e.g. "feature/x".
	Name string
	// NoUpstream is true if the branch has no upstream (or the upstream was
	// deleted in the remote). Ahead is then the number of commits that are not
	// contained in any remote branch.
	NoUpstream bool
	// Ahead is the number of commits ahead of the upstream or (with NoUpstream)
	// of all remote branches. Always > 0.
	Ahead int
}

// Unsecured is the unsecured work of a repo: it is lost if the directory is
// deleted. Stashes do not count.
type Unsecured struct {
	// Changes is true if there are uncommitted changes, including untracked
	// files.
	Changes bool
	// Branches are the local branches with unpushed commits that are not merged,
	// sorted by name.
	Branches []UnpushedBranch
	// Detached is, for a detached HEAD, the number of commits that are in no
	// local branch and in no remote branch.
	Detached int
}

// Any reports whether there is any unsecured work.
func (u Unsecured) Any() bool { return u.Changes || len(u.Branches) > 0 || u.Detached > 0 }

var aheadRe = regexp.MustCompile(`ahead (\d+)`)

// UnsecuredWork determines the unsecured work in dir, without network access
// (the local state of the remote branches is what counts).
//
// A branch counts as unsecured if it has commits ahead of its upstream or if,
// without an upstream (or with a deleted one), it contains commits that are in
// no remote branch. A branch without an upstream whose commits are all in the
// remote already is not unsecured. Neither is a merged branch (see isMerged); if
// the default branch is unknown, this check is left out.
func (r *Runner) UnsecuredWork(ctx context.Context, dir string) (Unsecured, error) {
	var u Unsecured

	// Both options explicitly: the user's config (status.showUntrackedFiles,
	// *.ignoreSubmodules) must not hide anything.
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "status", Args: []string{"--porcelain", "--untracked-files=normal", "--ignore-submodules=none"}})
	if err != nil {
		return Unsecured{}, err
	}
	u.Changes = strings.TrimSpace(res.Stdout) != ""

	res, err = r.Run(ctx, Command{Dir: dir, Subcommand: "for-each-ref", Args: []string{
		"--format=%(refname:lstrip=2)%09%(upstream)%09%(upstream:track,nobracket)", "refs/heads",
	}})
	if err != nil {
		return Unsecured{}, err
	}
	def, err := r.defaultBranchCommit(ctx, dir)
	if err != nil && !errors.Is(err, ErrNoDefaultBranch) {
		return Unsecured{}, err
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, rest, _ := strings.Cut(line, "\t")
		upstream, track, _ := strings.Cut(rest, "\t")

		b := UnpushedBranch{Name: name}
		if upstream != "" && track != "gone" {
			if m := aheadRe.FindStringSubmatch(track); m != nil {
				b.Ahead, _ = strconv.Atoi(m[1])
			}
		} else {
			b.NoUpstream = true
			b.Ahead, err = r.countCommits(ctx, dir, "refs/heads/"+name, "--not", "--remotes")
			if err != nil {
				return Unsecured{}, err
			}
		}
		if b.Ahead == 0 {
			continue
		}
		if def != "" {
			tip, err := r.refCommit(ctx, dir, "refs/heads/"+name)
			if err != nil {
				return Unsecured{}, err
			}
			merged, err := r.isMerged(ctx, dir, tip, def)
			if err != nil {
				return Unsecured{}, err
			}
			if merged {
				continue
			}
		}
		u.Branches = append(u.Branches, b)
	}

	// On a branch the result is always 0. Without a commit (empty repo, aborted
	// clone) there is nothing to count.
	head, err := r.Head(ctx, dir)
	if err != nil {
		return Unsecured{}, err
	}
	if head != "" {
		u.Detached, err = r.countCommits(ctx, dir, head, "--not", "--branches", "--remotes")
		if err != nil {
			return Unsecured{}, err
		}
	}
	return u, nil
}

// countCommits counts the commits that `git rev-list revs...` selects.
func (r *Runner) countCommits(ctx context.Context, dir string, revs ...string) (int, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "rev-list", Args: append([]string{"--count"}, revs...)})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(res.Stdout))
}
