//go:build darwin

package git

import (
	"syscall"
	"unsafe"
)

const (
	optExited = 0x4  // WEXITED
	optNoWait = 0x20 // WNOWAIT
	optNoHang = 0x1  // WNOHANG

	sysWaitid = 173 // SYS_waitid
	pPID      = 1   // P_PID
)

// waitid ruft waitid(P_PID, pid, ...) auf. golang.org/x/sys/unix stellt es
// unter macOS nicht bereit. Mit optNoWait bleibt der beendete Kindprozess als
// Zombie bestehen.
func waitid(pid, options int) error {
	var info [128]byte // siginfo_t (104 Bytes)
	_, _, errno := syscall.Syscall6(sysWaitid, pPID, uintptr(pid), uintptr(unsafe.Pointer(&info[0])), uintptr(options), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
