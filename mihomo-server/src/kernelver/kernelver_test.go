package kernelver

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAssetName(t *testing.T) {
	cases := []struct{ goos, goarch, version, level, want string }{
		{"windows", "amd64", "v1.19.34", "v3", "mihomo-windows-amd64-v1.19.34.zip"},
		{"windows", "arm64", "v1.19.34", "v3", "mihomo-windows-arm64-v1.19.34.zip"},
		// v3 host: the plain asset. v1/v2 host: the -compatible build.
		{"linux", "amd64", "v1.19.34", "v3", "mihomo-linux-amd64-v1.19.34.gz"},
		{"linux", "amd64", "v1.19.34", "v2", "mihomo-linux-amd64-compatible-v1.19.34.gz"},
		{"linux", "amd64", "v1.19.34", "v1", "mihomo-linux-amd64-compatible-v1.19.34.gz"},
		// An unknown level falls back to the plain asset, never to nothing.
		{"linux", "amd64", "v1.19.34", "", "mihomo-linux-amd64-v1.19.34.gz"},
		{"linux", "arm64", "v1.19.34", "v2", "mihomo-linux-arm64-v1.19.34.gz"},
		{"darwin", "arm64", "v1.19.34", "v3", "mihomo-darwin-arm64-v1.19.34.gz"},
		{"darwin", "amd64", "v1.19.34", "v3", "mihomo-darwin-amd64-v1.19.34.gz"},
		{"darwin", "amd64", "v1.19.34", "v2", "mihomo-darwin-amd64-compatible-v1.19.34.gz"},
	}
	for _, c := range cases {
		if got := assetName(c.goos, c.goarch, c.version, c.level); got != c.want {
			t.Errorf("assetName(%s,%s,%s,%s) = %q, want %q", c.goos, c.goarch, c.version, c.level, got, c.want)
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

func TestRunsOn(t *testing.T) {
	cases := []struct {
		host, min string
		want      bool
	}{
		{"v3", "v3", true},
		{"v4", "v3", true},
		{"v2", "v3", false},
		{"v1", "v3", false},
		{"v3", "v4", false},
		// An unreadable host level must never refuse a switch.
		{"", "v3", true},
		{"v3", "", true},
	}
	for _, c := range cases {
		if got := RunsOn(c.host, c.min); got != c.want {
			t.Errorf("RunsOn(%q,%q) = %v, want %v", c.host, c.min, got, c.want)
		}
	}
}

func TestBaselineFor(t *testing.T) {
	if got := BaselineFor("linux", "amd64", "v1.19.35", "v2"); got.Asset != "mihomo-linux-amd64-compatible-v1.19.35.gz" {
		t.Errorf("linux/amd64 v2 asset = %q", got.Asset)
	}
	if got := BaselineFor("linux", "amd64", "v1.19.35", "v3"); got.Asset != "mihomo-linux-amd64-v1.19.35.gz" {
		t.Errorf("linux/amd64 v3 asset = %q", got.Asset)
	}
	// Non-x86 platforms have exactly one asset each.
	for _, goos := range []string{"linux", "darwin"} {
		if got := BaselineFor(goos, "arm64", "v1.19.35", "v2"); got.Asset != fmt.Sprintf("mihomo-%s-arm64-v1.19.35.gz", goos) {
			t.Errorf("%s/arm64 asset = %q", goos, got.Asset)
		}
	}
}

func TestDetectHostBaseline(t *testing.T) {
	got := HostBaseline()
	if got != "v2" && got != "v3" {
		t.Errorf("HostBaseline() = %q, want v2 or v3", got)
	}
	// The detection must agree with this host's actual flags.
	flags := map[string]bool{}
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			name, value, ok := strings.Cut(line, ":")
			if ok && strings.TrimSpace(name) == "flags" {
				for _, f := range strings.Fields(value) {
					flags[f] = true
				}
			}
		}
	}
	if len(flags) == 0 {
		return // not Linux — nothing to compare against
	}
	want := "v3"
	if !flags["avx2"] || !flags["fma"] || !flags["bmi1"] || !flags["bmi2"] {
		want = "v2"
	}
	if got != want {
		t.Errorf("HostBaseline() = %q, want %q per /proc/cpuinfo", got, want)
	}
}

func TestDownloadErrorMentionsMirror(t *testing.T) {
	asset := "mihomo-linux-amd64-compatible-v1.19.35.gz"
	err := downloadError(asset, errors.New("unexpected EOF"))
	if !strings.Contains(err.Error(), "release CDN") || !strings.Contains(err.Error(), asset) {
		t.Errorf("download error should name the asset and the reachability problem, got %q", err)
	}
	if err := downloadError(asset, nil); err == nil {
		t.Error("downloadError(nil) must still produce an error")
	}
}

// slowReader delivers a chunk, then goes quiet — the mirror behaviour the
// stall guard exists for.
type slowReader struct{ done chan struct{} }

func (s slowReader) Read(p []byte) (int, error) {
	<-s.done
	return 0, io.EOF
}

func TestStalledReaderFailsFast(t *testing.T) {
	start := time.Now()
	err := writeExecutable(filepath.Join(t.TempDir(), "k"), stalledReader(slowReader{done: make(chan struct{})}, 200*time.Millisecond))
	if err == nil {
		t.Fatal("a stalled stream must produce an error")
	}
	if !strings.Contains(err.Error(), "stalling") {
		t.Errorf("unexpected error %q", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("stall guard took %s — it should fail in ~200ms", elapsed)
	}
}

func TestStalledReaderPassesThrough(t *testing.T) {
	// stall <= 0 disables the guard entirely.
	dst := filepath.Join(t.TempDir(), "k")
	if err := writeExecutable(dst, stalledReader(strings.NewReader("hi"), 0)); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != "hi" {
		t.Errorf("got %q", got)
	}
}
