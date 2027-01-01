package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// ErrNoUpstream reports that the current branch has no upstream: there is
// nothing to pull.
var ErrNoUpstream = errors.New("branch has no upstream")

// ErrUpstreamGone reports that the remote does not have the upstream branch of
// the current branch (any more): there is nothing to pull.
var ErrUpstreamGone = errors.New("upstream branch is gone")

// ErrConflict reports a conflict during `pull --rebase` or `stash pop`. The
// conflict state stays in the repo; the error also wraps git's *ExitError (if
// git failed), whose Details return the text from git.
var ErrConflict = errors.New("conflict")

// ErrPullStopped reports a pull that was stopped because its context ended and
// that left something behind in the repo (a rebase in progress, an autostash,
// a detached HEAD, a conflict), or whose state afterwards could not be checked. The message says
// what is left and which git command helps. The error does not wrap the context
// error.
var ErrPullStopped = errors.New("git pull was stopped")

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
// another remote, removes outdated remote branches (`--prune`: they would count
// as a place where commits are secured), and then refreshes the reference
// `origin/HEAD` (default branch) with `remote set-head origin --auto`. tr and
// cred as for Clone: with TransportHTTPS the token goes to the provider's host
// for this call only and is not stored. If origin has no branches, the error is
// ErrEmptyRemote.
func (r *Runner) Fetch(ctx context.Context, dir string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	run := func(sub string, args ...string) (Result, error) {
		return r.Run(ctx, Command{Dir: dir, GlobalArgs: global, Subcommand: sub, Args: args, Transport: tr, Env: env})
	}
	// --prune alone would also delete tags that exist only locally if the user's
	// config has fetch.pruneTags.
	if _, err := run("fetch", "--prune", "--no-prune-tags", "origin"); err != nil {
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
	return r.refCommit(ctx, dir, "refs/stash")
}

// refCommit returns the commit ref points to, "" if ref does not exist.
func (r *Runner) refCommit(ctx context.Context, dir, ref string) (string, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "rev-parse", Args: []string{"--verify", "--quiet", ref}})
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
//
// If the current branch has no upstream, the error is ErrNoUpstream and git
// pull is not called; unresolved files that are already there are ErrConflict.
// If the remote does not have the upstream branch, git changes nothing in the
// branch and the working directory, and the error is ErrUpstreamGone.
//
// If ctx ends while git is running and git leaves something behind, the error
// is ErrPullStopped (with unresolved files also ErrConflict) instead of the
// context error; nothing is repaired.
func (r *Runner) Pull(ctx context.Context, dir string, tr Transport, cred Credential) error {
	global, env, err := cred.httpsAuth(tr)
	if err != nil {
		return err
	}
	up, err := r.upstream(ctx, dir)
	if errors.Is(err, ErrNoUpstream) {
		// A conflict that is already there must not look like a normal result.
		if conflict := r.asConflict(ctx, dir, nil); conflict != nil {
			return conflict
		}
	}
	if err != nil {
		return err
	}
	before, beforeErr := r.pullState(ctx, dir)
	if ctx.Err() != nil && beforeErr != nil {
		return beforeErr
	}
	_, err = r.Run(ctx, Command{
		Dir:        dir,
		GlobalArgs: global,
		Subcommand: "pull",
		Args:       []string{"--rebase", "--autostash"},
		Transport:  tr,
		Env:        env,
	})
	stopped := func(err error) error {
		// A failed check before the pull only matters here.
		if beforeErr != nil {
			return uncheckedPull(beforeErr)
		}
		return r.stoppedPull(context.WithoutCancel(ctx), dir, before, err)
	}
	if err != nil && ctx.Err() != nil {
		return stopped(err)
	}
	err = r.asConflict(ctx, dir, err)
	var ee *ExitError
	if !errors.As(err, &ee) || errors.Is(err, ErrConflict) || up.remote == "" || up.remote == "." {
		return err
	}
	// Only now, so that a pull that works does not need another connection.
	res, lsErr := r.Run(ctx, Command{
		Dir:        dir,
		GlobalArgs: global,
		Subcommand: "ls-remote",
		Args:       append([]string{"--", up.remote}, up.merge...),
		Transport:  tr,
		Env:        env,
	})
	switch {
	case ctx.Err() != nil && lsErr != nil:
		// The failed pull can have left something behind as well.
		return stopped(lsErr)
	case lsErr == nil && !up.in(res.Stdout):
		return ErrUpstreamGone
	}
	return err
}

// upstream is what the current branch follows. The zero value stands for a
// detached HEAD.
type upstream struct {
	remote string   // name or URL; "." for a local branch
	merge  []string // refs in the remote, usually one (refs/heads/<branch>)
}

// upstream reads the upstream of the current branch from the config, without
// network access. Like git pull, it needs both the remote and the ref; if one
// is missing, the error is ErrNoUpstream.
func (r *Runner) upstream(ctx context.Context, dir string) (upstream, error) {
	branch, err := r.CurrentBranch(ctx, dir)
	if errors.Is(err, ErrDetachedHEAD) {
		return upstream{}, nil
	}
	if err != nil {
		return upstream{}, err
	}
	var values [2][]string
	for i, name := range []string{"remote", "merge"} {
		res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "config", Args: []string{"--get-all", "branch." + branch + "." + name}})
		var ee *ExitError
		if errors.As(err, &ee) && ee.ExitCode == 1 {
			return upstream{}, ErrNoUpstream
		}
		if err != nil {
			return upstream{}, err
		}
		// A remote can be a path with spaces.
		values[i] = strings.Split(strings.TrimSpace(res.Stdout), "\n")
	}
	// As in git, the last remote wins.
	return upstream{remote: values[0][len(values[0])-1], merge: values[1]}, nil
}

