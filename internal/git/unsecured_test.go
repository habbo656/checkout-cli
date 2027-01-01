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

	// Ein lokaler Branch ohne eigene Commits (liegt schon im Remote) und ein
	// Stash zählen nicht.
	mustRun(t, r, clone, "branch", "gleich")
	writeFile(t, clone, "a.txt", "geändert\n")
	mustRun(t, r, clone, "stash")

	if u := unsecured(t, r, clone); u.Any() || u.Changes || len(u.Branches) != 0 {
		t.Errorf("UnsecuredWork = %+v; erwartet nichts Ungesichertes", u)
	}
}

func TestUnsecuredWorkBranchWithoutUpstream(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "neu")
	commitFile(t, r, clone, "c1.txt", "c1\n")
	commitFile(t, r, clone, "c2.txt", "c2\n")
	mustRun(t, r, clone, "checkout", "main")

	want := []UnpushedBranch{{Name: "neu", NoUpstream: true, Ahead: 2}}
	if u := unsecured(t, r, clone); u.Changes || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; erwartet Branches %+v", u, want)
	}
}

func TestUnsecuredWorkBranchWithoutUpstreamAlreadyPushedElsewhere(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "neu")
	commitFile(t, r, clone, "c1.txt", "c1\n")
	mustRun(t, r, clone, "push", "origin", "neu") // ohne -u: kein Upstream
	mustRun(t, r, clone, "checkout", "main")

	if u := unsecured(t, r, clone); u.Any() {
		t.Errorf("UnsecuredWork = %+v; erwartet nichts Ungesichertes", u)
	}
}

func TestUnsecuredWorkAheadOfUpstream(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	commitFile(t, r, clone, "c1.txt", "c1\n")
	commitFile(t, r, clone, "c2.txt", "c2\n")

	want := []UnpushedBranch{{Name: "main", Ahead: 2}}
	if u := unsecured(t, r, clone); u.Changes || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; erwartet Branches %+v", u, want)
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
		t.Errorf("UnsecuredWork = %+v; erwartet nichts Ungesichertes", u)
	}
}

func TestUnsecuredWorkUncommittedChanges(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	writeFile(t, clone, "a.txt", "geändert\n")

	if u := unsecured(t, r, clone); !u.Changes || len(u.Branches) != 0 {
		t.Errorf("UnsecuredWork = %+v; erwartet Changes", u)
	}
}

func TestUnsecuredWorkStagedChanges(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	writeFile(t, clone, "neu.txt", "neu\n")
	mustRun(t, r, clone, "add", "neu.txt")

	if u := unsecured(t, r, clone); !u.Changes {
		t.Errorf("UnsecuredWork = %+v; erwartet Changes", u)
	}
}

func TestUnsecuredWorkUntrackedFile(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	writeFile(t, clone, "untracked.txt", "x\n")

	if u := unsecured(t, r, clone); !u.Changes || len(u.Branches) != 0 {
		t.Errorf("UnsecuredWork = %+v; erwartet Changes", u)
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

	// Der Upstream ist weg, die Commits stehen nirgends mehr im Remote.
	want := []UnpushedBranch{{Name: "feature", NoUpstream: true, Ahead: 1}}
	u, err := r.UnsecuredWork(ctx, clone)
	if err != nil || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v, %v; erwartet Branches %+v", u, err, want)
	}
}

func TestUnsecuredWorkCombined(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	commitFile(t, r, clone, "c1.txt", "c1\n")
	mustRun(t, r, clone, "checkout", "-b", "neu")
	commitFile(t, r, clone, "c2.txt", "c2\n")
	writeFile(t, clone, "untracked.txt", "x\n")

	u := unsecured(t, r, clone)
	want := []UnpushedBranch{{Name: "main", Ahead: 1}, {Name: "neu", NoUpstream: true, Ahead: 2}}
	if !u.Changes || !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; erwartet Changes und Branches %+v", u, want)
	}
}

func TestUnsecuredWorkNoRepoIsError(t *testing.T) {
	r := updateRunner()
	if _, err := r.UnsecuredWork(context.Background(), t.TempDir()); err == nil {
		t.Fatal("Fehler erwartet")
	}
}

func TestUnsecuredWorkDetachedCommits(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "--detach")
	if u := unsecured(t, r, clone); u.Any() {
		t.Errorf("UnsecuredWork = %+v; ohne eigene Commits nichts erwartet", u)
	}
	commitFile(t, r, clone, "c1.txt", "c1\n")
	if u := unsecured(t, r, clone); u.Detached != 1 || !u.Any() {
		t.Errorf("UnsecuredWork = %+v; erwartet Detached 1", u)
	}
	mustRun(t, r, clone, "branch", "gesichert")
	if u := unsecured(t, r, clone); u.Detached != 0 || len(u.Branches) != 1 {
		t.Errorf("UnsecuredWork = %+v; erwartet nur den Branch", u)
	}
}

// Die Config des Nutzers darf untracked Files nicht verstecken.
func TestUnsecuredWorkIgnoresStatusConfig(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "config", "status.showUntrackedFiles", "no")
	writeFile(t, clone, "untracked.txt", "x\n")
	if u := unsecured(t, r, clone); !u.Changes {
		t.Errorf("UnsecuredWork = %+v; erwartet Changes", u)
	}
}

// Ein geerbtes GIT_DIR darf die Prüfung nicht auf ein anderes Repo lenken.
func TestUnsecuredWorkIgnoresInheritedGitDir(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	_, other := newClone(t, r)
	writeFile(t, clone, "untracked.txt", "x\n")
	t.Setenv("GIT_DIR", other+"/.git")
	t.Setenv("GIT_WORK_TREE", other)
	if u := unsecured(t, r, clone); !u.Changes {
		t.Errorf("UnsecuredWork = %+v; erwartet Changes", u)
	}
}

// Ein abgebrochener Klon (HEAD zeigt auf den Platzhalter von git) lässt sich
// prüfen, sonst könnte das Tool ihn nicht entfernen.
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
		t.Errorf("UnsecuredWork = %+v; erwartet nichts Ungesichertes", u)
	}
}

func TestUnsecuredWorkWithTagOfSameName(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "branch", "rel")
	mustRun(t, r, clone, "tag", "rel")
	mustRun(t, r, clone, "tag", "main")
	if u := unsecured(t, r, clone); u.Any() {
		t.Errorf("UnsecuredWork = %+v; erwartet nichts Ungesichertes", u)
	}

	mustRun(t, r, clone, "checkout", "rel", "--")
	commitFile(t, r, clone, "c1.txt", "c1\n")
	want := []UnpushedBranch{{Name: "rel", NoUpstream: true, Ahead: 1}}
	if u := unsecured(t, r, clone); !reflect.DeepEqual(u.Branches, want) {
		t.Errorf("UnsecuredWork = %+v; erwartet Branches %+v", u, want)
	}
}
