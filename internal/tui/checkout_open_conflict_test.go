package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// conflicting creates a repo (see dirty) in which "Stash + restore" leads to a
// conflict.
func (f *checkoutFixture) conflicting(t *testing.T, name string) (clone string) {
	t.Helper()
	remote, clone := f.dirty(t, name)
	writeTestFile(t, remote, "a.txt", "remote\n")
	gitIn(t, remote, "commit", "-am", "a")
	return clone
}

// checkConflictLeft checks that the conflict and the stash are still in clone.
func checkConflictLeft(t *testing.T, clone string) {
	t.Helper()
	if out := gitIn(t, clone, "status", "--porcelain", "--untracked-files=no"); out != "UU a.txt\n" {
		t.Errorf("the conflict must stay: %q", out)
	}
	if out := gitIn(t, clone, "stash", "list"); strings.Count(out, "\n") != 1 {
		t.Errorf("the stash must be kept: %q", out)
	}
}

// checkStaysOnConflict checks that the view is open in its aborted state with
// the cursor on the conflict of entry name, and that the next Esc leaves it.
func checkStaysOnConflict(t *testing.T, m tea.Model, name string) {
	t.Helper()
	if !inSubview(m) {
		t.Fatal("the view must stay open")
	}
	v := cv(m)
	if it := v.items[v.cursor]; it.entry.Dir != name || it.status() != "Conflict" {
		t.Errorf("cursor on %s with %q; want %s with a conflict", it.entry.Dir, it.status(), name)
	}
	if view := m.View(); !strings.Contains(view, "Aborted: ") || !strings.Contains(view, "restoring the stash") {
		t.Errorf("expected the aborted state with the message:\n%s", view)
	}
	if m, _ = send(t, m, keyEsc); inSubview(m) {
		t.Error("the next Esc leaves the view")
	}
}

// The user aborts while another repo is in progress and a question about a
// conflict that was never visible is waiting.
func TestCheckoutStopShowsWaitingConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	clone := f.conflicting(t, "r1")
	f.dirty(t, "r2")
	m := answerFor(t, f.asked(t), "r1", "3")
	m, work := m.Update(runes("4")) // r2 is in progress
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	if !inSubview(m) {
		t.Fatal("the view must wait for the step in progress")
	}
	m, _ = send(t, m, work())
	checkStaysOnConflict(t, m, "r1")
	checkConflictLeft(t, clone)
}

// The work ends while the question Continue / Abort is open.
func TestCheckoutStopAfterWorkEndedShowsWaitingConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	clone := f.conflicting(t, "r1")
	f.dirty(t, "r2")
	m := answerFor(t, f.asked(t), "r1", "3")
	m, work := m.Update(runes("4"))
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, work())
	m, _ = send(t, m, runes("2"))
	checkStaysOnConflict(t, m, "r1")
	checkConflictLeft(t, clone)
}

// A conflict that was already answered does not take the cursor from the one
// whose question was dropped.
func TestCheckoutStopPrefersDroppedConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	c1, c2 := f.conflicting(t, "r1"), f.conflicting(t, "r2")
	f.dirty(t, "r3")
	m := answerFor(t, f.asked(t), "r1", "3")
	m = answerFor(t, m, "r2", "3")
	m, work := m.Update(runes("4")) // r3 is in progress
	m = answerFor(t, m, "r1", "1")
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	m, _ = send(t, m, work())
	checkStaysOnConflict(t, m, "r2")
	checkConflictLeft(t, c1)
	checkConflictLeft(t, c2)
}

