package tui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"checkout-cli/internal/git"
)

// pushed creates a clone whose branch feat exists in the remote and is checked
// out with a commit of its own and a local change. An older stash is there too.
func (f *checkoutFixture) pushed(t *testing.T, name string) (remote, clone string) {
	t.Helper()
	remote = f.remote(t, name)
	gitIn(t, remote, "branch", "feat")
	clone = f.clone(t, name)
	gitIn(t, clone, "checkout", "feat")
	f.work(t, clone)
	return remote, clone
}

// work leaves a stash, a commit and a local change on the current branch.
func (f *checkoutFixture) work(t *testing.T, clone string) {
	t.Helper()
	writeTestFile(t, clone, "a.txt", "stashed\n")
	gitIn(t, clone, "stash")
	writeTestFile(t, clone, "own.txt", "own\n")
	gitIn(t, clone, "add", ".")
	gitIn(t, clone, "commit", "-m", "own")
	writeTestFile(t, clone, "a.txt", "local\n")
}

// repoState is everything a run without a pull must not change.
func repoState(t *testing.T, clone string) string {
	t.Helper()
	return gitIn(t, clone, "symbolic-ref", "HEAD") +
		gitIn(t, clone, "for-each-ref", "refs/heads") +
		gitIn(t, clone, "config", "--local", "--list") +
		gitIn(t, clone, "status", "--porcelain") +
		gitIn(t, clone, "diff", "HEAD") +
		gitIn(t, clone, "stash", "list", "--format=%H")
}

// A branch without an upstream, or whose upstream branch is gone, has nothing
// to pull. That is a result of its own and not an error.
func TestCheckoutNothingToPull(t *testing.T) {
	const noUpstream, gone = "unchanged · branch has no upstream", "unchanged · upstream branch is gone"
	for name, tc := range map[string]struct {
		setup func(t *testing.T, f *checkoutFixture) (clone string)
		want  string
	}{
		"never pushed": {func(t *testing.T, f *checkoutFixture) string {
			f.remote(t, "r")
			clone := f.clone(t, "r")
			gitIn(t, clone, "checkout", "-b", "feat")
			f.work(t, clone)
			return clone
		}, noUpstream},
		// Here git would pull the only fetched branch into feat.
		"never pushed in a single-branch clone": {func(t *testing.T, f *checkoutFixture) string {
			remote := f.remote(t, "r")
			clone := f.clone(t, "r")
			gitIn(t, clone, "config", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
			gitIn(t, clone, "checkout", "-b", "feat")
			f.work(t, clone)
			commitRemote(t, remote)
			return clone
		}, noUpstream},
		"remote without a branch to merge": {func(t *testing.T, f *checkoutFixture) string {
			_, clone := f.pushed(t, "r")
			gitIn(t, clone, "config", "--unset", "branch.feat.merge")
			return clone
		}, noUpstream},
		"branch to merge without a remote": {func(t *testing.T, f *checkoutFixture) string {
			_, clone := f.pushed(t, "r")
			gitIn(t, clone, "config", "--unset", "branch.feat.remote")
			return clone
		}, noUpstream},
		"deleted on the remote": {func(t *testing.T, f *checkoutFixture) string {
			remote, clone := f.pushed(t, "r")
			gitIn(t, remote, "branch", "-D", "feat")
			return clone
		}, gone},
		// The fetch does not prune a reference outside its refspec.
		"deleted on the remote, remote-tracking ref still there": {func(t *testing.T, f *checkoutFixture) string {
			remote, clone := f.pushed(t, "r")
			gitIn(t, clone, "config", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
			gitIn(t, remote, "branch", "-D", "feat")
			return clone
		}, gone},
		"deleted on the remote, another branch ends with the same name": {func(t *testing.T, f *checkoutFixture) string {
			remote, clone := f.pushed(t, "r")
			gitIn(t, remote, "branch", "-D", "feat")
			gitIn(t, remote, "branch", "other/refs/heads/feat")
			return clone
		}, gone},
		"deleted on another remote but not on origin": {func(t *testing.T, f *checkoutFixture) string {
			_, clone := f.pushed(t, "r")
			gitIn(t, f.remotes, "clone", "--bare", "--single-branch", "--branch", "main", filepath.Join("grp", "r.git"), "fork.git")
			gitIn(t, clone, "remote", "add", "fork", "git@example.com:fork.git")
			gitIn(t, clone, "config", "branch.feat.remote", "fork")
			return clone
		}, gone},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			clone := tc.setup(t, f)
			before := repoState(t, clone)

			m, _ := send(t, f.open(t), keyEnter)
			if it := cv(m).item(t, "r"); it.state != stateDone || it.out != outUnchanged {
				t.Fatalf("state=%v out=%v err=%v; want unchanged", it.state, it.out, it.err)
			}
			for _, want := range []string{tc.want, "0 updated · 1 unchanged · 0 errors/conflicts"} {
				if !strings.Contains(m.View(), want) {
					t.Errorf("view does not contain %q:\n%s", want, m.View())
				}
			}
			if after := repoState(t, clone); after != before {
				t.Errorf("the repo changed:\n%s\nbefore:\n%s", after, before)
			}
		})
	}
}

