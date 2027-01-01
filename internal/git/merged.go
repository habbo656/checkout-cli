package git

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// maxPathArgs limits how many paths are passed to git as arguments.
const maxPathArgs = 1000

// diffOptions make the output of `git diff-tree` independent of the user's
// config, and keep everything that differs between two patches visible.
var diffOptions = []string{
	"-r", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color",
	"--ignore-submodules=none",
}

// patchOptions are added to diffOptions for the text of a patch.
var patchOptions = []string{
	"-p", "-U3", "--inter-hunk-context=0", "--submodule=short",
	"--diff-algorithm=myers", "--full-index",
}

// defaultBranchCommit returns the commit of `origin/<default branch>` (local
// state, without network access). If it is unknown, the error is
// ErrNoDefaultBranch.
func (r *Runner) defaultBranchCommit(ctx context.Context, dir string) (string, error) {
	def, err := r.DefaultBranch(ctx, dir)
	if err != nil {
		return "", err
	}
	commit, err := r.refCommit(ctx, dir, "refs/remotes/origin/"+def)
	if err == nil && commit == "" {
		err = ErrNoDefaultBranch
	}
	return commit, err
}

// isMerged reports whether the work of the branch with the commit tip is in the
// commit def (see defaultBranchCommit). That is the case if
//
//   - def contains tip, or
//   - squash merge: the complete change of the branch (merge base to tip) is the
//     same patch as one commit in def since the merge base, or
//   - rebase merge: the branch has no merge commits since the merge base, and
//     each of its commits is the same patch as a commit in def since then.
//
// Everything else, including every doubtful case, is not merged.
func (r *Runner) isMerged(ctx context.Context, dir, tip, def string) (bool, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "merge-base", Args: []string{tip, def}})
	var ee *ExitError
	if errors.As(err, &ee) && ee.ExitCode == 1 {
		return false, nil // no common ancestor
	}
	if err != nil {
		return false, err
	}
	base := strings.TrimSpace(res.Stdout)
	if base == tip {
		return true, nil
	}

	complete, err := r.patches(ctx, dir, "", base, tip)
	if err != nil {
		return false, err
	}
	if len(complete) > 0 {
		paths, err := r.changedPaths(ctx, dir, "", base, tip)
		if err != nil {
			return false, err
		}
		// The same patch changes the same paths, so one of them is enough to
		// find it.
		if ok, err := r.havePatches(ctx, dir, base+".."+def, complete, paths[:min(1, len(paths))]); ok || err != nil {
			return ok, err
		}
	}

	merges, err := r.countCommits(ctx, dir, "--merges", base+".."+tip)
	if err != nil || merges > 0 {
		return false, err
	}
	res, err = r.Run(ctx, Command{Dir: dir, Subcommand: "rev-list", Args: []string{base + ".." + tip}})
	if err != nil {
		return false, err
	}
	commits := res.Stdout
	n := strings.Count(commits, "\n")
	if n < 2 {
		return false, nil // the same patch as the complete change
	}
	each, err := r.patches(ctx, dir, commits, "--stdin")
	if err != nil || len(each) != n { // a commit without a change
		return false, err
	}
	paths, err := r.changedPaths(ctx, dir, commits, "--stdin", "--no-commit-id")
	if err != nil {
		return false, err
	}
	return r.havePatches(ctx, dir, base+".."+def, each, paths)
}

// havePatches reports whether each patch in want is the patch of a commit in
// revs. Only commits that change one of paths are compared; without paths, all
// of them. Merge commits are left out: they have no patch of their own.
func (r *Runner) havePatches(ctx context.Context, dir, revs string, want, paths []string) (bool, error) {
	args := []string{"--no-merges", "--full-history", revs, "--"}
	if len(paths) <= maxPathArgs {
		args = append(args, paths...)
	}
	res, err := r.Run(ctx, Command{Dir: dir, GlobalArgs: []string{"--literal-pathspecs"}, Subcommand: "rev-list", Args: args})
	if err != nil || res.Stdout == "" {
		return false, err
	}
	got, err := r.patches(ctx, dir, res.Stdout, "--stdin")
	if err != nil {
		return false, err
	}
	have := make(map[string]bool, len(got))
	for _, p := range got {
		have[p] = true
	}
	for _, p := range want {
		if !have[p] {
			return false, nil
		}
	}
	return true, nil
}

// changedPaths returns the paths that `git diff-tree revs...` reports.
func (r *Runner) changedPaths(ctx context.Context, dir, stdin string, revs ...string) ([]string, error) {
	out, err := r.diffTree(ctx, dir, stdin, []string{"--name-only", "-z"}, revs)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// patches returns the patches that `git diff-tree revs...` reports, in the form
// of comparablePatches.
func (r *Runner) patches(ctx context.Context, dir, stdin string, revs ...string) ([]string, error) {
	out, err := r.diffTree(ctx, dir, stdin, patchOptions, revs)
	if err != nil {
		return nil, err
	}
	return comparablePatches(out), nil
}

func (r *Runner) diffTree(ctx context.Context, dir, stdin string, options, revs []string) (string, error) {
	res, err := r.Run(ctx, Command{
		Dir:        dir,
		GlobalArgs: []string{"-c", "diff.suppressBlankEmpty=false"},
		Subcommand: "diff-tree",
		Args:       append(append(append([]string{}, diffOptions...), options...), revs...),
		Env:        []string{"GIT_DIFF_OPTS="}, // could change the context lines
		Stdin:      stdin,
	})
	return res.Stdout, err
}

var commitLineRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?\n$`)

// comparablePatches splits the output of `git diff-tree -p` at the lines with
// the commit and brings each patch into a form that is equal for the same
// patch. Only two things are left out: the hunk headers (line numbers), and for
// text files the index line (it names the complete contents before and after).
// For binary files the index line is what shows the content, so it stays.
// Commits without a change yield no patch.
//
// `git patch-id` is not used: without --verbatim, which old versions of git do
// not have, it ignores whitespace.
//
// The kinds of lines cannot be confused with file contents, whose lines always
// begin with a space, "+", "-" or "\".
func comparablePatches(out string) []string {
	var patches []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			patches = append(patches, cur.String())
			cur.Reset()
		}
	}
	index := ""
	for _, line := range strings.SplitAfter(out, "\n") {
		switch {
		case commitLineRe.MatchString(line):
			flush()
			continue
		case line == "\n", strings.HasPrefix(line, "@@ "):
			continue
		case strings.HasPrefix(line, "index "):
			index = line
			continue
		case strings.HasPrefix(line, "Binary files "):
			cur.WriteString(index)
		}
		cur.WriteString(line)
	}
	flush()
	return patches
}