// Without an open question about a conflict the abort closes the view, also if
// questions about local changes are waiting or a conflict was answered before.
func TestCheckoutStopWithoutOpenConflictLeaves(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprintf("work ended %v", ended), func(t *testing.T) {
			f := newCheckoutFixture(t)
			clone := f.conflicting(t, "r1")
			for _, n := range []string{"r2", "r3", "r4"} {
				f.dirty(t, n)
			}
			m := answerFor(t, f.asked(t), "r1", "3")
			m = answerFor(t, m, "r2", "1")
			m, work := m.Update(runes("4")) // r3 is in progress
			m, _ = send(t, m, runes("1"))   // r4: Skip
			m = answerFor(t, m, "r1", "1")
			m, _ = send(t, m, keyEsc)
			if ended {
				m, _ = send(t, m, work())
				m, _ = send(t, m, runes("2"))
			} else {
				m, _ = send(t, m, runes("2"))
				m, _ = send(t, m, work())
			}
			if inSubview(m) {
				t.Errorf("the view should close:\n%s", m.View())
			}
			checkConflictLeft(t, clone)
		})
	}
	t.Run("local changes", func(t *testing.T) {
		f := newCheckoutFixture(t)
		for _, n := range []string{"r1", "r2", "r3"} {
			f.dirty(t, n)
		}
		m, work := f.asked(t).Update(runes("4")) // r2 and r3 are waiting
		m, _ = send(t, m, keyEsc)
		m, _ = send(t, m, runes("2"))
		if m, _ = send(t, m, work()); inSubview(m) {
			t.Errorf("the view should close:\n%s", m.View())
		}
	})
}

// Esc on a question while nothing is running does not hide a conflict whose
// question waits behind it.
func TestCheckoutEscShowsWaitingConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	clone := f.conflicting(t, "r1")
	f.dirty(t, "r2")
	m := answerFor(t, f.asked(t), "r1", "3")
	m, _ = send(t, m, keyEsc)
	checkStaysOnConflict(t, m, "r1")
	checkConflictLeft(t, clone)
}

// If the visible question is about a conflict too, the cursor goes to the one
// the user has not seen yet.
func TestCheckoutEscOnConflictShowsWaitingConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	c1, c2 := f.conflicting(t, "r1"), f.conflicting(t, "r2")
	m := answerFor(t, f.asked(t), "r1", "3")
	m = answerFor(t, m, "r2", "3")
	m, _ = send(t, m, keyEsc)
	checkStaysOnConflict(t, m, "r2")
	checkConflictLeft(t, c1)
	checkConflictLeft(t, c2)
}

// Esc leaves at once if no question about a conflict waits behind the visible
// one.
func TestCheckoutEscWithoutWaitingConflictLeaves(t *testing.T) {
	t.Run("local changes", func(t *testing.T) {
		f := newCheckoutFixture(t)
		f.dirty(t, "r1")
		f.dirty(t, "r2")
		if m, _ := send(t, f.asked(t), keyEsc); inSubview(m) {
			t.Error("Esc should leave the view")
		}
	})
	t.Run("visible conflict", func(t *testing.T) {
		f := newCheckoutFixture(t)
		m, clone := f.conflicted(t, "r")
		if m, _ = send(t, m, keyEsc); inSubview(m) {
			t.Error("Esc should leave the view")
		}
		checkConflictLeft(t, clone)
	})
}

// quitNotes presses Ctrl+C and returns what Run prints afterwards.
func quitNotes(t *testing.T, m tea.Model) []string {
	t.Helper()
	m, quit := send(t, m, keyCtrlC)
	if !quit {
		t.Fatal("Ctrl+C should quit")
	}
	return m.(model).active.(waiter).Wait()
}

func checkNotes(t *testing.T, notes []string, repos ...string) {
	t.Helper()
	if len(notes) != len(repos) {
		t.Fatalf("notes = %q; want one each for %q", notes, repos)
	}
	for i, r := range repos {
		for _, want := range []string{r + ": ", "the conflict stays in place", "the changes are still in the stash"} {
			if !strings.Contains(notes[i], want) {
				t.Errorf("note %q does not contain %q", notes[i], want)
			}
		}
	}
}

// Ctrl+C notes the visible and the waiting questions about a conflict, but not
// the answered ones.
func TestCheckoutQuitNotesOpenConflicts(t *testing.T) {
	f := newCheckoutFixture(t)
	var clones []string
	for _, n := range []string{"r1", "r2", "r3"} {
		clones = append(clones, f.conflicting(t, n))
	}
	m := f.asked(t)
	for _, n := range []string{"r1", "r2", "r3"} {
		m = answerFor(t, m, n, "3")
	}
	m = answerFor(t, m, "r1", "1")
	checkNotes(t, quitNotes(t, m), "grp/r2", "grp/r3")
	for _, c := range clones {
		checkConflictLeft(t, c)
	}
}

