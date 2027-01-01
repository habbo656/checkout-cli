package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const numbers = "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n15\n16\n17\n18\n19\n20\n"

// mergeFixture is a remote with the file n.txt (numbers) on main, and a clone
// that is on the new branch "feat".
type mergeFixture struct {
	t             *testing.T
	r             *Runner
	remote, clone string
}

func newMergeFixture(t *testing.T) *mergeFixture {
	t.Helper()
	r := updateRunner()
	remote := newRepo(t, r)
	commitFile(t, r, remote, "n.txt", numbers)
	start := t.TempDir()
	if err := r.Clone(context.Background(), start, "cloned", remote, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}
	f := &mergeFixture{t, r, remote, filepath.Join(start, "cloned")}
	f.local("checkout", "--no-track", "-b", "feat")
	return f
}

func (f *mergeFixture) local(sub string, args ...string) string {
	f.t.Helper()
	return mustRun(f.t, f.r, f.clone, sub, args...).Stdout
}

func (f *mergeFixture) onRemote(sub string, args ...string) {
	f.t.Helper()
	mustRun(f.t, f.r, f.remote, sub, args...)
}

// push pushes feat with -u.
func (f *mergeFixture) push() {
	f.t.Helper()
	f.local("push", "-u", "origin", "feat")
}

// deleteOnRemote deletes feat on the remote.
func (f *mergeFixture) deleteOnRemote() {
	f.t.Helper()
	f.onRemote("branch", "-D", "feat")
}

// fetch runs the fetch of a run and then leaves feat. The local main is not
// updated.
func (f *mergeFixture) fetch() {
	f.t.Helper()
	if err := f.r.Fetch(context.Background(), f.clone, TransportUnknown, Credential{}); err != nil {
		f.t.Fatal(err)
	}
	f.local("checkout", "main")
}

// wantMerged checks that "Remove repository" sees no unpushed commits in feat
// and that feat is deleted.
func (f *mergeFixture) wantMerged() {
	f.t.Helper()
	if u := unsecured(f.t, f.r, f.clone); len(u.Branches) != 0 {
		f.t.Errorf("UnsecuredWork = %+v; merged work must not be listed", u)
	}
	if err := f.r.DeleteBranch(context.Background(), f.clone, "feat"); err != nil {
		f.t.Fatalf("DeleteBranch = %v; want the branch deleted", err)
	}
	f.wantBranches("main")
}

// wantKept checks that feat is not merged and is kept.
func (f *mergeFixture) wantKept() {
	f.t.Helper()
	if err := f.r.DeleteBranch(context.Background(), f.clone, "feat"); !errors.Is(err, ErrNotMerged) {
		f.t.Fatalf("DeleteBranch = %v; want ErrNotMerged", err)
	}
	f.wantBranches("feat", "main")
}

// wantUnsecured checks that "Remove repository" lists feat.
func (f *mergeFixture) wantUnsecured() {
	f.t.Helper()
	u := unsecured(f.t, f.r, f.clone)
	if !slices.ContainsFunc(u.Branches, func(b UnpushedBranch) bool { return b.Name == "feat" }) {
		f.t.Errorf("UnsecuredWork = %+v; want feat listed", u)
	}
}

func (f *mergeFixture) wantBranches(want ...string) {
	f.t.Helper()
	got, err := f.r.Branches(context.Background(), f.clone)
	if err != nil || !slices.Equal(got, want) {
		f.t.Errorf("Branches = %v, %v; want %v", got, err, want)
	}
}

func TestDeleteBranchKeepsPushedUnmerged(t *testing.T) {
	f := newMergeFixture(t)
	commitFile(t, f.r, f.clone, "f.txt", "f\n")
	f.push()
	f.fetch()
	f.wantKept()
}

func TestDeleteBranchKeepsUnmergedDeletedOnRemote(t *testing.T) {
	f := newMergeFixture(t)
	commitFile(t, f.r, f.clone, "f.txt", "f\n")
	f.push()
	f.deleteOnRemote()
	f.fetch()

	if refs := f.local("for-each-ref", "refs/remotes/origin/feat"); refs != "" {
		t.Errorf("origin/feat is still there after the fetch: %s", refs)
	}
	f.wantUnsecured()
	f.wantKept()
}

func TestDeleteBranchKeepsMergedOnlyIntoCurrentBranch(t *testing.T) {
	f := newMergeFixture(t)
	commitFile(t, f.r, f.clone, "f.txt", "f\n")
	f.local("checkout", "-b", "other")
	err := f.r.DeleteBranch(context.Background(), f.clone, "feat")
	if !errors.Is(err, ErrNotMerged) {
		t.Fatalf("DeleteBranch = %v; want ErrNotMerged", err)
	}
	f.wantBranches("feat", "main", "other")
}

