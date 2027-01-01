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

// hangingSSH returns a Runner whose ssh writes its process ID to pidFile and
// then hangs: a clone is then stuck while connecting, and git has already
// created the directory at that point.
func hangingSSH(t *testing.T) (r *Runner, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	ssh := writeScript(t, dir, "ssh", "echo $$ > '"+pidFile+"'\nexec sleep 30")
	r = testRunner()
	r.Env = append(r.Env, "GIT_SSH_COMMAND='"+ssh+"'")
	return r, pidFile
}

// abortClone starts a clone to <start>/cloned, aborts it as soon as pidFile is
// written, and returns the process ID from it.
func abortClone(t *testing.T, r *Runner, start, url, pidFile string) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Clone(ctx, start, "cloned", url, TransportSSH, Credential{}) }()
	pid := waitForPID(t, pidFile)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("want context.Canceled, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Clone did not return after the abort")
	}
	return pid
}

func checkMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the directory of the aborted clone is still there (Lstat: %v)", err)
	}
}

// After an abort no partial clone remains, and the next clone succeeds.
func TestCloneAbortLeavesNoDirectory(t *testing.T) {
	r, pidFile := hangingSSH(t)
	start := t.TempDir()
	pid := abortClone(t, r, start, "git@example.com:r.git", pidFile)
	waitForExit(t, pid)
	checkMissing(t, filepath.Join(start, "cloned"))

	r = testRunner()
	if err := r.Clone(context.Background(), start, "cloned", newRepo(t, r), TransportUnknown, Credential{}); err != nil {
		t.Errorf("clone after the abort: %v", err)
	}
}

// During checkout git leaves the clone in place even after SIGTERM; then Clone
// cleans up itself.
func TestCloneAbortDuringCheckoutLeavesNoDirectory(t *testing.T) {
	r := testRunner()
	hooks := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "pid")
	writeScript(t, hooks, "post-checkout", "echo $$ > '"+pidFile+"'\nexec sleep 30")
	src, start := newRepo(t, r), t.TempDir()
	r.Env = append(r.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0="+hooks)
	waitForExit(t, abortClone(t, r, start, src, pidFile))
	checkMissing(t, filepath.Join(start, "cloned"))
}

// If git and its helpers do not react to SIGTERM, they are ended anyway, and
// the remains of the clone disappear.
func TestCloneAbortWhenTermIsIgnored(t *testing.T) {
	dir, start := t.TempDir(), t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	r := testRunner()
	r.Path = writeScript(t, dir, "git", `for a in "$@"; do [ "$a" = clone ] && {
  trap '' TERM
  mkdir -p cloned/.git
  sleep 30 &
  echo $! > '`+pidFile+`'
  wait
}; done
exec git "$@"`)
	waitForExit(t, abortClone(t, r, start, "git@example.com:r.git", pidFile))
	checkMissing(t, filepath.Join(start, "cloned"))
}

// A directory that existed before the clone is never deleted, not even on an
// abort.
func TestCloneAbortKeepsExistingDirectory(t *testing.T) {
	// Empty directory: git clones into it.
	r, pidFile := hangingSSH(t)
	start := t.TempDir()
	if err := os.Mkdir(filepath.Join(start, "cloned"), 0o755); err != nil {
		t.Fatal(err)
	}
	abortClone(t, r, start, "git@example.com:r.git", pidFile)
	if _, err := os.Stat(filepath.Join(start, "cloned")); err != nil {
		t.Errorf("existing directory is missing: %v", err)
	}

	// Directory with content, git is aborted during the call.
	dir, start := t.TempDir(), t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	r = testRunner()
	r.Path = writeScript(t, dir, "git", `for a in "$@"; do [ "$a" = clone ] && { echo $$ > '`+pidFile+`'; exec sleep 30; }; done
exec git "$@"`)
	if err := os.Mkdir(filepath.Join(start, "cloned"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(start, "cloned"), "note.txt", "important\n")
	abortClone(t, r, start, "git@example.com:r.git", pidFile)
	if b, err := os.ReadFile(filepath.Join(start, "cloned", "note.txt")); err != nil || string(b) != "important\n" {
		t.Errorf("content of the existing directory = %q, %v", b, err)
	}
}

// On an abort SIGTERM comes first: git has time to clean up itself.
func TestCancelLetsGitCleanUp(t *testing.T) {
	dir := t.TempDir()
	pidFile, cleaned := filepath.Join(dir, "pid"), filepath.Join(dir, "cleaned-up")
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
		t.Errorf("git could not clean up after the abort: %v", err)
	}
}
