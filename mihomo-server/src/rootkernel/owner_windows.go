//go:build windows

package rootkernel

import "os"

// ownerIsRoot: the root-kernel helper is a darwin/linux feature
// (Supported() is false on Windows), so this is never reached in
// practice; return true to keep HelperFileOK's other checks decisive.
func alreadyRoot() bool { return false }

func ownerIsRoot(fi os.FileInfo) bool { return true }