// Each way to merge a pull request, with two commits on the branch, other work
// on the default branch that shifts the lines, and the remote branch deleted.
func TestDeleteBranchDeletesMerged(t *testing.T) {
	for name, merge := range map[string]func(f *mergeFixture){
		"merge commit": func(f *mergeFixture) { f.onRemote("merge", "--no-ff", "-m", "merge", "feat") },
		"squash merge": func(f *mergeFixture) {
			f.onRemote("merge", "--squash", "feat")
			f.onRemote("commit", "-m", "squash")
		},
		"rebase merge": func(f *mergeFixture) { f.onRemote("cherry-pick", "main..feat") },
	} {
		for _, binary := range []bool{false, true} {
			if binary {
				name += " with a binary file"
			}
			t.Run(name, func(t *testing.T) {
				f := newMergeFixture(t)
				commitFile(t, f.r, f.clone, "n.txt", strings.Replace(numbers, "15\n", "fifteen\n", 1))
				second := "new\n"
				if binary {
					second = "bin\x00ary\n"
				}
				commitFile(t, f.r, f.clone, "strange [name] ä.txt", second)
				f.push()
				commitFile(t, f.r, f.remote, "n.txt", "0\n"+numbers)
				merge(f)
				f.deleteOnRemote()
				f.fetch()
				f.wantMerged()
			})
		}
	}
}

func TestDeleteBranchDeletesSquashMergedWithSameLinesChangedLater(t *testing.T) {
	f := newMergeFixture(t)
	commitFile(t, f.r, f.clone, "n.txt", strings.Replace(numbers, "10\n", "ten\n", 1))
	f.push()
	f.onRemote("merge", "--squash", "feat")
	f.onRemote("commit", "-m", "squash")
	commitFile(t, f.r, f.remote, "n.txt", strings.Replace(numbers, "10\n", "TEN\n", 1))
	f.fetch()
	f.wantMerged()
}

func TestDeleteBranchKeepsSquashMergedWithNewCommit(t *testing.T) {
	f := newMergeFixture(t)
	commitFile(t, f.r, f.clone, "f.txt", "f\n")
	commitFile(t, f.r, f.clone, "g.txt", "g\n")
	f.push()
	f.onRemote("merge", "--squash", "feat")
	f.onRemote("commit", "-m", "squash")
	commitFile(t, f.r, f.clone, "h.txt", "h\n")
	f.fetch()
	f.wantUnsecured()
	f.wantKept()
}

// A commit on the default branch that is almost the same is not the same patch.
func TestDeleteBranchKeepsSimilarPatch(t *testing.T) {
	// git treats a file as text if the first NUL comes late.
	late := strings.Repeat("x", 9000) + "\n\x00"
	for name, tc := range map[string]struct {
		file, branch, main string
		setup              func(f *mergeFixture)
		beforeCommit       func(f *mergeFixture)
	}{
		"whitespace": {file: "n.txt",
			branch: strings.Replace(numbers, "10\n", "  ten\n", 1),
			main:   strings.Replace(numbers, "10\n", "ten\n", 1)},
		"line ending": {file: "n.txt",
			branch: strings.Replace(numbers, "10\n", "ten\r\n", 1),
			main:   strings.Replace(numbers, "10\n", "ten\n", 1)},
		"final newline": {file: "f.txt", branch: "f\n", main: "f"},
		"file mode": {file: "n.txt",
			branch: strings.Replace(numbers, "10\n", "ten\n", 1),
			main:   strings.Replace(numbers, "10\n", "ten\n", 1),
			beforeCommit: func(f *mergeFixture) {
				if err := os.Chmod(filepath.Join(f.clone, "n.txt"), 0o755); err != nil {
					f.t.Fatal(err)
				}
			}},
		"binary content":   {file: "b.bin", branch: "a\x00b", main: "a\x00c"},
		"after a late NUL": {file: "late.txt", branch: late + "a\n", main: late + "b\n"},
		"textconv and external diff hide the content": {file: "n.txt",
			branch: strings.Replace(numbers, "10\n", "ten\n", 1),
			main:   strings.Replace(numbers, "10\n", "zehn\n", 1),
			setup: func(f *mergeFixture) {
				writeFile(f.t, f.clone, ".git/info/attributes", "*.txt diff=hide\n")
				f.local("config", "diff.hide.textconv", "echo same; true")
				f.local("config", "diff.hide.command", "echo same; true")
				f.local("config", "diff.external", "echo same; true")
			}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMergeFixture(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			writeFile(t, f.clone, tc.file, tc.branch)
			if tc.beforeCommit != nil {
				tc.beforeCommit(f)
			}
			f.local("add", tc.file)
			f.local("commit", "-m", "work")
			commitFile(t, f.r, f.remote, tc.file, tc.main)
			f.fetch()
			f.wantUnsecured()
			f.wantKept()
		})
	}
}

