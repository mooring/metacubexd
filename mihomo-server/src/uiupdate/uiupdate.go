// Package uiupdate implements in-place dashboard UI updates for
// mxserver. The update source is the fork's own UI bundle published
// on the ui-dist branch (version.json + ui.zip) — never upstream
// stock, which would wipe the fork's Extend page, auto-switch and
// root-kernel UI. The kernel's POST /upgrade/ui cannot be used:
// mxserver serves the UI itself and the rendered kernel config has
// no external-ui for mihomo to download into.
package uiupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultManifestURL is the fork's published UI bundle manifest.
// Overridable with MX_UI_UPDATE_URL (tests, private mirrors).
const DefaultManifestURL = "https://raw.githubusercontent.com/mooring/metacubexd/ui-dist/version.json"

type Manifest struct {
	Version string `json:"version"`
	Zip     string `json:"zip"`
	SHA256  string `json:"sha256"`
}

type Status struct {
	Current         string `json:"current"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"updateAvailable"`
}

type Updater struct {
	UIDir       string
	ManifestURL string // empty = DefaultManifestURL (or MX_UI_UPDATE_URL)
	Client      *http.Client
}

func (u *Updater) manifestURL() string {
	if u.ManifestURL != "" {
		return u.ManifestURL
	}
	if v := os.Getenv("MX_UI_UPDATE_URL"); v != "" {
		return v
	}
	return DefaultManifestURL
}

func (u *Updater) client() *http.Client {
	if u.Client != nil {
		return u.Client
	}
	return &http.Client{Timeout: 180 * time.Second}
}

// CurrentVersion reads <uiDir>/ui-version.txt; missing file = "".
func CurrentVersion(uiDir string) string {
	b, err := os.ReadFile(filepath.Join(uiDir, "ui-version.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// CompareVersions compares dotted numeric versions (leading v
// stripped). Returns -1, 0 or 1. Empty sorts before any version.
func CompareVersions(a, b string) int {
	pa, pb := parseVersion(a), parseVersion(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseVersion(v string) []int {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "v"))
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		// Tolerate suffixes like "1-beta" by taking the numeric head.
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		n, _ := strconv.Atoi(p[:end])
		out[i] = n
	}
	return out
}

func (u *Updater) fetchManifest() (*Manifest, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.manifestURL(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest: %s", resp.Status)
	}
	var m Manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if m.Version == "" || m.Zip == "" || m.SHA256 == "" {
		return nil, fmt.Errorf("manifest incomplete: %+v", m)
	}
	return &m, nil
}

// Check reports current vs latest published UI version.
func (u *Updater) Check() (Status, error) {
	m, err := u.fetchManifest()
	if err != nil {
		return Status{}, err
	}
	cur := CurrentVersion(u.UIDir)
	return Status{
		Current:         cur,
		Latest:          m.Version,
		UpdateAvailable: CompareVersions(m.Version, cur) > 0,
	}, nil
}

// zipURLs resolves the manifest zip entry relative to the manifest
// URL and adds ghproxy-style mirror fallbacks for github raw URLs,
// mirroring kernelver's download reachability handling.
func (u *Updater) zipURLs(m *Manifest) []string {
	base, err := url.Parse(u.manifestURL())
	if err != nil {
		return []string{m.Zip}
	}
	ref, err := url.Parse(m.Zip)
	if err != nil {
		return []string{m.Zip}
	}
	direct := base.ResolveReference(ref).String()
	urls := []string{direct}
	if strings.Contains(direct, "github") {
		urls = append(urls,
			"https://ghproxy.net/"+direct,
			"https://gh-proxy.com/"+direct,
		)
	}
	return urls
}

func (u *Updater) downloadZip(m *Manifest) ([]byte, error) {
	var lastErr error
	for _, link := range u.zipURLs(m) {
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		resp, err := u.client().Do(req)
		if err != nil {
			cancel()
			lastErr = err
			log.Printf("ui update download %s: %v", link, err)
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
		resp.Body.Close()
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("%s: %s", link, resp.Status)
			continue
		}
		sum := sha256.Sum256(body)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), m.SHA256) {
			lastErr = fmt.Errorf("sha256 mismatch for %s", link)
			continue
		}
		return body, nil
	}
	return nil, fmt.Errorf("download ui zip: %w", lastErr)
}

// ExtractZip extracts zipBytes into dst, rejecting absolute paths
// and traversal entries.
func ExtractZip(zipBytes []byte, dst string) error {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return err
	}
	dstAbs, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		name := filepath.Clean(f.Name)
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("zip entry escapes destination: %q", f.Name)
		}
		target := filepath.Join(dstAbs, name)
		if target != dstAbs && !strings.HasPrefix(target, dstAbs+string(filepath.Separator)) {
			return fmt.Errorf("zip entry escapes destination: %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, io.LimitReader(rc, 256<<20))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Update downloads the published UI bundle, verifies it, and swaps
// it into place: current uiDir becomes uiDir.bak (replacing any old
// backup), the new bundle takes its place. On failure the previous
// UI is left (or restored) untouched. Returns the new version.
func (u *Updater) Update() (string, error) {
	m, err := u.fetchManifest()
	if err != nil {
		return "", err
	}
	zb, err := u.downloadZip(m)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(u.UIDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, ".ui-update-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err := ExtractZip(zb, tmp); err != nil {
		return "", err
	}
	if !fileExists(filepath.Join(tmp, "index.html")) && !fileExists(filepath.Join(tmp, "200.html")) {
		return "", fmt.Errorf("ui bundle has no index.html/200.html")
	}
	if got := CurrentVersion(tmp); got == "" {
		// Stamp the manifest version so Check stays truthful even
		// if the bundle forgot ui-version.txt.
		os.WriteFile(filepath.Join(tmp, "ui-version.txt"), []byte(m.Version+"\n"), 0o644)
	}
	bak := u.UIDir + ".bak"
	if err := os.RemoveAll(bak); err != nil {
		return "", err
	}
	hadOld := fileExists(u.UIDir)
	if hadOld {
		if err := os.Rename(u.UIDir, bak); err != nil {
			return "", fmt.Errorf("backup current ui: %w", err)
		}
	}
	if err := os.Rename(tmp, u.UIDir); err != nil {
		if hadOld {
			if rerr := os.Rename(bak, u.UIDir); rerr != nil {
				return "", fmt.Errorf("install new ui: %w (rollback also failed: %v)", err, rerr)
			}
		}
		return "", fmt.Errorf("install new ui: %w", err)
	}
	log.Printf("ui updated to %s (previous kept at %s)", m.Version, bak)
	return m.Version, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
