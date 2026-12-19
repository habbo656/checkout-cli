//go:build !linux && !darwin

package git

import (
	"context"
	"os/exec"
)

// runProcess startet cmd und wartet auf das Ende. Auf Plattformen ohne
// geprüfte Prozessgruppen-Unterstützung wird nur git selbst beendet (über
// os/exec, das nur vor dem Einsammeln signalisiert), keine Hilfsprozesse.
func runProcess(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return <-done
	}
}
