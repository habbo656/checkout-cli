//go:build !linux && !darwin

package git

import (
	"context"
	"os/exec"
)

// runProcess starts cmd and waits for it to end. On platforms without verified
// support for process groups, only git itself is ended (through os/exec, which
// only signals before reaping), not its helper processes.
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
