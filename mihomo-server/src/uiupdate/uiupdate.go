// Package uiupdate implements in-place dashboard UI updates for
// mxserver. The update source is the fork's own UI bundle published
// as a GitHub Release (tag ui-vX.Y.Z, assets version.json + ui.zip)
// — never upstream stock, which would wipe the fork's Extend page,
// auto-switch and root-kernel UI. The kernel's POST /upgrade/ui
// cannot be used: mxserver serves the UI itself and the rendered
// kernel config has no external-ui for mihomo to download into.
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

// DefaultReleasesURL lists the fork's GitHub Releases; the newest
// stable ui-v* release carries the UI bundle. Overridable with
// MX_UI_RELEASES_URL (tests, private mirrors). Setting
// MX_UI_UPDATE_URL instead points at a bare version.json manifest
// and bypasses the Releases API entirely.
const DefaultReleasesURL = "https://api.github.com/repos/mooring/metacubexd/releases?per_page=10"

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
	UIDir string
	// ManifestURL, when set (or MX_UI_UPDATE_URL is), selects
	// direct-manifest mode: fetch that version.json and resolve
	// its zip entry relative to it. Empty = GitHub Releases mode.
	ManifestURL string
	// ReleasesURL overrides DefaultReleasesURL in Releases mode
	// (or MX_UI_RELEASES_URL).
	ReleasesURL string
	Client      *http.Client
}

func (u *Updater) manifestURL() string {
	if u.ManifestURL != "" {
		return u.ManifestURL
	}
	return os.Getenv("MX_UI_UPDATE_URL")
}

func (u *Updater) releasesURL() string {
	if u.ReleasesURL != "" {
		return u.ReleasesURL
	}
	if v := os.Getenv("MX_UI_RELEASES_URL"); v != "" {
		return v
	}
	return DefaultReleasesURL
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

// source is a resolved update offer: the manifest plus, in
// Releases mode, the ui.zip asset's download URL (empty in
// direct-manifest mode, where the zip entry resolves relative to
// the manifest URL).
type source struct {
	manifest *Manifest
	zipURL   string
}

func (u *Updater) getJSON(url string, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mxserver-uiupdate")
	resp, err := u.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func (u *Updater) fetchManifestFrom(url string) (*Manifest, error) {
	var m Manifest
	if err := u.getJSON(url, &m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if m.Version == "" || m.Zip == "" || m.SHA256 == "" {
		return nil, fmt.Errorf("manifest incomplete: %+v", m)
	}
	return &m, nil
}

type ghRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// pickUIRelease returns the first (newest) stable ui-v* release
// and its version.json / ui.zip asset URLs.
func pickUIRelease(releases []ghRelease) (manifestURL, zipURL string, err error) {
	for _, r := range releases {
		if r.Draft || r.Prerelease || !strings.HasPrefix(r.TagName, "ui-v") {
			continue
		}
		for _, a := range r.Assets {
			switch a.Name {
			case "version.json":
				manifestURL = a.BrowserDownloadURL
			case "ui.zip":
				zipURL = a.BrowserDownloadURL
			}
		}
		if manifestURL == "" || zipURL == "" {
			return "", "", fmt.Errorf("release %s lacks version.json/ui.zip assets", r.TagName)
		}
		return manifestURL, zipURL, nil
	}
	return "", "", fmt.Errorf("no stable ui-v* release found")
}

func (u *Updater) fetchSource() (*source, error) {
	if mu := u.manifestURL(); mu != "" {
		m, err := u.fetchManifestFrom(mu)
		if err != nil {
			return nil, err
		}
		return &source{manifest: m}, nil
	}
	var releases []ghRelease
	if err := u.getJSON(u.releasesURL(), &releases); err != nil {
		return nil, fmt.Errorf("releases: %w", err)
	}
	manifestURL, zipURL, err := pickUIRelease(releases)
	if err != nil {
		return nil, err
	}
	m, err := u.fetchManifestFrom(manifestURL)
	if err != nil {
		return nil, err
	}
	return &source{manifest: m, zipURL: zipURL}, nil
}

// Check reports current vs latest published UI version.
func (u *Updater) Check() (Status, error) {
	src, err := u.fetchSource()
	if err != nil {
		return Status{}, err
	}
	cur := CurrentVersion(u.UIDir)
	return Status{
		Current:         cur,
		Latest:          src.manifest.Version,
		UpdateAvailable: CompareVersions(src.manifest.Version, cur) > 0,
	}, nil
}

// zipURLs resolves the bundle zip URL — the release asset URL in
// Releases mode, else the manifest zip entry relative to the
// manifest URL — and adds ghproxy-style mirror fallbacks for
// github URLs, mirroring kernelver's download reachability
// handling.
func (u *Updater) zipURLs(src *source) []string {
	m := src.manifest
	direct := src.zipURL
	if direct == "" {
		base, err := url.Parse(u.manifestURL())
		if err != nil {
			return []string{m.Zip}
		}
		ref, err := url.Parse(m.Zip)
		if err != nil {
			return []string{m.Zip}
		}
		direct = base.ResolveReference(ref).String()
	}
	urls := []string{direct}
	if strings.Contains(direct, "github") {
		urls = append(urls,
			"https://ghproxy.net/"+direct,
			"https://gh-proxy.com/"+direct,
		)
	}
	return urls
}

func (u *Updater) downloadZip(src *source) ([]byte, error) {
	m := src.manifest
	var lastErr error
	for _, link := range u.zipURLs(src) {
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
	src, err := u.fetchSource()
	if err != nil {
		return "", err
	}
	m := src.manifest
	zb, err := u.downloadZip(src)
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
