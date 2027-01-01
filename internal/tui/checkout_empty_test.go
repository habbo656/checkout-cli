package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// emptyRemote creates a remote without commits (HEAD on main) together with a
// clone and adds it to the repo list.
func (f *checkoutFixture) emptyRemote(t *testing.T, name string) (remote, clone string) {
	t.Helper()
	remote = filepath.Join(f.remotes, "grp", name+".git")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, remote, "init")
	f.list(t, f.entry(name))
	return remote, f.clone(t, name)
}

// runAll opens the view and updates all entries, with toDefault with the
// default branch switch turned on.
func (f *checkoutFixture) runAll(t *testing.T, toDefault bool) *checkoutView {
	t.Helper()
	if toDefault {
		return cv(f.asked(t))
	}
	m, _ := send(t, f.open(t), keyEnter)
	return cv(m)
}

// An empty repo stays "unchanged" until the remote has its first commit.
func TestCheckoutEmptyRepo(t *testing.T) {
	for name, toDefault := range map[string]bool{"without a switch": false, "with a switch": true} {
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			remote, clone := f.emptyRemote(t, "r")

			if it := f.runAll(t, toDefault).item(t, "r"); it.state != stateDone || it.out != outUnchanged {
				t.Fatalf("state=%v out=%v err=%v; want unchanged", it.state, it.out, it.err)
			}

			commitRemote(t, remote)
			if it := f.runAll(t, toDefault).item(t, "r"); it.state != stateDone || it.out != outUpdated {
				t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
			}
			if got, want := gitIn(t, clone, "rev-parse", "HEAD"), gitIn(t, remote, "rev-parse", "HEAD"); got != want {
				t.Errorf("HEAD = %q; want %q", got, want)
			}
		})
	}
}

// The first commit can be on a branch other than the one the empty clone is on.
func TestCheckoutEmptyRepoFirstCommitOnOtherBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, clone := f.emptyRemote(t, "r")
	gitIn(t, remote, "symbolic-ref", "HEAD", "refs/heads/trunk")
	commitRemote(t, remote)

	if it := f.runAll(t, false).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if b := branchOf(t, clone); b != "trunk" {
		t.Errorf("branch = %q; want trunk", b)
	}
}

// If the empty clone's branch exists in the remote, the repo stays on it, even
// if the default branch is a different one.
func TestCheckoutEmptyRepoKeepsExistingBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, clone := f.emptyRemote(t, "r")
	commitRemote(t, remote)
	gitIn(t, remote, "checkout", "-b", "develop")

	if it := f.runAll(t, false).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; want updated", it.state, it.out, it.err)
	}
	if b := branchOf(t, clone); b != "main" {
		t.Errorf("branch = %q; want main", b)
	}
}

// Other errors while determining the default branch stay visible.
func TestCheckoutReportsOtherSetHeadErrors(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	f.clone(t, "r")
	gitIn(t, remote, "symbolic-ref", "HEAD", "refs/heads/does-not-exist")

	if it := f.runAll(t, false).item(t, "r"); it.state != stateFailed || !strings.Contains(it.err.Error(), "git remote failed") {
		t.Errorf("state=%v err=%v; want an error from git remote", it.state, it.err)
	}
}