// The result of a step can still be on its way to the view when the user
// presses Ctrl+C. Whether the step ends before or after that, and whether its
// result still arrives or not, there is exactly one note.
func TestCheckoutQuitNotesConflictInFlight(t *testing.T) {
	for _, tc := range []struct{ endsFirst, arrives bool }{{true, false}, {true, true}, {false, false}, {false, true}} {
		t.Run(fmt.Sprintf("%+v", tc), func(t *testing.T) {
			f := newCheckoutFixture(t)
			clone := f.conflicting(t, "r")
			m, done := startStashPop(t, f)
			var msg tea.Msg
			if tc.endsFirst {
				msg = <-done
			}
			m, _ = m.Update(keyCtrlC)
			if !tc.endsFirst {
				msg = <-done
			}
			if tc.arrives {
				m, _ = m.Update(msg)
			}
			checkNotes(t, m.(model).active.(waiter).Wait(), "grp/r")
			checkConflictLeft(t, clone)
		})
	}
}

// Ctrl+C while the abort still waits for other work: the view had no chance to
// show the dropped question. Once it has, there is no note any more.
func TestCheckoutQuitNotesDroppedConflict(t *testing.T) {
	f := newCheckoutFixture(t)
	clone := f.conflicting(t, "r1")
	f.dirty(t, "r2")
	m := answerFor(t, f.asked(t), "r1", "3")
	m, work := m.Update(runes("4")) // r2 is in progress
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	checkNotes(t, cv(m).Wait(), "grp/r1")
	m, _ = send(t, m, work())
	checkNotes(t, quitNotes(t, m))
	checkConflictLeft(t, clone)
}

// A conflict whose "Discard + report" is still in progress has been answered:
// it neither keeps the view open nor is it noted after Ctrl+C.
func TestCheckoutLeaveDuringDiscard(t *testing.T) {
	t.Run("abort", func(t *testing.T) {
		f := newCheckoutFixture(t)
		m, _ := f.conflicted(t, "r")
		m, discard := m.Update(runes("2"))
		m, _ = send(t, m, keyEsc)
		m, _ = send(t, m, runes("2"))
		if m, _ = send(t, m, discard()); inSubview(m) {
			t.Errorf("the view should close:\n%s", m.View())
		}
	})
	t.Run("quit", func(t *testing.T) {
		f := newCheckoutFixture(t)
		m, _ := f.conflicted(t, "r")
		mark := filepath.Join(t.TempDir(), "reset")
		f.script(t, `for a in "$@"; do [ "$a" = reset ] && { touch "`+mark+`"; sleep 1; }; done`)
		m, discard := m.Update(runes("2"))
		go discard()
		waitForFile(t, mark)
		checkNotes(t, quitNotes(t, m))
	})
}

// A question that only arrives during the abort takes the cursor from a repo in
// which something else was left behind, here by a discard that failed.
func TestCheckoutStopPrefersConflictArrivingLate(t *testing.T) {
	f := newCheckoutFixture(t)
	c1, c2 := f.conflicting(t, "r1"), f.conflicting(t, "r2")
	m := answerFor(t, f.asked(t), "r1", "3")
	m, pop := m.Update(runes("3")) // r2
	m, discard := m.Update(runes("2"))
	late := pop()
	m, _ = send(t, m, keyEsc)
	m, _ = send(t, m, runes("2"))
	writeTestFile(t, c1, ".git/index.lock", "")
	m, _ = send(t, m, discard())
	m, _ = send(t, m, late)
	if it := cv(m).item(t, "r1"); it.err == nil || !strings.Contains(it.err.Error(), "discarding the conflict failed") {
		t.Errorf("r1: %v", it.err)
	}
	checkStaysOnConflict(t, m, "r2")
	checkConflictLeft(t, c2)
}