// The note also follows a switch to a default branch that has nothing to pull;
// the rest of the run continues as after a pull.
func TestCheckoutSwitchToDefaultWithoutUpstream(t *testing.T) {
	for name, tc := range map[string]struct {
		key, content string
		stashes      int
	}{
		"Stash":           {"2", "a\n", 1},
		"Stash + restore": {"3", "local\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			_, clone := f.dirty(t, "r")
			gitIn(t, clone, "branch", "--unset-upstream", "main")

			m, _ := send(t, f.asked(t), runes(tc.key))
			if want := "updated · branch has no upstream"; !strings.Contains(m.View(), want) {
				t.Errorf("view does not contain %q:\n%s", want, m.View())
			}
			if b := branchOf(t, clone); b != "main" {
				t.Errorf("branch = %q; want main", b)
			}
			if got := readTestFile(t, clone, "a.txt"); got != tc.content {
				t.Errorf("a.txt = %q; want %q", got, tc.content)
			}
			if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != tc.stashes {
				t.Errorf("stash list = %q; want %d entries", out, tc.stashes)
			}
		})
	}
}

// A missing remote-tracking ref does not mean that the branch is gone.
func TestCheckoutPullsWithoutRemoteTrackingRef(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, clone := f.pushed(t, "r")
	gitIn(t, clone, "config", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
	gitIn(t, clone, "update-ref", "-d", "refs/remotes/origin/feat")
	gitIn(t, remote, "checkout", "feat")
	commitRemote(t, remote)
	gitIn(t, remote, "checkout", "main")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.status() != "updated" {
		t.Fatalf("status=%q err=%v; want updated", it.status(), it.err)
	}
	if got := readTestFile(t, clone, "b.txt"); got != "b\n" {
		t.Errorf("b.txt = %q", got)
	}
}

// An upstream that is a local branch is pulled as well.
func TestCheckoutPullsLocalUpstream(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "checkout", "-b", "feat", "--track", "main")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.status() != "unchanged" {
		t.Errorf("status=%q err=%v; want unchanged", it.status(), it.err)
	}
}

// If the state of the remote is unknown or the branch is still there, a failed
// pull stays an error.
func TestCheckoutRealPullErrorsStayErrors(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, f *checkoutFixture, clone string){
		"unreachable remote": func(t *testing.T, f *checkoutFixture, clone string) {
			gitIn(t, clone, "remote", "add", "fork", "git@example.com:missing.git")
			gitIn(t, clone, "config", "branch.feat.remote", "fork")
		},
		"unknown remote": func(t *testing.T, f *checkoutFixture, clone string) {
			gitIn(t, clone, "config", "branch.feat.remote", "nope")
		},
		"detached HEAD": func(t *testing.T, f *checkoutFixture, clone string) {
			gitIn(t, clone, "checkout", "--detach")
		},
		"branch still there": func(t *testing.T, f *checkoutFixture, clone string) { f.script(t, failPull) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			_, clone := f.pushed(t, "r")
			setup(t, f, clone)

			m, _ := send(t, f.open(t), keyEnter)
			it := cv(m).item(t, "r")
			var ee *git.ExitError
			if it.status() != "Error" || !errors.As(it.err, &ee) || ee.Subcommand != "pull" {
				t.Errorf("status=%q err=%v; want an error from git pull", it.status(), it.err)
			}
			if !strings.Contains(m.View(), "1 errors/conflicts") {
				t.Errorf("expected the error in the summary:\n%s", m.View())
			}
		})
	}
}

// The check on the remote uses the same transport and token as the pull.
func TestCheckoutGoneUpstreamOverHTTPS(t *testing.T) {
	t.Setenv("CHECKOUT_CLI_TEST_TOKEN", "synth")
	f := newCheckoutFixture(t)
	url, _ := f.serveHTTPS(t, "synth")
	f.cfg.Providers[0].BaseURL = url
	clone, _ := httpsClone(t, f, url)
	gitIn(t, clone, "checkout", "-b", "feat")
	gitIn(t, clone, "config", "branch.feat.remote", "origin")
	gitIn(t, clone, "config", "branch.feat.merge", "refs/heads/feat")

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.status() != "unchanged · upstream branch is gone" {
		t.Errorf("status=%q err=%v", it.status(), it.err)
	}
}

// A conflict that is already in the repo is not hidden by the missing upstream.
func TestCheckoutConflictWithoutUpstream(t *testing.T) {
	f := newCheckoutFixture(t)
	f.remote(t, "r")
	clone := f.clone(t, "r")
	gitIn(t, clone, "checkout", "-b", "feat")
	writeTestFile(t, clone, "a.txt", "stashed\n")
	gitIn(t, clone, "stash")
	writeTestFile(t, clone, "a.txt", "own\n")
	gitIn(t, clone, "commit", "-am", "own")
	if err := f.g.StashPop(t.Context(), clone, strings.TrimSpace(gitIn(t, clone, "rev-parse", "refs/stash"))); !errors.Is(err, git.ErrConflict) {
		t.Fatalf("err = %v; want a conflict", err)
	}
	before := repoState(t, clone)

	m, _ := send(t, f.open(t), keyEnter)
	if it := cv(m).item(t, "r"); it.status() != "Conflict" {
		t.Errorf("status=%q err=%v; want Conflict", it.status(), it.err)
	}
	if after := repoState(t, clone); after != before {
		t.Errorf("the repo changed:\n%s\nbefore:\n%s", after, before)
	}
}
