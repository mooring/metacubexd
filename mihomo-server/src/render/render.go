package render

import (
	"context"
	"fmt"
	"io"
	"log"
	"mxserver/src/autoswitch"
	"mxserver/src/extend"
	"mxserver/src/overrides"
	"mxserver/src/profiles"
	"mxserver/src/util"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ControllerAddr turns the server's -api-addr into the listen address
// mihomo should bind its external-controller to: loopback binds are
// widened to all interfaces so a browser on another host can reach the
// kernel API through this server's UI address, while an explicit
// non-loopback bind is left alone.
func ControllerAddr(apiAddr string) string {
	host, port, err := net.SplitHostPort(apiAddr)
	if err != nil {
		return apiAddr
	}
	switch host {
	case "", "127.0.0.1", "localhost", "::1":
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, port)
}

// buildConfig renders the active config for a profile: the stored YAML with
// the controller address/secret injected and override rules prepended.
func BuildConfig(store *profiles.Store, dataDir, apiAddr, secret, name string) ([]byte, error) {
	raw, err := os.ReadFile(store.Path(name))
	if err != nil {
		return nil, err
	}
	out, err := RenderContent(raw, store.ReadOverrides(name), extend.Load(dataDir), extend.LoadFile(store.ExtendPath(name)), autoswitch.Load(dataDir), overrides.Load(dataDir), apiAddr, secret)
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", name, err)
	}
	return out, nil
}

// renderContent injects the controller address/secret into a config
// document and prepends any override rules.
func RenderContent(raw []byte, ruleOverrides []string, ext, profileExt extend.Config, asw autoswitch.Config, cfgOverrides map[string]any, apiAddr, secret string) ([]byte, error) {
	doc, err := util.ParseDoc(raw)
	if err != nil {
		return nil, err
	}
	root := doc.Content[0]
	// Global config-page settings overwrite the profile's own values
	// for the same keys, on every profile. The controller/secret
	// injection below runs after this, so those stay server-owned
	// even if a 'secret' key was saved into the overrides.
	keys := make([]string, 0, len(cfgOverrides))
	for k := range cfgOverrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := overrides.ApplySectionValue(root, k, cfgOverrides[k]); err != nil {
			return nil, fmt.Errorf("config override %q: %w", k, err)
		}
	}
	// A loopback controller leaves every other machine — including a
	// dashboard served from this server — unable to reach the kernel
	// API ("Backend unreachable"). Bind it on all interfaces; the
	// injected secret is what keeps it private. A non-loopback -api-addr
	// is honoured as written.
	util.MapSet(root, "external-controller", util.StrNode(ControllerAddr(apiAddr)))
	util.MapSet(root, "secret", util.StrNode(secret))
	ApplyDefaults(root)

	// Compose the final rule list. The per-profile extend outranks
	// the global extend: profile prepend, global prepend, per-profile
	// override rules, the profile's own rules (minus both extends'
	// delete lists, exact string match), profile append, global
	// append. Earlier = matched first = higher priority.
	if len(ruleOverrides) > 0 || len(ext.Prepend) > 0 || len(ext.Append) > 0 || len(ext.Delete) > 0 ||
		len(profileExt.Prepend) > 0 || len(profileExt.Append) > 0 || len(profileExt.Delete) > 0 {
		rules := util.MapGet(root, "rules")
		if rules == nil || rules.Kind != yaml.SequenceNode {
			rules = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			util.MapSet(root, "rules", rules)
		}
		del := make(map[string]bool, len(ext.Delete)+len(profileExt.Delete))
		for _, d := range ext.Delete {
			del[strings.TrimSpace(d)] = true
		}
		for _, d := range profileExt.Delete {
			del[strings.TrimSpace(d)] = true
		}
		nodes := make([]*yaml.Node, 0, len(profileExt.Prepend)+len(ext.Prepend)+len(ruleOverrides)+len(rules.Content)+len(profileExt.Append)+len(ext.Append))
		for _, r := range profileExt.Prepend {
			nodes = append(nodes, util.StrNode(r))
		}
		for _, r := range ext.Prepend {
			nodes = append(nodes, util.StrNode(r))
		}
		for _, r := range ruleOverrides {
			nodes = append(nodes, util.StrNode(r))
		}
		for _, rn := range rules.Content {
			if del[strings.TrimSpace(rn.Value)] {
				continue
			}
			nodes = append(nodes, rn)
		}
		for _, r := range profileExt.Append {
			nodes = append(nodes, util.StrNode(r))
		}
		for _, r := range ext.Append {
			nodes = append(nodes, util.StrNode(r))
		}
		rules.Content = nodes
	}
	autoswitch.Apply(root, asw)
	return util.EncodeDoc(doc)
}

