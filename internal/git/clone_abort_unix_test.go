//go:build linux || darwin

package git

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// hangingSSH liefert einen Runner, dessen ssh seine Prozess-ID in pidFile
// schreibt und dann hängt: Ein Klon steht damit beim Verbindungsaufbau, den
// Ordner hat git da schon angelegt.
func hangingSSH(t *testing.T) (r *Runner, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	ssh := writeScript(t, dir, "ssh", "echo $$ > '"+pidFile+"'\nexec sleep 30")
	r = testRunner()
	r.Env = append(r.Env, "GIT_SSH_COMMAND='"+ssh+"'")
	return r, pidFile
}

// abortClone startet einen Klon nach <start>/klon, bricht ihn ab, sobald
// pidFile geschrieben ist, und liefert die Prozess-ID daraus.
func abortClone(t *testing.T, r *Runner, start, url, pidFile string) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Clone(ctx, start, "klon", url, TransportSSH, Credential{}) }()
	pid := waitForPID(t, pidFile)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("erwartet context.Canceled, bekam %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Clone kehrte nach Abbruch nicht zurück")
	}
	return pid
}

func checkMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Ordner des abgebrochenen Klons ist noch da (Lstat: %v)", err)
	}
}

// Nach einem Abbruch bleibt kein halber Klon, und der nächste Klon gelingt.
func TestCloneAbortLeavesNoDirectory(t *testing.T) {
	r, pidFile := hangingSSH(t)
	start := t.TempDir()
	pid := abortClone(t, r, start, "git@example.com:r.git", pidFile)
	waitForExit(t, pid)
	checkMissing(t, filepath.Join(start, "klon"))

	r = testRunner()
	if err := r.Clone(context.Background(), start, "klon", newRepo(t, r), TransportUnknown, Credential{}); err != nil {
		t.Errorf("Klon nach dem Abbruch: %v", err)
	}
}

// Beim Auschecken lässt git den Klon auch nach SIGTERM stehen; dann räumt
// Clone selbst auf.
func TestCloneAbortDuringCheckoutLeavesNoDirectory(t *testing.T) {
	r := testRunner()
	hooks := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "pid")
	writeScript(t, hooks, "post-checkout", "echo $$ > '"+pidFile+"'\nexec sleep 30")
	src, start := newRepo(t, r), t.TempDir()
	r.Env = append(r.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0="+hooks)
	waitForExit(t, abortClone(t, r, start, src, pidFile))
	checkMissing(t, filepath.Join(start, "klon"))
}

// Reagieren git und Helfer nicht auf SIGTERM, werden sie trotzdem beendet, und
// der Rest des Klons verschwindet.
func TestCloneAbortWhenTermIsIgnored(t *testing.T) {
	dir, start := t.TempDir(), t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	r := testRunner()
	r.Path = writeScript(t, dir, "git", `for a in "$@"; do [ "$a" = clone ] && {
  trap '' TERM
  mkdir -p klon/.git
  sleep 30 &
  echo $! > '`+pidFile+`'
  wait
}; done
exec git "$@"`)
	waitForExit(t, abortClone(t, r, start, "git@example.com:r.git", pidFile))
	checkMissing(t, filepath.Join(start, "klon"))
}

// Ein Ordner, den es vor dem Klon schon gab, wird auch beim Abbruch nie
// gelöscht.
func TestCloneAbortKeepsExistingDirectory(t *testing.T) {
	// Leerer Ordner: git klont hinein.
	r, pidFile := hangingSSH(t)
	start := t.TempDir()
	if err := os.Mkdir(filepath.Join(start, "klon"), 0o755); err != nil {
		t.Fatal(err)
	}
	abortClone(t, r, start, "git@example.com:r.git", pidFile)
	if _, err := os.Stat(filepath.Join(start, "klon")); err != nil {
		t.Errorf("vorhandener Ordner fehlt: %v", err)
	}

	// Ordner mit Inhalt, git wird während des Aufrufs abgebrochen.
	dir, start := t.TempDir(), t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	r = testRunner()
	r.Path = writeScript(t, dir, "git", `for a in "$@"; do [ "$a" = clone ] && { echo $$ > '`+pidFile+`'; exec sleep 30; }; done
exec git "$@"`)
	if err := os.Mkdir(filepath.Join(start, "klon"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(start, "klon"), "notiz.txt", "wichtig\n")
	abortClone(t, r, start, "git@example.com:r.git", pidFile)
	if b, err := os.ReadFile(filepath.Join(start, "klon", "notiz.txt")); err != nil || string(b) != "wichtig\n" {
		t.Errorf("Inhalt des vorhandenen Ordners = %q, %v", b, err)
	}
}

// Beim Abbruch kommt erst SIGTERM: git hat Zeit, selbst aufzuräumen.
func TestCancelLetsGitCleanUp(t *testing.T) {
	dir := t.TempDir()
	pidFile, cleaned := filepath.Join(dir, "pid"), filepath.Join(dir, "aufgeraeumt")
	r := testRunner()
	r.Path = writeScript(t, dir, "git", `for a in "$@"; do [ "$a" = clone ] && {
  trap 'sleep 0.2; touch "`+cleaned+`"; exit 1' TERM
  sleep 30 &
  echo $! > '`+pidFile+`'
  wait
}; done
exec git "$@"`)
	waitForExit(t, abortClone(t, r, t.TempDir(), "git@example.com:r.git", pidFile))
	if _, err := os.Stat(cleaned); err != nil {
		t.Errorf("git konnte nach dem Abbruch nicht aufräumen: %v", err)
	}
}
