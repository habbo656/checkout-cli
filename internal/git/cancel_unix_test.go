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

// Beim Abbruch müssen auch die Hilfsprozesse von git enden, nicht nur git.
func TestCancelKillsChildProcesses(t *testing.T) {
	r := testRunner()
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		// Der Alias läuft in einer Shell, die einen Kindprozess (sleep) startet.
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
		t.Fatal("Kindprozess nicht gestartet")
	}

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("erwartet context.Canceled, bekam %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run kehrte nach Abbruch nicht zurück")
	}
	if d := time.Since(start); d > waitDelay {
		t.Errorf("Abbruch dauerte %v (Pipes wurden nicht von selbst geschlossen)", d)
	}

	// Der Kindprozess darf nicht weiterlaufen (Zombie bis zum Einsammeln ist ok).
	for deadline := time.Now().Add(5 * time.Second); ; {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Kindprozess %d läuft noch", pid)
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
	t.Fatal("Kindprozess nicht gestartet")
	return 0
}

func waitForExit(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Prozess %d läuft noch", pid)
		}
	}
}

// git beendet sich sofort, ein Hintergrundprozess hält aber stdout/stderr
// offen. Ein Abbruch muss ihn trotzdem beenden und Run zügig zurückkehren.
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
		// git selbst war schon erfolgreich beendet; je nach Zeitpunkt meldet
		// Run Erfolg oder Abbruch, beides ist korrekt.
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("erwartet nil oder context.Canceled, bekam %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run kehrte nach Abbruch nicht zurück")
	}
	if d := time.Since(start); d >= waitDelay {
		t.Errorf("Abbruch dauerte %v (WaitDelay statt Gruppen-Kill)", d)
	}
	waitForExit(t, pid)
}

// Auch ohne Abbruch bleibt nach Run kein Helfer der Prozessgruppe übrig.
func TestHelperIsKilledAfterRun(t *testing.T) {
	r := testRunner()
	pidFile := filepath.Join(t.TempDir(), "pid")
	_, _ = r.Run(context.Background(), Command{
		GlobalArgs: []string{"-c", "alias.slow=!sleep 30 & echo $! > " + pidFile},
		Subcommand: "slow",
	})
	waitForExit(t, waitForPID(t, pidFile))
}

// signalCheck merkt sich bei jedem Signal an die Prozessgruppe, ob git zu
// diesem Zeitpunkt noch existiert (als Zombie, also nicht eingesammelt).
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
		// waitid mit WNOWAIT|WNOHANG liefert ECHILD, wenn git schon
		// eingesammelt wurde (dann gehörte die Gruppen-ID nicht mehr uns).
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

// Nach einem erfolgreichen Run darf kein Signal mehr an die (nun freie)
// Gruppen-ID gehen; vorher wird sie genau einmal signalisiert, solange git
// noch nicht eingesammelt ist.
func TestGroupSignalOnlyBeforeReap(t *testing.T) {
	sc := hookGroupKill(t)
	r := testRunner()
	dir := newRepo(t, r)
	mustRun(t, r, dir, "status")
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.calls == 0 {
		t.Fatal("Gruppe wurde nie signalisiert (Aufräumen fehlt)")
	}
	if len(sc.reaped) != 0 {
		t.Errorf("Signal an Gruppe, nachdem git eingesammelt war: %v", sc.reaped)
	}
}

func TestGroupSignalOnlyBeforeReapOnCancelAndFailure(t *testing.T) {
	sc := hookGroupKill(t)
	r := testRunner()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := r.Run(ctx, Command{GlobalArgs: []string{"-c", "alias.slow=!sleep 30"}, Subcommand: "slow"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("erwartet DeadlineExceeded, bekam %v", err)
	}
	_, _ = r.Run(context.Background(), Command{Dir: t.TempDir(), GlobalArgs: []string{"--git-dir", "gibt-es-nicht"}, Subcommand: "status"})

	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.calls < 2 || len(sc.reaped) != 0 {
		t.Errorf("Aufrufe = %d, nach dem Einsammeln signalisiert: %v", sc.calls, sc.reaped)
	}
}
