//go:build linux

package git

import "golang.org/x/sys/unix"

const (
	optExited = unix.WEXITED
	optNoWait = unix.WNOWAIT
	optNoHang = unix.WNOHANG
)

// waitid ruft waitid(P_PID, pid, ...) auf. Mit optNoWait bleibt der beendete
// Kindprozess als Zombie bestehen.
func waitid(pid, options int) error {
	var info unix.Siginfo
	return unix.Waitid(unix.P_PID, pid, &info, options, nil)
}