// The user's diff options must not hide a merge either.
func TestDeleteBranchIgnoresDiffConfig(t *testing.T) {
	f := newMergeFixture(t)
	f.r.Env = append(f.r.Env, "GIT_EXTERNAL_DIFF=false", "GIT_DIFF_OPTS=-u0")
	for k, v := range map[string]string{
		"diff.noprefix": "true", "diff.context": "0", "diff.renames": "copies",
		"color.ui": "always", "diff.external": "false", "diff.suppressBlankEmpty": "true",
	} {
		f.local("config", k, v)
	}
	commitFile(t, f.r, f.clone, "n.txt", strings.Replace(numbers, "10\n", "ten\n", 1))
	f.push()
	f.onRemote("merge", "--squash", "feat")
	f.onRemote("commit", "-m", "squash")
	f.fetch()
	f.wantMerged()
}

func TestDeleteBranchKeepsInDoubt(t *testing.T) {
	t.Run("no common ancestor", func(t *testing.T) {
		f := newMergeFixture(t)
		f.local("checkout", "--orphan", "orphan")
		f.local("commit", "-m", "orphan")
		f.local("branch", "-M", "orphan", "feat")
		f.fetch()
		f.wantKept()
	})
	t.Run("empty complete change", func(t *testing.T) {
		f := newMergeFixture(t)
		commitFile(t, f.r, f.clone, "n.txt", "other\n")
		commitFile(t, f.r, f.clone, "n.txt", numbers)
		f.onRemote("commit", "--allow-empty", "-m", "empty")
		f.fetch()
		f.wantKept()
	})
	t.Run("empty commit", func(t *testing.T) {
		f := newMergeFixture(t)
		f.local("commit", "--allow-empty", "-m", "empty")
		f.onRemote("commit", "--allow-empty", "-m", "other")
		f.fetch()
		f.wantKept()
	})
	t.Run("only some commits taken over", func(t *testing.T) {
		f := newMergeFixture(t)
		commitFile(t, f.r, f.clone, "f.txt", "f\n")
		commitFile(t, f.r, f.clone, "g.txt", "g\n")
		commitFile(t, f.r, f.remote, "f.txt", "f\n")
		f.fetch()
		f.wantKept()
	})
	t.Run("merge commit on the branch", func(t *testing.T) {
		f := newMergeFixture(t)
		commitFile(t, f.r, f.clone, "f.txt", "f\n")
		f.local("checkout", "-b", "side", "main")
		commitFile(t, f.r, f.clone, "g.txt", "g\n")
		f.local("checkout", "feat")
		f.local("merge", "--no-commit", "side")
		commitFile(t, f.r, f.clone, "only-in-merge.txt", "x\n")
		f.local("branch", "-D", "side")
		commitFile(t, f.r, f.remote, "f.txt", "f\n")
		commitFile(t, f.r, f.remote, "g.txt", "g\n")
		f.fetch()
		f.wantKept()
	})
}

// Without a default branch the check is not possible: the branch is kept with an
// error, and "Remove repository" goes by the remote branches alone.
func TestMergeCheckWithoutDefaultBranch(t *testing.T) {
	f := newMergeFixture(t)
	commitFile(t, f.r, f.clone, "f.txt", "f\n")
	f.local("checkout", "main")
	for name, breakHead := range map[string]func(){
		"origin/HEAD dangling": func() { f.local("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone") },
		"origin/HEAD missing":  func() { f.local("symbolic-ref", "--delete", "refs/remotes/origin/HEAD") },
	} {
		f.local("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		breakHead()
		if err := f.r.DeleteBranch(context.Background(), f.clone, "feat"); !errors.Is(err, ErrNoDefaultBranch) {
			t.Errorf("%s: DeleteBranch = %v; want ErrNoDefaultBranch", name, err)
		}
		f.wantBranches("feat", "main")
		f.wantUnsecured()
	}
}

// Pruning is only for remote branches: a tag can be the last reference to
// commits of the user.
func TestFetchKeepsLocalTags(t *testing.T) {
	for _, key := range []string{"fetch.pruneTags", "remote.origin.pruneTags"} {
		t.Run(key, func(t *testing.T) {
			f := newMergeFixture(t)
			f.local("config", key, "true")
			f.local("tag", "mine")
			f.fetch()
			if got := strings.TrimSpace(f.local("tag", "--list")); got != "mine" {
				t.Errorf("tags after the fetch = %q; want mine", got)
			}
		})
	}
}
