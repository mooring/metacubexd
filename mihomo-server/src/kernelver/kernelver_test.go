package kernelver

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAssetName(t *testing.T) {
	cases := []struct{ goos, goarch, version, want string }{
		{"windows", "amd64", "v1.19.34", "mihomo-windows-amd64-v1.19.34.zip"},
		{"windows", "arm64", "v1.19.34", "mihomo-windows-arm64-v1.19.34.zip"},
		{"linux", "amd64", "v1.19.34", "mihomo-linux-amd64-v1.19.34.gz"},
		{"linux", "arm64", "v1.19.34", "mihomo-linux-arm64-v1.19.34.gz"},
		{"darwin", "arm64", "v1.19.34", "mihomo-darwin-arm64-v1.19.34.gz"},
		{"darwin", "amd64", "v1.19.34", "mihomo-darwin-amd64-v1.19.34.gz"},
	}
	for _, c := range cases {
		if got := assetName(c.goos, c.goarch, c.version); got != c.want {
			t.Errorf("assetName(%s,%s,%s) = %q, want %q", c.goos, c.goarch, c.version, got, c.want)
		}
	}
}

func TestManagedAndTmpName(t *testing.T) {
	if got := managedName("windows", "v1.19.34"); got != "mihomo-v1.19.34.exe" {
		t.Errorf("windows managedName = %q", got)
	}
	if got := managedName("linux", "v1.19.34"); got != "mihomo-v1.19.34" {
		t.Errorf("linux managedName = %q", got)
	}
	// The temp download must keep the .exe suffix on Windows or
	// DetectVersion cannot exec it before the rename.
	if got := tmpName("windows", "v1.19.34"); got != "mihomo-v1.19.34.tmp.exe" {
		t.Errorf("windows tmpName = %q", got)
	}
	if got := tmpName("linux", "v1.19.34"); got != "mihomo-v1.19.34.tmp" {
		t.Errorf("linux tmpName = %q", got)
	}
}

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractZipExe(t *testing.T) {
	data := makeZip(t, map[string]string{
		"mihomo-windows-amd64.exe": "MZ-fake-binary",
		"README.md":                "ignore me",
	})
	dst := filepath.Join(t.TempDir(), "mihomo-v1.19.34.tmp.exe")
	if err := extractZipExe(bytes.NewReader(data), int64(len(data)), dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "MZ-fake-binary" {
		t.Errorf("extracted = %q", got)
	}
}

func TestExtractZipExeNoExe(t *testing.T) {
	data := makeZip(t, map[string]string{"README.md": "no binary here"})
	dst := filepath.Join(t.TempDir(), "out.exe")
	if err := extractZipExe(bytes.NewReader(data), int64(len(data)), dst); err == nil {
		t.Error("zip without an .exe entry must error")
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"v1.19.35", "v1.19.34", 1},
		{"v1.19.34", "v1.19.35", -1},
		{"v1.19.35", "v1.19.35", 0},
		{"v1.20.0", "v1.19.99", 1},
		{"v2.0.0", "v1.99.99", 1},
	} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}
