package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Windows service must be registered with an explicit -env path:
// running as LocalSystem, per-user path resolution differs from the
// installing user, and a missed env file silently turns into a
// per-run generated secret that disagrees with mxserver.env.
func TestServiceArgsIncludesEnvFile(t *testing.T) {
	base := `C:\Users\niu\AppData\Roaming\mxserver`
	joined := strings.Join(serviceArgs(base, base), " ")
	want := "-env " + filepath.Join(base, "mxserver.env")
	if !strings.Contains(joined, want) {
		t.Errorf("serviceArgs = %v, missing %q", serviceArgs(base, base), want)
	}
}

func TestEnvFileCandidatesExplicitFirst(t *testing.T) {
	got := envFileCandidates(`/explicit/mxserver.env`, `/exe`, `/cfg`)
	if len(got) == 0 || got[0] != `/explicit/mxserver.env` {
		t.Errorf("candidates = %v, explicit path must come first", got)
	}
	// No duplicates, no empty entries.
	seen := map[string]bool{}
	for _, p := range got {
		if p == "" || seen[p] {
			t.Errorf("candidates = %v, empty/duplicate entry", got)
		}
		seen[p] = true
	}
}

// Editing mxserver.env then restarting the core (not the whole
// service) must apply the new secret: refreshEnvSecrets re-reads the
// env file and reports what changed.
func TestRefreshEnvSecrets(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "mxserver.env")
	if err := os.WriteFile(envPath, []byte("CLASH_SECRET=new-secret\nCONTROL_TOKEN=new-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{EnvFile: envPath, Secret: "old-secret", Token: "old-token"}}
	changed := s.refreshEnvSecrets()
	if !changed {
		t.Error("refreshEnvSecrets = false, want true")
	}
	if s.cfg.Secret != "new-secret" || s.cfg.Token != "new-token" {
		t.Errorf("cfg after refresh = secret %q token %q", s.cfg.Secret, s.cfg.Token)
	}
	// Second refresh with no file change is a no-op.
	if s.refreshEnvSecrets() {
		t.Error("second refreshEnvSecrets = true, want false")
	}
	// Missing env file keeps current values.
	s.cfg.EnvFile = filepath.Join(dir, "nope.env")
	if s.refreshEnvSecrets() {
		t.Error("refresh with missing file = true, want false")
	}
	if s.cfg.Secret != "new-secret" {
		t.Errorf("secret changed on missing file: %q", s.cfg.Secret)
	}
}
