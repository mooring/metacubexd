package server

import (
	"os"
	"path/filepath"
	"testing"
)

// mxserver.env must win over inherited process environment: on
// Windows a stale CLASH_SECRET in the machine/user environment
// (inherited by the LocalSystem service) shadowed the env file, so
// restarts kept using the old secret and config.yaml never synced
// (observed 2026-12-12).
func TestLoadEnvFileOverridesInheritedEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "mxserver.env")
	if err := os.WriteFile(envPath, []byte("CLASH_SECRET=from-file\nCONTROL_TOKEN=tok-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLASH_SECRET", "from-inherited-env")
	t.Setenv("CONTROL_TOKEN", "tok-inherited")
	if got := loadEnvFile(envPath); got != envPath {
		t.Fatalf("loadEnvFile = %q, want %q", got, envPath)
	}
	if os.Getenv("CLASH_SECRET") != "from-file" {
		t.Errorf("CLASH_SECRET = %q, env file must win", os.Getenv("CLASH_SECRET"))
	}
	if os.Getenv("CONTROL_TOKEN") != "tok-file" {
		t.Errorf("CONTROL_TOKEN = %q, env file must win", os.Getenv("CONTROL_TOKEN"))
	}
}