// applyDefaults fills the server's default settings into a rendered
// config wherever the profile does not set them itself: allow-lan and
// unified-delay on, TUN device enabled with the mixed stack. A key the
// profile sets explicitly always wins — in particular a stored
// tun.enable: false from the dashboard's TUN switch stays off. A
// profile with no tun block at all gets a complete one (auto-route +
// auto-detect-interface, same shape the TUN endpoint writes). The
// stored profile is never modified.
func ApplyDefaults(root *yaml.Node) {
	if util.MapGet(root, "allow-lan") == nil {
		util.MapSet(root, "allow-lan", util.BoolNode(true))
	}
	if util.MapGet(root, "unified-delay") == nil {
		util.MapSet(root, "unified-delay", util.BoolNode(true))
	}
	tun := util.MapGet(root, "tun")
	if tun == nil || tun.Kind != yaml.MappingNode {
		tun = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		util.MapSet(root, "tun", tun)
		util.MapSet(tun, "enable", util.BoolNode(true))
		util.MapSet(tun, "stack", util.StrNode("mixed"))
		util.MapSet(tun, "auto-route", util.BoolNode(true))
		util.MapSet(tun, "auto-detect-interface", util.BoolNode(true))
		return
	}
	if util.MapGet(tun, "enable") == nil {
		util.MapSet(tun, "enable", util.BoolNode(true))
	}
	if util.MapGet(tun, "stack") == nil {
		util.MapSet(tun, "stack", util.StrNode("mixed"))
	}
}

// Geodata files mihomo needs in its data dir for GEOIP/GEOSITE rules.
// mihomo downloads them itself from GitHub, which is unreachable from
// some networks (activation then fails at `mihomo -t` with "Can't find
// MMDB, start download"). Fetch missing ones from the jsDelivr mirror
// of the official meta-rules-dat release branch instead. Best-effort:
// failures are logged and validation proceeds, so mihomo's own
// downloader remains the fallback.
var GeodataFiles = []string{"geoip.metadb", "geosite.dat"}

func EnsureGeodata(dataDir string, force bool) {
	for _, name := range GeodataFiles {
		dst := filepath.Join(dataDir, name)
		if !force && util.FileExists(dst) {
			continue
		}
		url := "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/" + name
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			log.Printf("geodata: download %s: %v (mihomo will try on its own)", name, err)
			cancel()
			continue
		}
		func() {
			defer resp.Body.Close()
			defer cancel()
			if resp.StatusCode != http.StatusOK {
				log.Printf("geodata: download %s: HTTP %s (mihomo will try on its own)", name, resp.Status)
				return
			}
			tmp := dst + ".tmp"
			f, err := os.Create(tmp)
			if err != nil {
				return
			}
			_, copyErr := io.Copy(f, resp.Body)
			closeErr := f.Close()
			if copyErr == nil && closeErr == nil && os.Rename(tmp, dst) == nil {
				log.Printf("geodata: downloaded %s from mirror", name)
				return
			}
			os.Remove(tmp)
		}()
	}
}

// validateConfigFile runs `mihomo -t` on a rendered config file.
// It is a no-op when validation is disabled or no binary is known.
func ValidateConfigFile(bin, dataDir string, validate bool, path string) error {
	if !validate || bin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-t", "-d", dataDir, "-f", path)
	if b, err := cmd.CombinedOutput(); err != nil {
		if strings.TrimSpace(string(b)) == "" {
			// No output at all means the binary itself could not
			// run (wrong platform, corrupt) — say so, instead of
			// blaming the config with an empty reason.
			return fmt.Errorf("mihomo -t could not run %s: %w", bin, err)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) > 6 {
			lines = lines[len(lines)-6:]
		}
		return fmt.Errorf("mihomo -t rejected the config: %s", strings.Join(lines, " | "))
	}
	return nil
}
