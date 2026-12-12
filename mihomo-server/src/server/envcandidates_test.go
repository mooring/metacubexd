package server

import (
	"path/filepath"
	"testing"
)

// Split install layout (observed 2026-12-12): exe in
// C:\programs\mxserver, data/profiles/env in %AppData%\mxserver,
// service running as LocalSystem. Env search must also try the
// parent of the -data directory, or mxserver.env is never found.
func TestEnvFileCandidatesIncludesDataParent(t *testing.T) {
	dataDir := filepath.Join(`C:\Users\moori\AppData\Roaming\mxserver`, "data")
	got := envFileCandidates("", `C:\programs\mxserver`, "", dataDir)
	want := filepath.Join(`C:\Users\moori\AppData\Roaming\mxserver`, "mxserver.env")
	found := false
	for _, p := range got {
		if p == want {
			found = true
		}
	}
	if !found {
		t.Errorf("candidates = %v, missing data-parent env %q", got, want)
	}
}
