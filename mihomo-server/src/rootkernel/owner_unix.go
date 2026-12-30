//go:build !windows

package rootkernel

import (
	"os"
	"syscall"
)

// ownerIsRoot reports whether the file is owned by root. A stat
// shape we cannot read is treated as root-owned (the mode/existence
// checks in HelperFileOK still apply), matching the original code.
func alreadyRoot() bool { return os.Geteuid() == 0 }

func ownerIsRoot(fi os.FileInfo) bool {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Uid == 0
	}
	return true
}
