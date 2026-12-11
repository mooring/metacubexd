//go:build windows

package kernel

import (
	"os"
	"syscall"
	"unsafe"
)

// Windows has no signals; process existence/termination goes
// through kernel32 directly (stdlib lazy DLLs, no extra dependency).

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess        = kernel32.NewProc("OpenProcess")
	procGetExitCodeProcess = kernel32.NewProc("GetExitCodeProcess")
	procCloseHandle        = kernel32.NewProc("CloseHandle")
)

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259 // STILL_ACTIVE
)

// PidAlive reports whether pid exists and is still running.
func PidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h) //nolint:errcheck
	var code uint32
	r, _, _ := procGetExitCodeProcess.Call(h, uintptr(unsafe.Pointer(&code)))
	return r != 0 && code == stillActive
}

// KillProcess terminates pid. Windows has no graceful signal for
// console processes we did not spawn a console for, so both modes
// terminate; force is accepted for signature parity with Unix.
func KillProcess(pid int, force bool) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
