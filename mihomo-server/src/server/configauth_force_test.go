package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mxserver/src/kernel"
)

// Core restart must ALWAYS leave config.yaml's secret equal to the
// mxserver.env secret, whatever path the render took.
func TestEnsureConfigAuthForcesEnvSecret(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("external-controller: 127.0.0.1:9090\nsecret: stale\nrules: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		cfg:    Config{APIAddr: "0.0.0.0:9090", Secret: "env-secret"},
		kernel: kernel.New("", dir, cfgPath, filepath.Join(dir, "mihomo.log"), "0.0.0.0:9090", "env-secret"),
	}
	s.ensureConfigAuth()
	b, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(b), "secret: env-secret") {
		t.Errorf("secret not forced:\n%s", b)
	}
	if !strings.Contains(string(b), "external-controller: 0.0.0.0:9090") {
		t.Errorf("controller not forced:\n%s", b)
	}
	// Idempotent: second call leaves file untouched content-wise.
	s.ensureConfigAuth()
	b2, _ := os.ReadFile(cfgPath)
	if string(b) != string(b2) {
		t.Errorf("ensureConfigAuth not idempotent:\n%s\n---\n%s", b, b2)
	}
}
