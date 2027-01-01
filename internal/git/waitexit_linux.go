//go:build linux

package git

import "golang.org/x/sys/unix"

const (
	optExited = unix.WEXITED
	optNoWait = unix.WNOWAIT
	optNoHang = unix.WNOHANG
)

// waitid calls waitid(P_PID, pid, ...). With optNoWait the ended child process
// remains as a zombie.
func waitid(pid, options int) error {
	var info unix.Siginfo
	return unix.Waitid(unix.P_PID, pid, &info, options, nil)
}
