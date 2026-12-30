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

// Baseline is the microarchitecture level an asset demands.
// mihomo's plain linux/amd64 and darwin/amd64 builds are compiled for
// x86-64-v3 (AVX2, FMA, BMI2); on an older CPU they refuse to run at all:
//
//	This program can only be run on AMD64 processors with v3 microarchitecture support.
//
// A kernel that cannot even run `-v` must never be the download target —
// it would be switched to, fail preflight, and roll back on every retry
// forever, while the CPU-v1/v2 assets sit unused next to it.
type Baseline struct {
	// Asset is the release asset for a host at this level, e.g.
	// "mihomo-linux-amd64-compatible-v1.19.35.gz".
	Asset string
	// Min is the lowest CPU level that runs it, e.g. "v1".
	Min string
}

// assetFor renders the release asset name for a host. Non-x86 platforms
// have one plain asset each; x86_64 picks the newest variant the host can
// run, from `-compatible` (v1) up to the plain v3 build.
func assetFor(goos, goarch, version, level string) string {
	if goos != "linux" && goos != "darwin" && goos != "freebsd" {
		return fmt.Sprintf("mihomo-%s-%s-%s.gz", goos, goarch, version)
	}
	if goarch != "amd64" {
		return fmt.Sprintf("mihomo-%s-%s-%s.gz", goos, goarch, version)
	}
	switch level {
	case "v1", "v2":
		return fmt.Sprintf("mihomo-%s-amd64-compatible-%s.gz", goos, version)
	default:
		return fmt.Sprintf("mihomo-%s-amd64-%s.gz", goos, version)
	}
}

// BaselineFor picks the asset + minimum CPU level for a host level.
func BaselineFor(goos, goarch, version, level string) Baseline {
	return Baseline{Asset: assetFor(goos, goarch, version, level), Min: "v1"}
}

func KernelsDir(dataDir string) string {
	return filepath.Join(dataDir, "kernels")
}

// HostBaseline is the microarchitecture level this host actually has.
// It is computed once, lazily, from /proc/cpuinfo flags (Linux) and
// sysctl machdep.cpu (macOS); an unknown host is treated as v3 so the
// check never blocks a switch on a platform it cannot read.
func HostBaseline() string {
	hostBaselineOnce.Do(func() { hostBaseline = detectHostBaseline() })
	return hostBaseline
}

var (
	hostBaselineOnce sync.Once
	hostBaseline     string
)

func detectHostBaseline() string {
	switch runtime.GOOS {
	case "linux":
		return linuxCpuBaseline()
	case "darwin":
		return darwinCpuBaseline()
	case "freebsd":
		return freebsdCpuBaseline()
	}
	return "v3"
}

// linuxCpuBaseline reads the v3 feature flags off /proc/cpuinfo.
func linuxCpuBaseline() string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "v3"
	}
	flags := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) != "flags" {
			continue
		}
		for _, f := range strings.Fields(value) {
			flags[f] = true
		}
	}
	if !flags["avx2"] || !flags["fma"] || !flags["bmi1"] || !flags["bmi2"] {
		return "v2"
	}
	return "v3"
}

// darwinCpuBaseline reads the CPU brand/feature strings from sysctl.
func darwinCpuBaseline() string {
	for _, key := range []string{"machdep.cpu.features", "machdep.cpu.leaf7_features"} {
		out, err := exec.Command("sysctl", "-n", key).Output()
		if err != nil {
			continue
		}
		f := strings.ToLower(string(out))
		if strings.Contains(f, "avx2") && strings.Contains(f, "fma") {
			return "v3"
		}
		return "v2"
	}
	return "v3"
}

// freebsdCpuBaseline reads CPU feature flags from sysctl
// machdep.cpu_feature / cpu_feature2 (AVX2 lives in feature2's
// leaf-7 set on newer kernels; older ones expose only feature).
func freebsdCpuBaseline() string {
	out, err := exec.Command("sysctl", "-n", "machdep.cpu_feature", "machdep.cpu_feature2").Output()
	if err != nil {
		return "v3"
	}
	flags := strings.ToLower(string(out))
	if strings.Contains(flags, "avx2") && strings.Contains(flags, "fma") {
		return "v3"
	}
	return "v1"
}

// LevelsBelow orders the x86 microarchitecture levels, lowest first.
var LevelsBelow = []string{"v1", "v2", "v3", "v4"}

