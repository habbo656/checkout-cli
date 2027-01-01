package git

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrDetachedHEAD reports that the repo is not on any branch.
var ErrDetachedHEAD = errors.New("no branch checked out (detached HEAD)")

// ErrNoDefaultBranch reports that `origin/HEAD` is missing (no origin, or never
// fetched or cloned). A fetch (with `remote set-head --auto`) creates the
// reference.
var ErrNoDefaultBranch = errors.New("default branch unknown (origin/HEAD is missing)")

// ErrEmptyRemote reports that origin has no branches (empty repo): there is no
// default branch and nothing to pull.
var ErrEmptyRemote = errors.New("the remote has no branches")

// ErrConflict reports a conflict during `pull --rebase` or `stash pop`. The
// conflict state stays in the repo; the error also wraps git's *ExitError (if
// git failed), whose Details return the text from git.
var ErrConflict = errors.New("conflict")

// ErrStashMissing reports that the requested stash does not exist (any more).
var ErrStashMissing = errors.New("the stash created by this tool no longer exists")

// CurrentBranch returns the name of the branch checked out in dir. If the repo
// is not on any branch, the error is ErrDetachedHEAD.
func (r *Runner) CurrentBranch(ctx context.Context, dir string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "symbolic-ref", Args: []string{"--quiet", "HEAD"}})
	var ee *ExitError
	if errors.As(err, &ee) && ee.ExitCode == 1 {
		return "", ErrDetachedHEAD
	}
	if err != nil {
		return "", err
	}
	// Without --short: with a tag of the same name it would return
	// "heads/<name>".
	return strings.TrimPrefix(strings.TrimSpace(res.Stdout), "refs/heads/"), nil
}

// Head returns the commit (SHA) that HEAD points to in dir. If the repo has no
// commit yet (empty repo), the result is "" without an error.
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

// DefaultBranch returns the default branch from the local reference
// `origin/HEAD` (without network access), e.g. "main". If the reference is
// missing or does not point to a branch of origin, the error is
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

// HasChanges reports whether dir has local changes: uncommitted changes to
// tracked files (staged or unstaged, including conflicts). Untracked files do
// not count: `stash` and `--autostash` do not touch them anyway.
func (r *Runner) HasChanges(ctx context.Context, dir string) (bool, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "status", Args: []string{"--porcelain", "--untracked-files=no"}})
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(res.Stdout) != "", nil
}

// Fetch always fetches the remote `origin`, even if the current branch follows
// another remote, and then refreshes the reference `origin/HEAD` (default
// branch) with `remote set-head origin --auto`. tr and cred as for Clone: with
// TransportHTTPS the token goes to the provider's host for this call only and
// is not stored. If origin has no branches, the error is ErrEmptyRemote.
func (r *Runner) Fetch(ctx context.Context, dir string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	run := func(sub string, args ...string) (Result, error) {
		return r.Run(ctx, Command{Dir: dir, GlobalArgs: global, Subcommand: sub, Args: args, Transport: tr, Env: env})
	}
	if _, err := run("fetch", "origin"); err != nil {
		return err
	}
	_, err = run("remote", "set-head", "origin", "--auto")
	if err == nil {
		return nil
	}
	// The text from git cannot be used to tell the cases apart: it is the same
	// when HEAD in the remote points to a missing branch.
	if res, lsErr := run("ls-remote", "--heads", "origin"); lsErr == nil && strings.TrimSpace(res.Stdout) == "" {
		return ErrEmptyRemote
	}
	return err
}

// CheckoutFirstBranch moves a clone that is still empty (no commit, no local
// branch) to the default branch if the current branch does not exist at origin.
// This happens when the first commit of the remote lands on a branch other than
// the one git assumed when cloning; a pull would then fail. Otherwise, and with
// staged changes, nothing happens. If the switch would overwrite existing
// files, including ignored ones, that is an error and the clone stays
// unchanged.
// Call it after a fetch.
func (r *Runner) CheckoutFirstBranch(ctx context.Context, dir string) error {
	if head, err := r.Head(ctx, dir); err != nil || head != "" {
		return err
	}
	if branches, err := r.Branches(ctx, dir); err != nil || len(branches) > 0 {
		return err
	}
	if changes, err := r.HasChanges(ctx, dir); err != nil || changes {
		return err
	}
	cur, err := r.CurrentBranch(ctx, dir)
	if err != nil {
		return err
	}
	_, err = r.Run(ctx, Command{Dir: dir, Subcommand: "rev-parse", Args: []string{"--verify", "--quiet", "refs/remotes/origin/" + cur}})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.ExitCode != 1 {
		return err
	}
	def, err := r.DefaultBranch(ctx, dir)
	if err != nil {
		return err
	}
	// Without --no-overwrite-ignore, git would overwrite the user's ignored
	// files (e.g. .env) without a message; the pull does not do that here
	// either.
	_, err = r.Run(ctx, Command{Dir: dir, Subcommand: "checkout", Args: []string{"--no-overwrite-ignore", def, "--"}})
	return err
}

// Checkout switches to the branch branch in dir. If it does not exist locally,
// but `origin/<branch>` does as the only match, git creates it.
func (r *Runner) Checkout(ctx context.Context, dir, branch string) error {
	_, err := r.Run(ctx, Command{Dir: dir, Subcommand: "checkout", Args: []string{branch, "--"}})
	return err
}

// Stash puts the uncommitted changes in dir into a stash and returns its commit
// (SHA) for StashPop. If git creates nothing, the result is "" without an
// error. This also happens when HasChanges reports changes: `git stash` does
// not touch changes in submodules, but still ends successfully.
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

// topStash returns the commit of the topmost stash, "" without a stash.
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

// StashPop restores the stash with the commit stash (see Stash), even if other
// stashes are on top of it by now. If it no longer exists, the error is
// ErrStashMissing and no other stash is touched. On a conflict the error is
// ErrConflict (the stash is then kept, and the conflict markers stay in the
// working directory); see DiscardConflict.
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

// StashApply applies the stash commit stash, even if it is no longer in the
// stash list (e.g. after StashPop). Conflicts as for StashPop.
func (r *Runner) StashApply(ctx context.Context, dir, stash string) error {
	_, err := r.Run(ctx, Command{Dir: dir, Subcommand: "stash", Args: []string{"apply", stash}})
	return r.asConflict(ctx, dir, err)
}

// DiscardConflict discards a conflict after StashPop: the working directory is
// reset to HEAD. The stash is kept. Call it only after a StashPop conflict,
// when everything was committed or stashed before.
func (r *Runner) DiscardConflict(ctx context.Context, dir string) error {
	_, err := r.Run(ctx, Command{Dir: dir, Subcommand: "reset", Args: []string{"--hard", "HEAD"}})
	return err
}

// Pull runs `pull --rebase --autostash`. tr and cred as for Fetch. If there is
// a conflict (from the rebase or from restoring the autostash), the error is
// ErrConflict and the conflict state stays in the repo; the tool does not abort
// the rebase.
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

// asConflict turns err into ErrConflict if dir has unresolved files. This also
// applies when err == nil: if restoring the autostash fails after a pull, git
// ends without an error but leaves conflicts behind.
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
