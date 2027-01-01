package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// emptyRemote legt ein Remote ohne Commits (HEAD auf main) samt Klon an und
// trägt es in die Repo-Liste ein.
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

// runAll öffnet die Ansicht und aktualisiert alle Einträge, mit toDefault bei
// eingeschaltetem Wechsel auf den Default-Branch.
func (f *checkoutFixture) runAll(t *testing.T, toDefault bool) *checkoutView {
	t.Helper()
	if toDefault {
		return cv(f.asked(t))
	}
	m, _ := send(t, f.open(t), keyEnter)
	return cv(m)
}

// Ein leeres Repo bleibt „unchanged“, bis das Remote seinen ersten Commit hat.
func TestCheckoutEmptyRepo(t *testing.T) {
	for name, toDefault := range map[string]bool{"ohne Wechsel": false, "mit Wechsel": true} {
		t.Run(name, func(t *testing.T) {
			f := newCheckoutFixture(t)
			remote, clone := f.emptyRemote(t, "r")

			if it := f.runAll(t, toDefault).item(t, "r"); it.state != stateDone || it.out != outUnchanged {
				t.Fatalf("state=%v out=%v err=%v; erwartet unverändert", it.state, it.out, it.err)
			}

			commitRemote(t, remote)
			if it := f.runAll(t, toDefault).item(t, "r"); it.state != stateDone || it.out != outUpdated {
				t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
			}
			if got, want := gitIn(t, clone, "rev-parse", "HEAD"), gitIn(t, remote, "rev-parse", "HEAD"); got != want {
				t.Errorf("HEAD = %q; erwartet %q", got, want)
			}
		})
	}
}

// Der erste Commit kann auf einem anderen Branch liegen als dem, auf dem der
// leere Klon steht.
func TestCheckoutEmptyRepoFirstCommitOnOtherBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, clone := f.emptyRemote(t, "r")
	gitIn(t, remote, "symbolic-ref", "HEAD", "refs/heads/trunk")
	commitRemote(t, remote)

	if it := f.runAll(t, false).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if b := branchOf(t, clone); b != "trunk" {
		t.Errorf("Branch = %q; erwartet trunk", b)
	}
}

// Gibt es den Branch des leeren Klons im Remote, bleibt das Repo darauf, auch
// wenn der Default-Branch ein anderer ist.
func TestCheckoutEmptyRepoKeepsExistingBranch(t *testing.T) {
	f := newCheckoutFixture(t)
	remote, clone := f.emptyRemote(t, "r")
	commitRemote(t, remote)
	gitIn(t, remote, "checkout", "-b", "develop")

	if it := f.runAll(t, false).item(t, "r"); it.state != stateDone || it.out != outUpdated {
		t.Fatalf("state=%v out=%v err=%v; erwartet aktualisiert", it.state, it.out, it.err)
	}
	if b := branchOf(t, clone); b != "main" {
		t.Errorf("Branch = %q; erwartet main", b)
	}
}

// Andere Fehler beim Ermitteln des Default-Branches bleiben sichtbar.
func TestCheckoutReportsOtherSetHeadErrors(t *testing.T) {
	f := newCheckoutFixture(t)
	remote := f.remote(t, "r")
	f.clone(t, "r")
	gitIn(t, remote, "symbolic-ref", "HEAD", "refs/heads/gibt-es-nicht")

	if it := f.runAll(t, false).item(t, "r"); it.state != stateFailed || !strings.Contains(it.err.Error(), "git remote failed") {
		t.Errorf("state=%v err=%v; erwartet Fehler von git remote", it.state, it.err)
	}
}