// in reports whether refs, the output of ls-remote, contains one of the refs
// the branch follows. ls-remote also lists refs that only end with the name.
func (u upstream) in(refs string) bool {
	for line := range strings.Lines(refs) {
		_, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		for _, m := range u.merge {
			// git also accepts short names in the config.
			if ref == m || ref == "refs/"+m || ref == "refs/heads/"+m || ref == "refs/tags/"+m {
				return true
			}
		}
	}
	return false
}

// pullState is what an unfinished pull can leave behind in a repo.
type pullState struct {
	rebase         bool   // the state directory of a rebase exists
	rebaseBegun    bool   // ... and git can continue or abort the rebase
	rebaseStash    bool   // ... and holds an autostash
	mergeAutostash string // commit of the autostash of a fast-forward, "" without one
	stash          string // commit of the topmost stash, "" without a stash
	detached       bool   // no branch is checked out
	conflict       bool   // unresolved files
}

// pullState reads the current state of dir.
func (r *Runner) pullState(ctx context.Context, dir string) (pullState, error) {
	var s pullState
	// .git can be a file, so only git knows the directory.
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "rev-parse", Args: []string{"--absolute-git-dir"}})
	if err != nil {
		return s, err
	}
	gitDir := strings.TrimSuffix(res.Stdout, "\n")
	// Which of the two git uses depends on rebase.backend.
	for _, name := range []string{"rebase-merge", "rebase-apply"} {
		state := filepath.Join(gitDir, name)
		for path, found := range map[string]*bool{
			state:                             &s.rebase,
			filepath.Join(state, "head-name"): &s.rebaseBegun,
			filepath.Join(state, "autostash"): &s.rebaseStash,
		} {
			switch _, err := os.Stat(path); {
			case err == nil:
				*found = true
			case !errors.Is(err, fs.ErrNotExist):
				return s, errors.New("the state of the rebase cannot be read")
			}
		}
	}
	if s.mergeAutostash, err = r.refCommit(ctx, dir, "MERGE_AUTOSTASH"); err != nil {
		return s, err
	}
	if s.stash, err = r.topStash(ctx, dir); err != nil {
		return s, err
	}
	_, err = r.CurrentBranch(ctx, dir)
	s.detached = errors.Is(err, ErrDetachedHEAD)
	if err != nil && !s.detached {
		return s, err
	}
	s.conflict, err = r.hasConflict(ctx, dir)
	return s, err
}

// stoppedPull returns the error for a pull that was stopped with the context
// error err: ErrPullStopped if the pull left something behind that was not
// there before, otherwise err. ctx must still be valid.
func (r *Runner) stoppedPull(ctx context.Context, dir string, before pullState, err error) error {
	after, checkErr := r.pullState(ctx, dir)
	if checkErr != nil {
		return uncheckedPull(checkErr)
	}
	var left []string
	// git does not begin a rebase while another one is open.
	if after.rebase && !before.rebase {
		text := "rebase in progress"
		if after.rebaseStash {
			text += ", local changes in its autostash"
		}
		switch {
		case after.rebaseBegun:
			text += "; run “git rebase --continue” or “git rebase --abort”"
		case after.rebaseStash:
			// Without head-name, --continue and --abort fail.
			text += "; run “git rebase --quit” to move them to the stash"
		default:
			text += "; run “git rebase --quit”"
		}
		left = append(left, text)
	}
	if after.mergeAutostash != "" && after.mergeAutostash != before.mergeAutostash {
		left = append(left, "local changes in git's autostash; run “git merge --quit” to move them to the stash")
	}
	// If git cannot restore an autostash, it moves it to the stash itself.
	if after.stash != "" && after.stash != before.stash {
		left = append(left, "local changes in the stash (git stash list)")
	}
	// With rebase.backend=apply, git records the branch only at the end of the
	// rebase, so nothing but the user can switch back to it.
	if after.detached && !before.detached && !after.rebaseBegun {
		left = append(left, "no branch is checked out; run “git checkout <branch>” to go back to your branch")
	}
	conflict := after.conflict && !before.conflict
	if len(left) == 0 && !conflict {
		return err
	}
	stopped := ErrPullStopped
	if len(left) > 0 {
		stopped = fmt.Errorf("%w: %s", ErrPullStopped, strings.Join(left, "; "))
	}
	if conflict {
		return fmt.Errorf("%w: %w", ErrConflict, stopped)
	}
	return stopped
}

// uncheckedPull is the error for a stopped pull after which it is not known what
// it left behind, because of err.
func uncheckedPull(err error) error {
	return fmt.Errorf("%w: what it left behind could not be checked: %w", ErrPullStopped, err)
}

// hasConflict reports whether dir has unresolved files.
func (r *Runner) hasConflict(ctx context.Context, dir string) (bool, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "diff", Args: []string{"--name-only", "--diff-filter=U"}})
	return strings.TrimSpace(res.Stdout) != "", err
}

// asConflict turns err into ErrConflict if dir has unresolved files. This also
// applies when err == nil: if restoring the autostash fails after a pull, git
// ends without an error but leaves conflicts behind. It also applies when ctx
// has ended in the meantime.
func (r *Runner) asConflict(ctx context.Context, dir string, err error) error {
	conflict, cerr := r.hasConflict(context.WithoutCancel(ctx), dir)
	if cerr != nil || !conflict {
		return err
	}
	if err == nil {
		return ErrConflict
	}
	return fmt.Errorf("%w: %w", ErrConflict, err)
}
