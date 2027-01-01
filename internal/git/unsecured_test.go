package git

import (
	"context"
	"os"
	"reflect"
	"testing"
)

func unsecured(t *testing.T, r *Runner, dir string) Unsecured {
	t.Helper()
	u, err := r.UnsecuredWork(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUnsecuredWorkClean(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)

	// A local branch without commits of its own (already in the remote) and a
	// stash do not count.
	mustRun(t, r, clone, "branch", "same")
	writeFile(t, clone, "a.txt", "changed\n")
	mustRun(t, r, clone, "stash")

	if u := unsecured(t, r, clone); u.Any() || u.Changes || len(u.Branches) != 0 {
		t.Errorf("UnsecuredWork = %+v; want no unsecured work", u)
	}
}

func TestUnsecuredWorkBranchWithoutUpstream(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "new")
	commitFile(t, r, clone, "c1.txt", "c1\n")
	commitFile(t, r, clone, "c2.txt", "c2\n")
	mustRun(t, r, clone, "checkout", "main")

	want := []UnpushedBranch{{Name: "new", NoUpstream: true, Ahead: 2}}
	if u := unsecured(t, r, clone); u.Changes || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; want Branches %+v", u, want)
	}
}

func TestUnsecuredWorkBranchWithoutUpstreamAlreadyPushedElsewhere(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "new")
	commitFile(t, r, clone, "c1.txt", "c1\n")
	mustRun(t, r, clone, "push", "origin", "new") // without -u: no upstream
	mustRun(t, r, clone, "checkout", "main")

	if u := unsecured(t, r, clone); u.Any() {
		t.Errorf("UnsecuredWork = %+v; want no unsecured work", u)
	}
}

func TestUnsecuredWorkAheadOfUpstream(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	commitFile(t, r, clone, "c1.txt", "c1\n")
	commitFile(t, r, clone, "c2.txt", "c2\n")

	want := []UnpushedBranch{{Name: "main", Ahead: 2}}
	if u := unsecured(t, r, clone); u.Changes || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; want Branches %+v", u, want)
	}
}

func TestUnsecuredWorkBehindUpstreamOnly(t *testing.T) {
	r := updateRunner()
	remote, clone := newClone(t, r)
	commitFile(t, r, remote, "r.txt", "r\n")
	if err := r.Fetch(context.Background(), clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}

	if u := unsecured(t, r, clone); u.Any() {
		t.Errorf("UnsecuredWork = %+v; want no unsecured work", u)
	}
}

func TestUnsecuredWorkUncommittedChanges(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "changed\n")

	if u := unsecured(t, r, clone); !u.Changes || len(u.Branches) != 0 {
		t.Errorf("UnsecuredWork = %+v; want Changes", u)
	}
}

func TestUnsecuredWorkStagedChanges(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	writeFile(t, clone, "new.txt", "new\n")
	mustRun(t, r, clone, "add", "new.txt")

	if u := unsecured(t, r, clone); !u.Changes {
		t.Errorf("UnsecuredWork = %+v; want Changes", u)
	}
}

func TestUnsecuredWorkUntrackedFile(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	writeFile(t, clone, "untracked.txt", "x\n")

	if u := unsecured(t, r, clone); !u.Changes || len(u.Branches) != 0 {
		t.Errorf("UnsecuredWork = %+v; want Changes", u)
	}
}

func TestUnsecuredWorkUpstreamGone(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "feature")
	commitFile(t, r, clone, "c1.txt", "c1\n")
	mustRun(t, r, clone, "push", "-u", "origin", "feature")
	mustRun(t, r, clone, "checkout", "main")
	mustRun(t, r, remote, "branch", "-D", "feature")
	mustRun(t, r, clone, "fetch", "--prune")

	// The upstream is gone, the commits are nowhere in the remote any more.
	want := []UnpushedBranch{{Name: "feature", NoUpstream: true, Ahead: 1}}
	u, err := r.UnsecuredWork(ctx, clone)
	if err != nil || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v, %v; want Branches %+v", u, err, want)
	}
}

func TestUnsecuredWorkCombined(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	commitFile(t, r, clone, "c1.txt", "c1\n")
	mustRun(t, r, clone, "checkout", "-b", "new")
	commitFile(t, r, clone, "c2.txt", "c2\n")
	writeFile(t, clone, "untracked.txt", "x\n")

	u := unsecured(t, r, clone)
	want := []UnpushedBranch{{Name: "main", Ahead: 1}, {Name: "new", NoUpstream: true, Ahead: 2}}
	if !u.Changes || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; want Changes and Branches %+v", u, want)
	}
}

func TestUnsecuredWorkNoRepoIsError(t *testing.T) {
	r := updateRunner()
	if _, err := r.UnsecuredWork(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestUnsecuredWorkDetachedCommits(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "--detach")
	if u := unsecured(t, r, clone); u.Any() {
		t.Errorf("UnsecuredWork = %+v; want nothing without commits of its own", u)
	}
	commitFile(t, r, clone, "c1.txt", "c1\n")
	if u := unsecured(t, r, clone); u.Detached != 1 || !u.Any() {
		t.Errorf("UnsecuredWork = %+v; want Detached 1", u)
	}
	mustRun(t, r, clone, "branch", "secured")
	if u := unsecured(t, r, clone); u.Detached != 0 || len(u.Branches) != 1 {
		t.Errorf("UnsecuredWork = %+v; want only the branch", u)
	}
}

// The user's config must not hide untracked files.
func TestUnsecuredWorkIgnoresStatusConfig(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "config", "status.showUntrackedFiles", "no")
	writeFile(t, clone, "untracked.txt", "x\n")
	if u := unsecured(t, r, clone); !u.Changes {
		t.Errorf("UnsecuredWork = %+v; want Changes", u)
	}
}

// An inherited GIT_DIR must not point the check to another repo.
func TestUnsecuredWorkIgnoresInheritedGitDir(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	_, other := newClone(t, r)
	writeFile(t, clone, "untracked.txt", "x\n")
	t.Setenv("GIT_DIR", other+"/.git")
	t.Setenv("GIT_WORK_TREE", other)
	if u := unsecured(t, r, clone); !u.Changes {
		t.Errorf("UnsecuredWork = %+v; want Changes", u)
	}
}

// An aborted clone (HEAD points to git's placeholder) can be checked, otherwise
// the tool could not remove it.
func TestUnsecuredWorkInterruptedClone(t *testing.T) {
	r := updateRunner()
	dir := newRepo(t, r)
	mustRun(t, r, dir, "update-ref", "-d", "refs/heads/main")
	mustRun(t, r, dir, "rm", "-r", "-f", "--cached", ".")
	if err := os.Remove(dir + "/a.txt"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir+"/.git", "HEAD", "ref: refs/heads/.invalid\n")
	if u := unsecured(t, r, dir); u.Any() {
		t.Errorf("UnsecuredWork = %+v; want no unsecured work", u)
	}
}

func TestUnsecuredWorkWithTagOfSameName(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "branch", "rel")
	mustRun(t, r, clone, "tag", "rel")
	mustRun(t, r, clone, "tag", "main")
	if u := unsecured(t, r, clone); u.Any() {
		t.Errorf("UnsecuredWork = %+v; want no unsecured work", u)
	}

	mustRun(t, r, clone, "checkout", "rel", "--")
	commitFile(t, r, clone, "c1.txt", "c1\n")
	want := []UnpushedBranch{{Name: "rel", NoUpstream: true, Ahead: 1}}
	if u := unsecured(t, r, clone); !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; want Branches %+v", u, want)
	}
}
