package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// When the active profile no longer validates, renderActive keeps the
// previous config.yaml — but its secret/external-controller must
// still be synced to mxserver.env, or the dashboard can never log in
// with the env secret (observed on Windows 2026-12-12: config.yaml
// secret frozen across service restarts, env secret rejected).
func TestSyncConfigAuth(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	orig := "mixed-port: 7897\nexternal-controller: 127.0.0.1:9090\nsecret: old-secret\nrules:\n  - MATCH,DIRECT\n"
	if err := os.WriteFile(path, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncConfigAuth(path, "0.0.0.0:9090", "new-secret"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	got := string(b)
	if !strings.Contains(got, "secret: new-secret") {
		t.Errorf("secret not synced:\n%s", got)
	}
	if !strings.Contains(got, "external-controller: 0.0.0.0:9090") {
		t.Errorf("external-controller not synced:\n%s", got)
	}
	if !strings.Contains(got, "mixed-port: 7897") || !strings.Contains(got, "- MATCH,DIRECT") {
		t.Errorf("unrelated lines damaged:\n%s", got)
	}
	if strings.Contains(got, "old-secret") {
		t.Errorf("old secret remains:\n%s", got)
	}
}

func TestSyncConfigAuthAddsMissingKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("rules:\n  - MATCH,DIRECT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncConfigAuth(path, "0.0.0.0:9090", "s3cret"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "secret: s3cret") ||
		!strings.Contains(string(b), "external-controller: 0.0.0.0:9090") {
		t.Errorf("missing keys not added:\n%s", b)
	}
}
