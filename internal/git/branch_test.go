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
	mustRun(t, r, clone, "branch", "alt")

	got, err := r.Branches(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"alt", "feature/x", "main"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; erwartet %v", got, want)
	}
}

func TestBranchesOnlyLocal(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	remote, clone := newClone(t, r)
	mustRun(t, r, remote, "branch", "nur-remote")
	if err := r.Fetch(ctx, clone, TransportUnknown, Credential{}); err != nil {
		t.Fatal(err)
	}

	got, err := r.Branches(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"main"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; erwartet %v", got, want)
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
		t.Errorf("Branches = %v; erwartet %v", got, want)
	}
}

func TestBranchesNoRepoIsError(t *testing.T) {
	r := updateRunner()
	if _, err := r.Branches(context.Background(), t.TempDir()); err == nil {
		t.Fatal("Fehler erwartet")
	}
}

func TestDeleteBranchMerged(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "branch", "gemergt")

	if err := r.DeleteBranch(ctx, clone, "gemergt"); err != nil {
		t.Fatal(err)
	}
	got, _ := r.Branches(ctx, clone)
	if want := []string{"main"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; erwartet %v", got, want)
	}
}

func TestDeleteBranchNotMerged(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)
	mustRun(t, r, clone, "checkout", "-b", "ungemergt")
	commitFile(t, r, clone, "u.txt", "u\n")
	mustRun(t, r, clone, "checkout", "main")

	err := r.DeleteBranch(ctx, clone, "ungemergt")
	if !errors.Is(err, ErrNotMerged) {
		t.Fatalf("erwartet ErrNotMerged, bekam %v", err)
	}
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Subcommand != "branch" {
		t.Errorf("erwartet umhüllten *ExitError für branch, bekam %v", err)
	}
	got, _ := r.Branches(ctx, clone)
	if want := []string{"main", "ungemergt"}; !slices.Equal(got, want) {
		t.Errorf("Branches = %v; der Branch muss bleiben, erwartet %v", got, want)
	}
}

func TestDeleteBranchOtherErrors(t *testing.T) {
	r := updateRunner()
	ctx := context.Background()
	_, clone := newClone(t, r)

	for name, branch := range map[string]string{"ausgecheckt": "main", "unbekannt": "gibt-es-nicht"} {
		err := r.DeleteBranch(ctx, clone, branch)
		var ee *ExitError
		if err == nil || errors.Is(err, ErrNotMerged) || !errors.As(err, &ee) {
			t.Errorf("%s: erwartet *ExitError ohne ErrNotMerged, bekam %v", name, err)
		}
	}
}

// Trägt ein Tag den Namen eines Branches, kürzt git den Branch zu
// "heads/<name>". Die Branch-Namen müssen trotzdem ohne Präfix kommen.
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
		t.Errorf("Branches = %v; erwartet %v", got, want)
	}
	if b, err := r.CurrentBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("CurrentBranch = %q, %v; erwartet main", b, err)
	}
	if b, err := r.DefaultBranch(ctx, clone); err != nil || b != "main" {
		t.Errorf("DefaultBranch = %q, %v; erwartet main", b, err)
	}
}
