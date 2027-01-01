//go:build linux || darwin

package git

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// termGrace is the time git and its helper processes have to clean up after an
// abort (SIGTERM) before they are killed with SIGKILL.
const termGrace = 2 * time.Second

// beforeGroupKill is called immediately before every signal to the process
// group. Tests use it to check that git has not been reaped at that point.
var beforeGroupKill = func(pid int) {}

// signalProcessGroup sends sig to all processes of the group whose leader is
// git with the process ID pid. Callers must make sure that git has not been
// reaped yet: as long as the leader exists as a zombie, the group ID stays
// reserved and cannot be reused by an unrelated process. Errors (e.g. an empty
// group) do not matter.
func signalProcessGroup(pid int, sig syscall.Signal) {
	beforeGroupKill(pid)
	_ = syscall.Kill(-pid, sig)
}

// runProcess starts cmd and waits for it to end. git runs in its own session
// (Setsid): on an abort the whole process group is ended (git starts helper
// processes such as ssh or git-remote-https), and without a controlling
// terminal these cannot disturb the TUI with password or host key prompts.
//
// The process group is only signalled as long as git has not been reaped:
//
//  1. Wait for git to end without reaping it (waitid with WNOWAIT). If ctx is
//     cancelled before that, the group first gets SIGTERM, so that git can
//     clean up (partial clone, lock files), and SIGKILL after termGrace. git
//     has not been reaped at that point either.
//  2. After that (git is a zombie, the group ID is ours), kill the group with
//     SIGKILL, so that helpers that keep a pipe open end as well.
//  3. Only then call cmd.Wait, which reaps git.
//
// cmd must not be created with exec.CommandContext, because its cancellation
// would send signals independently of this.
func runProcess(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid

	var waitErr error
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		waitErr = waitExit(pid)
	}()

	select {
	case <-exited:
	case <-ctx.Done():
		// git is guaranteed not to have been reaped here (that only happens in
		// cmd.Wait below).
		signalProcessGroup(pid, syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(termGrace):
			signalProcessGroup(pid, syscall.SIGKILL)
			<-exited
		}
	}

	if waitErr != nil {
		// The end of git could not be observed reliably. In that case no more
		// signals to the group, only through os/exec (which signals only git
		// itself and only before reaping).
		return waitOrKill(ctx, cmd)
	}
	signalProcessGroup(pid, syscall.SIGKILL)
	return cmd.Wait()
}

// waitExit waits until the child process pid has ended, without reaping it.
func waitExit(pid int) error {
	for {
		err := waitid(pid, optExited|optNoWait)
		if err != syscall.EINTR {
			return err
		}
	}
}

func waitOrKill(ctx context.Context, cmd *exec.Cmd) error {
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
