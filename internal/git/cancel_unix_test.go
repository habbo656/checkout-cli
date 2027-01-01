//go:build linux || darwin

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// On an abort, git's helper processes must end too, not only git.
func TestCancelKillsChildProcesses(t *testing.T) {
	r := testRunner()
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		// The alias runs in a shell that starts a child process (sleep).
		_, err := r.Run(ctx, Command{
			GlobalArgs: []string{"-c", "alias.slow=!sleep 30 & echo $! > " + pidFile + "; wait"},
			Subcommand: "slow",
		})
		done <- err
	}()

	var pid int
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(pidFile)
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			pid = n
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("child process not started")
	}

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("want context.Canceled, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the abort")
	}
	if d := time.Since(start); d > waitDelay {
		t.Errorf("the abort took %v (the pipes were not closed by themselves)", d)
	}

	// The child process must not keep running (a zombie until it is reaped is
	// fine).
	for deadline := time.Now().Add(5 * time.Second); ; {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process %d is still running", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitForPID(t *testing.T, pidFile string) int {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(pidFile)
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			return n
		}
	}
	t.Fatal("child process not started")
	return 0
}

func waitForExit(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still running", pid)
		}
	}
}

// git ends immediately, but a background process keeps stdout/stderr open. An
// abort must still end it, and Run must return quickly.
func TestCancelKillsHelperAfterGitExited(t *testing.T) {
	r := testRunner()
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := r.Run(ctx, Command{
			GlobalArgs: []string{"-c", "alias.slow=!sleep 30 & echo $! > " + pidFile},
			Subcommand: "slow",
		})
		done <- err
	}()
	pid := waitForPID(t, pidFile)

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		// git itself had already ended successfully; depending on the timing,
		// Run reports success or an abort, and both are correct.
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("want nil or context.Canceled, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the abort")
	}
	if d := time.Since(start); d >= waitDelay {
		t.Errorf("the abort took %v (WaitDelay instead of the group kill)", d)
	}
	waitForExit(t, pid)
}

// Even without an abort, no helper of the process group remains after Run.
func TestHelperIsKilledAfterRun(t *testing.T) {
	r := testRunner()
	pidFile := filepath.Join(t.TempDir(), "pid")
	_, _ = r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", "alias.slow=!sleep 30 & echo $! > " + pidFile},
		Subcommand: "slow",
	})
	waitForExit(t, waitForPID(t, pidFile))
}

// signalCheck records for every signal to the process group whether git still
// exists at that point (as a zombie, that is, not reaped).
type signalCheck struct {
	mu     sync.Mutex
	calls  int
	reaped []int
}

func hookGroupKill(t *testing.T) *signalCheck {
	t.Helper()
	sc := &signalCheck{}
	orig := beforeGroupKill
	beforeGroupKill = func(pid int) {
		// waitid with WNOWAIT|WNOHANG returns ECHILD if git has already been
		// reaped (then the group ID was no longer ours).
		err := waitid(pid, optExited|optNoWait|optNoHang)
		sc.mu.Lock()
		defer sc.mu.Unlock()
		sc.calls++
		if errors.Is(err, syscall.ECHILD) {
			sc.reaped = append(sc.reaped, pid)
		}
	}
	t.Cleanup(func() { beforeGroupKill = orig })
	return sc
}

// After a successful Run, no signal may go to the group ID (which is free now)
// any more; before that it is signalled exactly once, as long as git has not
// been reaped.
func TestGroupSignalOnlyBeforeReap(t *testing.T) {
	sc := hookGroupKill(t)
	r := testRunner()
	dir := newRepo(t, r)
	mustRun(t, r, dir, "status")
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.calls == 0 {
		t.Fatal("the group was never signalled (cleanup is missing)")
	}
	if len(sc.reaped) != 0 {
		t.Errorf("signal to the group after git was reaped: %v", sc.reaped)
	}
}

func TestGroupSignalOnlyBeforeReapOnCancelAndFailure(t *testing.T) {
	sc := hookGroupKill(t)
	r := testRunner()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := r.Run(ctx, Command{GlobalArgs: []string{"-c", "alias.slow=!sleep 30"}, Subcommand: "slow"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
	_, _ = r.Run(context.Background(), Command{Dir: t.TempDir(), GlobalArgs: []string{"--git-dir", "does-not-exist"}, Subcommand: "status"})

	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.calls < 2 || len(sc.reaped) != 0 {
		t.Errorf("calls = %d, signalled after reaping: %v", sc.calls, sc.reaped)
	}
}
