package util

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Secret-bearing files (rendered config, stored profiles) must end up
// 0600 even when a previous 0644 file is being overwritten —
// os.WriteFile's perm only applies on creation.
func TestWritePrivateFileTightensExistingFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permission bits")
	}
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFile(p, []byte("secret: x\n")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %o, want 600", got)
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "secret: x\n" {
		t.Fatalf("content = %q, err = %v", b, err)
	}
}

func TestWritePrivateFileCreates0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permission bits")
	}
	p := filepath.Join(t.TempDir(), "profile.yaml")
	if err := WritePrivateFile(p, []byte("proxies: []\n")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %o, want 600", got)
	}
}
