//go:build !windows

package kernel

import "syscall"

// PidAlive reports whether pid exists. A root-owned process signals
// EPERM rather than success for an unprivileged caller — that still
// proves existence, which is all the root-mode watcher needs.
func PidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// KillProcess terminates pid: SIGTERM, or SIGKILL when force is set.
func KillProcess(pid int, force bool) error {
	if force {
		return syscall.Kill(pid, syscall.SIGKILL)
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}
