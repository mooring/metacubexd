//go:build windows

package server

import (
	"syscall"
	"unsafe"
)

// pidListeningOn finds the pid listening on a TCP port via the
// Windows IP Helper API (GetExtendedTcpTable with the owner-PID
// listener table class), checking IPv4 then IPv6. Returns 0 when
// it cannot be determined. This closes the orphan-reclaim gap on
// Windows: a mihomo left behind by a crashed/restarted mxserver
// service can now be identified and killed exactly as on Linux
// (reclaimOrphan only reaches here after the listener answered
// /version with our secret, so a foreign mihomo is never touched).

var (
	iphlpapi                = syscall.NewLazyDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
)

const (
	afInet                   = 2
	afInet6                  = 23
	tcpTableOwnerPIDListener = 3 // TCP_TABLE_OWNER_PID_LISTENER
	errorInsufficientBuffer  = 122
)

func pidListeningOn(port int) int {
	if pid := parseTCP4OwnerTable(extendedTCPTable(afInet), port); pid > 0 {
		return pid
	}
	return parseTCP6OwnerTable(extendedTCPTable(afInet6), port)
}

// extendedTCPTable returns the raw owner-PID listener table for
// the address family, or nil on error.
func extendedTCPTable(af uintptr) []byte {
	var size uint32
	// First call sizes the buffer (returns ERROR_INSUFFICIENT_BUFFER).
	procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, af, tcpTableOwnerPIDListener, 0) //nolint:errcheck
	for attempt := 0; attempt < 4 && size > 0; attempt++ {
		buf := make([]byte, size)
		r, _, _ := procGetExtendedTcpTable.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)),
			0, af, tcpTableOwnerPIDListener, 0,
		)
		if r == 0 {
			return buf
		}
		if r != errorInsufficientBuffer {
			return nil
		}
		// Table grew between calls; size now holds the new need.
	}
	return nil
}
