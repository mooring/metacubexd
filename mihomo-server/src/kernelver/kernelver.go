package kernelver

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Only stable vX.Y.Z tags are offered/accepted: mihomo also publishes
// prerelease tags that should never be a one-click switch target.
var StableVersionRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func SortVersionsDesc(vs []string) {
	parts := func(v string) [3]int {
		m := StableVersionRe.FindStringSubmatch(v)
		var p [3]int
		for i := 0; i < 3 && m != nil; i++ {
			p[i], _ = strconv.Atoi(m[i+1])
		}
		return p
	}
	sort.Slice(vs, func(i, j int) bool {
		a, b := parts(vs[i]), parts(vs[j])
		for k := 0; k < 3; k++ {
			if a[k] != b[k] {
				return a[k] > b[k]
			}
		}
		return false
	})
}

// CompareVersions orders two stable vX.Y.Z tags: -1, 0, or 1.
func CompareVersions(a, b string) int {
	parts := func(v string) [3]int {
		m := StableVersionRe.FindStringSubmatch(v)
		var p [3]int
		for i := 0; i < 3 && m != nil; i++ {
			p[i], _ = strconv.Atoi(m[i+1])
		}
		return p
	}
	pa, pb := parts(a), parts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// DetectVersion runs `<bin> -v` and extracts the vX.Y.Z token. The
// timeout keeps a hung/corrupt binary from blocking a switch or boot.
func DetectVersion(bin string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-v").Output()
	if err != nil {
		return ""
	}
	for _, f := range strings.Fields(string(out)) {
		if StableVersionRe.MatchString(f) {
			return f
		}
	}
	return ""
}

func KernelsDir(dataDir string) string {
	return filepath.Join(dataDir, "kernels")
}

// assetName is the mihomo release asset for a platform: a .zip
// holding mihomo-<os>-<arch>.exe on Windows, a gzipped bare binary
// everywhere else.
func assetName(goos, goarch, version string) string {
	ext := "gz"
	if goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("mihomo-%s-%s-%s.%s", goos, goarch, version, ext)
}

// managedName is the installed filename of a downloaded kernel
// under <data>/kernels. Windows needs the .exe suffix to exec it.
func managedName(goos, version string) string {
	if goos == "windows" {
		return "mihomo-" + version + ".exe"
	}
	return "mihomo-" + version
}

// tmpName is the in-progress download filename. It keeps the .exe
// suffix on Windows so DetectVersion can exec it before the rename
// into place.
func tmpName(goos, version string) string {
	if goos == "windows" {
		return "mihomo-" + version + ".tmp.exe"
	}
	return "mihomo-" + version + ".tmp"
}

func ManagedPath(dataDir, version string) string {
	return filepath.Join(KernelsDir(dataDir), managedName(runtime.GOOS, version))
}

func ChoicePath(dataDir string) string {
	return filepath.Join(dataDir, "kernel.txt")
}

// remoteVersions lists recent stable mihomo release tags from the
// GitHub API (the tags endpoint — the releases payload is megabytes
// of asset metadata), cached for 30 minutes. Any failure yields nil —
// the version list then shows local kernels only.
// Source caches the remote release-tag list for 30 minutes.
type Source struct {
	mu       sync.Mutex
	cache    []string
	cachedAt time.Time
}

func (s *Source) RemoteVersions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache != nil && time.Since(s.cachedAt) < 30*time.Minute {
		return s.cache
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/repos/MetaCubeX/mihomo/tags?per_page=30", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "mxserver")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var tags []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&tags); err != nil {
		return nil
	}
	var out []string
	for _, tag := range tags {
		if StableVersionRe.MatchString(tag.Name) {
			out = append(out, tag.Name)
		}
	}
	s.cache = out
	s.cachedAt = time.Now()
	return out
}

// downloadKernel fetches a mihomo release binary (direct from GitHub,
// with public mirror prefixes as fallbacks — the same reachability
// problem as the geodata), verifies it reports the requested version,
// and installs it under the kernels dir.
func Download(dataDir, version string) (string, error) {
	assets := []string{assetName(runtime.GOOS, runtime.GOARCH, version)}
	if runtime.GOARCH == "amd64" {
		// The plain amd64 build needs x86-64-v3 (AVX2); older CPUs
		// only run the -compatible build. It is tried when the
		// plain binary fails version verification (it cannot exec).
		assets = append(assets, assetName(runtime.GOOS, "amd64-compatible", version))
	}
	var urls []string
	for _, asset := range assets {
		direct := "https://github.com/MetaCubeX/mihomo/releases/download/" + version + "/" + asset
		urls = append(urls, direct, "https://gh-proxy.com/"+direct, "https://ghproxy.net/"+direct)
	}
	if err := os.MkdirAll(KernelsDir(dataDir), 0o755); err != nil {
		return "", err
	}
	tmp := filepath.Join(KernelsDir(dataDir), tmpName(runtime.GOOS, version))
	var lastErr error
	for _, u := range urls {
		if err := FetchAsset(u, tmp); err != nil {
			lastErr = err
			log.Printf("kernel download %s: %v", u, err)
			continue
		}
		if got := DetectVersion(tmp); got != version {
			lastErr = fmt.Errorf("downloaded binary reports version %q, want %s", got, version)
			os.Remove(tmp)
			continue
		}
		final := ManagedPath(dataDir, version)
		if err := os.Rename(tmp, final); err != nil {
			return "", err
		}
		return final, nil
	}
	os.Remove(tmp)
	return "", fmt.Errorf("download %s: %w", version, lastErr)
}

func FetchAsset(url, dst string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Second) // ~23MB at slow-mirror speeds (42KB/s seen)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mxserver")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %s", resp.Status)
	}
	if strings.HasSuffix(url, ".zip") {
		// Windows asset: a zip holding the .exe. It is ~22 MB, so
		// buffer it (bounded) for zip.NewReader's random access.
		body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
		if err != nil {
			return err
		}
		return extractZipExe(bytes.NewReader(body), int64(len(body)), dst)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return err
	}
	defer gz.Close()
	return writeExecutable(dst, gz)
}

// writeExecutable streams r into dst with executable permissions.
func writeExecutable(dst string, r io.Reader) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// extractZipExe writes the first .exe entry of a mihomo Windows
// release zip to dst.
func extractZipExe(r io.ReaderAt, size int64, dst string) error {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name), ".exe") {
			continue
		}
		rc, err := entry.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		return writeExecutable(dst, rc)
	}
	return fmt.Errorf("no .exe entry in kernel zip")
}