// RunsOn reports whether a CPU level can run a binary that needs min.
// Levels are compared by position, so "v4" satisfies "v3".
func RunsOn(host, min string) bool {
	pos := map[string]int{}
	for i, l := range LevelsBelow {
		pos[l] = i
	}
	h, okh := pos[host]
	m, okm := pos[min]
	if !okh || !okm {
		return true // unknown level — never refuse a switch over it
	}
	return h >= m
}

// assetName is the mihomo release asset for a platform: a .zip holding
// mihomo-<os>-<arch>.exe on Windows, a gzipped bare binary everywhere
// else. x86_64 hosts pick the variant their microarchitecture level can
// run (see BaselineFor); level "" means the plain default asset.
func assetName(goos, goarch, version, level string) string {
	if goos == "windows" {
		return fmt.Sprintf("mihomo-%s-%s-%s.zip", goos, goarch, version)
	}
	if goos != "linux" && goos != "darwin" {
		return fmt.Sprintf("mihomo-%s-%s-%s.gz", goos, goarch, version)
	}
	if goarch != "amd64" || level == "" {
		return fmt.Sprintf("mihomo-%s-%s-%s.gz", goos, goarch, version)
	}
	return BaselineFor(goos, goarch, version, level).Asset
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
	level := HostBaseline()
	asset := assetName(runtime.GOOS, runtime.GOARCH, version, level)
	direct := "https://github.com/MetaCubeX/mihomo/releases/download/" + version + "/" + asset
	urls := []string{
		direct,
		"https://gh-proxy.com/" + direct,
		"https://ghproxy.net/" + direct,
		"https://ghfast.top/" + direct,
	}
	if err := os.MkdirAll(KernelsDir(dataDir), 0o755); err != nil {
		return "", err
	}
	tmp := filepath.Join(KernelsDir(dataDir), tmpName(runtime.GOOS, version))
	var lastErr error
	// A mirror that answers fast and dies mid-body is dead weight, not a
	// fallback: burning the full budget on each of them is what turns one
	// switch into a five-minute hang. Only a slow-but-productive body
	// earns the long budget.
	budget := 60 * time.Second
	for i, u := range urls {
		if i > 0 {
			budget = 1200 * time.Second // ~23MB at slow-mirror speeds (42KB/s seen on j19)
		}
		if err := FetchAssetTimeout(u, tmp, budget); err != nil {
			lastErr = err
			log.Printf("kernel download %s: %v", u, err)
			continue
		}
		if got := DetectVersion(tmp); got != version {
			lastErr = fmt.Errorf("downloaded %s reports version %q, want %s", asset, got, version)
			os.Remove(tmp)
			continue
		}
		final := ManagedPath(dataDir, version)
		if err := os.Rename(tmp, final); err != nil {
			return "", err
		}
		log.Printf("kernel installed %s (%s)", version, asset)
		return final, nil
	}
	os.Remove(tmp)
	return "", downloadError(asset, lastErr)
}

// downloadError turns the last transport failure into a message that says
// what to do about it. A truncated body from github.com and a dead mirror
// are near-universal on a network that cannot reach the release CDN, so the
// raw error alone leaves the user guessing.
func downloadError(asset string, lastErr error) error {
	if lastErr == nil {
		return fmt.Errorf("download %s failed", asset)
	}
	return fmt.Errorf("download %s: %w — the host cannot reach the release CDN; retry later, or drop %s into the kernels dir by hand", asset, lastErr, asset)
}

func FetchAsset(url, dst string) error {
	return FetchAssetTimeout(url, dst, 180*time.Second)
}

// FetchAssetTimeout streams url into dst with the given overall budget.
func FetchAssetTimeout(url, dst string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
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
	return writeExecutable(dst, stalledReader(gz, 30*time.Second))
}

// stalledReader fails a stream that stops delivering bytes: a mirror that
// accepts the connection and then dribbles would otherwise eat its whole
// budget (and, worse, keep eating it on every mirror).
func stalledReader(r io.Reader, stall time.Duration) io.Reader {
	if stall <= 0 {
		return r
	}
	return &stallDetectReader{Reader: r, stall: stall}
}

type stallDetectReader struct {
	io.Reader
	stall time.Duration
}

func (s *stallDetectReader) Read(p []byte) (int, error) {
	type res struct {
		n   int
		err error
	}
	ch := make(chan res, 1)
	go func() {
		n, err := s.Reader.Read(p)
		ch <- res{n, err}
	}()
	select {
	case r := <-ch:
		return r.n, r.err
	case <-time.After(s.stall):
		return 0, fmt.Errorf("no data for %s — the mirror is stalling", s.stall)
	}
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
