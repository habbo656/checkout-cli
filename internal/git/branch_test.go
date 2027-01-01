package git

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestBranches(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "branch", "feature/x")
	mustRun(t, r, clone, "branch", "archive")

	got, err := r.Branches(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"archive", "feature/x", "main"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; want %v", got, want)
	}
}

func TestBranchesOnlyLocal(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	mustRun(t, r, remote, "branch", "remote-only")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}

	got, err := r.Branches(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"main"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; want %v", got, want)
	}
}

func TestBranchesDetachedHEAD(t *testing.T) {
	r := updateRunner()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "--detach")

	got, err := r.Branches(context.Background(), clone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"main"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; want %v", got, want)
	}
}

func TestBranchesNoRepoIsError(t *testing.T) {
	r := updateRunner()
	if _, err := r.Branches(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestDeleteBranchMerged(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "branch", "merged")

	if err := r.DeleteBranch(ctx, clone, "merged"); err != nil {
		t.Fatal(err)
	}
	got, _ := r.Branches(ctx, clone)
	if want := []string{"main"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; want %v", got, want)
	}
}

func TestDeleteBranchNotMerged(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "unmerged")
	commitFile(t, r, clone, "u.txt", "u\n")
	mustRun(t, r, clone, "checkout", "main")

	err := r.DeleteBranch(ctx, clone, "unmerged")
	if !errors.Is(err, ErrNotMerged) {
		t.Fatalf("want ErrNotMerged, got %v", err)
	}
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Subcommand != "branch" {
		t.Errorf("want a wrapped *ExitError for branch, got %v", err)
	}
	got, _ := r.Branches(ctx, clone)
	if want := []string{"main", "unmerged"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; the branch must be kept, want %v", got, want)
	}
}

func TestDeleteBranchOtherErrors(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)

	for name, branch := range map[string]string{"checked out": "main", "unknown": "does-not-exist"} {
		err := r.DeleteBranch(ctx, clone, branch)
		var ee *ExitError
		if err == nil || errors.Is(err, ErrNotMerged) || !errors.As(err, &ee) {
			t.Errorf("%s: want *ExitError without ErrNotMerged, got %v", name, err)
		}
	}
}

// If a tag has the name of a branch, git shortens the branch to "heads/<name>".
// The branch names must still come without the prefix.
func TestBranchNamesWithTagOfSameName(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "branch", "rel")
	for _, tag := range []string{"rel", "main", "origin/main"} {
		mustRun(t, r, clone, "tag", tag)
	}

	got, err := r.Branches(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"main", "rel"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; want %v", got, want)
	}
	if b, err := r.CurrentBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("CurrentBranch = %q, %v; want main", b, err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("DefaultBranch = %q, %v; want main", b, err)
	}
}
