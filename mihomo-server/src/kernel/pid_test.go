package kernel

import (
	"os"
	"testing"
)

func TestPidAlive(t *testing.T) {
	if !PidAlive(os.Getpid()) {
		t.Error("own pid should be alive")
	}
	if PidAlive(0) || PidAlive(-1) {
		t.Error("non-positive pid must not be alive")
	}
	// A pid far beyond any plausible pid_max.
	if PidAlive(1 << 30) {
		t.Error("bogus huge pid should not be alive")
	}
}
