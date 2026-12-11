//go:build !windows

package server

import (
	"fmt"
	"os"
)

// The service subcommand is Windows-only; Linux uses systemd/OpenRC
// and macOS a LaunchAgent (see make install-server).

func isWindowsService() bool { return false }

func runService() {}

func handleServiceCommand(args []string) int {
	fmt.Fprintln(os.Stderr, "service registration is only supported on Windows (Linux: systemd/OpenRC, macOS: LaunchAgent via make install-server)")
	return 2
}
