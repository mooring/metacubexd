package profiles

import (
	"encoding/json"
	"fmt"
	"io"
	"mxserver/src/util"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Store is the on-disk profile store: named mihomo YAML profiles
// under ProfilesDir, plus the active-profile marker in DataDir.
type Store struct {
	ProfilesDir string
	DataDir     string
}

func SanitizeName(name string) (string, error) {
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, "/\\") {
		return "", fmt.Errorf("invalid profile name %q", name)
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.'
		if !ok {
			return "", fmt.Errorf("invalid character %q in profile name", r)
		}
	}
	return name, nil
}

func (st *Store) Path(name string) string {
	return filepath.Join(st.ProfilesDir, name+".yaml")
}

func (st *Store) RulesPath(name string) string {
	return filepath.Join(st.ProfilesDir, name+".rules")
}

// ExtendPath is the profile's own rules extend (see extend.ProfilePath).
func (st *Store) ExtendPath(name string) string {
	return filepath.Join(st.ProfilesDir, name+".extend")
}

func (st *Store) ActiveName() string {
	b, err := os.ReadFile(filepath.Join(st.DataDir, "active.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (st *Store) ReadOverrides(name string) []string {
	b, err := os.ReadFile(st.RulesPath(name))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// Sidecar persists what the profile file itself cannot say: the
// subscription URL a remote profile was imported from (needed for
// refresh), the raw subscription-userinfo header, and the auto-update
// interval the UI sets. Stored as <name>.meta.json next to the profile.
type Sidecar struct {
	URL            string `json:"url,omitempty"`
	Userinfo       string `json:"userinfo,omitempty"`
	UpdateInterval int    `json:"updateInterval,omitempty"`
}

func (st *Store) MetaPath(name string) string {
	return filepath.Join(st.ProfilesDir, name+".meta.json")
}

func (st *Store) LoadSidecar(name string) Sidecar {
	var sc Sidecar
	b, err := os.ReadFile(st.MetaPath(name))
	if err != nil {
		return sc
	}
	json.Unmarshal(b, &sc) //nolint:errcheck
	return sc
}

func (st *Store) SaveSidecar(name string, sc Sidecar) {
	b, err := json.Marshal(sc)
	if err != nil {
		return
	}
	os.WriteFile(st.MetaPath(name), b, 0o644) //nolint:errcheck
}

type SubInfo struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"`
}

// ParseUserinfo parses a subscription-userinfo header
// ("upload=..; download=..; total=..; expire=.."). Returns nil when the
// header carries no numbers at all.
func ParseUserinfo(raw string) *SubInfo {
	if raw == "" {
		return nil
	}
	si := &SubInfo{}
	seen := false
	for _, part := range strings.Split(raw, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(kv[1]), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(kv[0]) {
		case "upload":
			si.Upload, seen = v, true
		case "download":
			si.Download, seen = v, true
		case "total":
			si.Total, seen = v, true
		case "expire":
			si.Expire, seen = v, true
		}
	}
	if !seen {
		return nil
	}
	return si
}

// Meta builds the dashboard's ProfileMeta shape for one profile.
func (st *Store) Meta(name string) map[string]any {
	sc := st.LoadSidecar(name)
	typ := "local"
	if sc.URL != "" {
		typ = "remote"
	}
	var updated int64
	if fi, err := os.Stat(st.Path(name)); err == nil {
		updated = fi.ModTime().UnixMilli()
	}
	m := map[string]any{
		"id": name, "name": name, "type": typ, "updatedAt": updated,
	}
	if sc.URL != "" {
		m["url"] = sc.URL
	}
	if sc.UpdateInterval > 0 {
		m["updateInterval"] = sc.UpdateInterval
	}
	if si := ParseUserinfo(sc.Userinfo); si != nil {
		m["subscriptionInfo"] = si
	}
	if name == st.ActiveName() {
		m["active"] = true
	}
	return m
}

func (st *Store) Names() []string {
	entries, err := os.ReadDir(st.ProfilesDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !(strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml")) {
			continue
		}
		names = append(names, strings.TrimSuffix(strings.TrimSuffix(n, ".yaml"), ".yml"))
	}
	sort.Strings(names)
	return names
}

// FetchSubscription downloads a subscription the way a Clash client
// would (clash.meta UA — panels content-negotiate on it) and validates
// that the body is a mihomo YAML document.
func (st *Store) FetchSubscription(url string) (body []byte, userinfo string, err error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, "", fmt.Errorf("url must be http(s)")
	}
	hreq, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	hreq.Header.Set("User-Agent", "clash.meta")
	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(hreq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("fetch returned %s", resp.Status)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, "", err
	}
	if _, err := util.ParseDoc(body); err != nil {
		return nil, "", fmt.Errorf("fetched content is not a valid mihomo YAML: %w", err)
	}
	return body, resp.Header.Get("subscription-userinfo"), nil
}

// ImportSubscription fetches a subscription into the profile store and
// records its origin in the sidecar so it can be refreshed later.
func (st *Store) ImportSubscription(name, url string) error {
	body, userinfo, err := st.FetchSubscription(url)
	if err != nil {
		return err
	}
	if err := util.WritePrivateFile(st.Path(name), body); err != nil {
		return err
	}
	sc := st.LoadSidecar(name)
	sc.URL = url
	sc.Userinfo = userinfo
	st.SaveSidecar(name, sc)
	return nil
}
