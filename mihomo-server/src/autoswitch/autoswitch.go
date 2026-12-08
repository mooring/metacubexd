package autoswitch

import (
	"log"
	"mxserver/src/util"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config maps a proxy-group name to its auto-switch setting.
// The keyword is the same text the dashboard's per-group find box
// holds: a case-insensitive substring ('|' separates alternatives).
// Protocols are the dashboard's per-group protocol filter tokens
// (capabilities udp|xudp|tfo, types type:<lowercase>) for the same
// group. When enabled, the group is rendered as a url-test group
// over only the members matching BOTH the keyword and the protocol
// selection — so the kernel's automatic selection runs inside the
// same subset the user filtered to in the dashboard. One global
// file applies to every profile at render time; stored profiles
// are never modified.
type Config struct {
	Groups map[string]Group `yaml:"groups" json:"groups"`
}

type Group struct {
	Keyword   string   `yaml:"keyword" json:"keyword"`
	Enabled   bool     `yaml:"enabled" json:"enabled"`
	Protocols []string `yaml:"protocols,omitempty" json:"protocols,omitempty"`
}

func Path(dataDir string) string {
	return filepath.Join(dataDir, "autoswitch.yaml")
}

// loadAutoSwitch reads the auto-switch file. A missing file is an
// empty config; a malformed one is logged and ignored so a bad edit
// cannot take every profile's activation down with it.
func Load(dataDir string) Config {
	cfg := Config{Groups: map[string]Group{}}
	b, err := os.ReadFile(Path(dataDir))
	if err != nil {
		return cfg
	}
	var parsed Config
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		log.Printf("autoswitch: ignoring malformed %s: %v", Path(dataDir), err)
		return cfg
	}
	if parsed.Groups != nil {
		cfg.Groups = parsed.Groups
	}
	return cfg
}

// KeywordAlternatives splits a keyword into its '|'-separated,
// trimmed, non-empty alternatives.
func KeywordAlternatives(keyword string) []string {
	out := []string{}
	for _, alt := range strings.Split(keyword, "|") {
		if alt = strings.TrimSpace(alt); alt != "" {
			out = append(out, alt)
		}
	}
	return out
}

// KeywordMatches reports whether a node name contains any keyword
// alternative, case-insensitively (substring semantics, like a find
// box — emoji and CJK names work unchanged).
func KeywordMatches(name string, alternatives []string) bool {
	lower := strings.ToLower(name)
	for _, alt := range alternatives {
		if strings.Contains(lower, strings.ToLower(alt)) {
			return true
		}
	}
	return false
}

// CleanProtocolOptions normalizes protocol filter tokens to the
// dashboard's vocabulary — capabilities udp|xudp|tfo and types
// type:<lowercase mihomo type> — deduplicated, anything else dropped.
func CleanProtocolOptions(opts []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, o := range opts {
		o = strings.ToLower(strings.TrimSpace(o))
		if o == "" || seen[o] {
			continue
		}
		if o != "udp" && o != "xudp" && o != "tfo" &&
			!(strings.HasPrefix(o, "type:") && len(o) > len("type:")) {
			continue
		}
		seen[o] = true
		out = append(out, o)
	}
	return out
}

// NodeMeta is the render-time view of one member's protocol facts,
// resolved from the profile document itself (the kernel is not
// consulted at render time). It mirrors what the dashboard's
// protocol filter sees in the kernel's proxy list as closely as
// static config allows.
type NodeMeta struct {
	typ  string // lowercase mihomo type
	udp  bool
	xudp bool
	tfo  bool
}

// inherentUDPTypes are transports that are UDP by construction —
// the kernel reports udp for them with or without the flag
// (verified against the kernel's /proxies output; wireguard is
// notably NOT one of them — its adapter reports udp false).
var inherentUDPTypes = map[string]bool{
	"hysteria": true, "hysteria2": true, "tuic": true,
}

func boolField(m *yaml.Node, key string) (value, present bool) {
	n := util.MapGet(m, key)
	if n == nil {
		return false, false
	}
	return n.Value == "true", true
}

func stringField(m *yaml.Node, key string) string {
	n := util.MapGet(m, key)
	if n == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(n.Value))
}

// BuildNodeMetaIndex resolves protocol facts for every name a group
// member can reference: proxies from their own definitions; groups
// aggregated over their static members (only udp rolls up — any
// member — matching what the kernel reports for group entries).
// Names with no definition in the document (provider members,
// builtins) stay absent from the index, and a non-empty protocol
// selection never matches an absent name — the dashboard's rule for
// nodes it cannot describe.
func BuildNodeMetaIndex(root *yaml.Node) map[string]NodeMeta {
	index := map[string]NodeMeta{}
	if proxies := util.MapGet(root, "proxies"); proxies != nil && proxies.Kind == yaml.SequenceNode {
		for _, p := range proxies.Content {
			if p.Kind != yaml.MappingNode {
				continue
			}
			name := util.MapGet(p, "name")
			if name == nil || name.Value == "" {
				continue
			}
			meta := NodeMeta{}
			if t := util.MapGet(p, "type"); t != nil {
				meta.typ = strings.ToLower(t.Value)
			}
			// udp, mirroring the kernel's reported value: UDP-native
			// transports always report true; http and wireguard
			// always report false (the flag is ignored there);
			// everything else reports the profile's udp flag.
			switch {
			case inherentUDPTypes[meta.typ]:
				meta.udp = true
			case meta.typ == "http" || meta.typ == "wireguard":
				meta.udp = false
			default:
				if v, ok := boolField(p, "udp"); ok {
					meta.udp = v
				}
			}
			// xudp, also kernel-mirrored: it is the packet-encoding
			// choice, not a general capability. vless defaults to
			// xudp encoding (anything but packetaddr reports true),
			// vmess reports true only with packet-encoding: xudp,
			// and every other transport reports false.
			switch pe := stringField(p, "packet-encoding"); meta.typ {
			case "vless":
				meta.xudp = pe != "packetaddr"
			case "vmess":
				meta.xudp = pe == "xudp"
			}
			if v, ok := boolField(p, "tfo"); ok {
				meta.tfo = v
			}
			index[name.Value] = meta
		}
	}
	groups := util.MapGet(root, "proxy-groups")
	if groups == nil || groups.Kind != yaml.SequenceNode {
		return index
	}
	members := map[string][]string{}
	groupType := map[string]string{}
	for _, g := range groups.Content {
		if g.Kind != yaml.MappingNode {
			continue
		}
		name := util.MapGet(g, "name")
		if name == nil || name.Value == "" {
			continue
		}
		if t := util.MapGet(g, "type"); t != nil {
			groupType[name.Value] = strings.ToLower(t.Value)
		}
		if ps := util.MapGet(g, "proxies"); ps != nil && ps.Kind == yaml.SequenceNode {
			for _, m := range ps.Content {
				members[name.Value] = append(members[name.Value], m.Value)
			}
		}
	}
	// Group metas depend on member metas (groups can nest), so
	// resolve with memoized recursion and a cycle guard. Only udp
	// rolls up (any member) — the kernel reports a group's own
	// xudp and tfo as false even when members have them.
	var resolve func(name string, visiting map[string]bool) NodeMeta
	resolve = func(name string, visiting map[string]bool) NodeMeta {
		if meta, ok := index[name]; ok {
			return meta
		}
		meta := NodeMeta{typ: groupType[name]}
		if visiting[name] {
			return meta
		}
		visiting[name] = true
		for _, member := range members[name] {
			mm := resolve(member, visiting)
			meta.udp = meta.udp || mm.udp
		}
		delete(visiting, name)
		index[name] = meta
		return meta
	}
	for name := range members {
		resolve(name, map[string]bool{})
	}
	return index
}

// ProtocolMatches mirrors the dashboard's matchesProxyFilterOptions
// over render-time meta: capability tokens OR together, type tokens
// OR together, the two facets AND; an empty selection matches all.
func ProtocolMatches(meta NodeMeta, known bool, opts []string) bool {
	if len(opts) == 0 {
		return true
	}
	if !known {
		return false
	}
	var caps, types []string
	for _, o := range opts {
		if strings.HasPrefix(o, "type:") {
			types = append(types, strings.TrimPrefix(o, "type:"))
		} else {
			caps = append(caps, o)
		}
	}
	if len(caps) > 0 {
		ok := false
		for _, c := range caps {
			switch c {
			case "udp":
				ok = ok || meta.udp
			case "xudp":
				ok = ok || meta.xudp
			case "tfo":
				ok = ok || meta.tfo
			}
		}
		if !ok {
			return false
		}
	}
	for _, t := range types {
		if meta.typ != t {
			continue
		}
		return true
	}
	return len(types) == 0
}

// KeywordFilterRegex renders the alternatives as a mihomo `filter`
// regex with substring semantics, for groups whose members come from
// providers / include-all instead of an explicit proxies list.
func KeywordFilterRegex(alternatives []string) string {
	quoted := make([]string, len(alternatives))
	for i, alt := range alternatives {
		quoted[i] = regexp.QuoteMeta(alt)
	}
	return "(?i)(" + strings.Join(quoted, "|") + ")"
}

// Apply rewrites the proxy-groups of a rendered document
// per the auto-switch config. A group whose keyword + protocol
// selection matches nothing is left untouched — an emptied group
// would be a dead group.
func Apply(root *yaml.Node, asw Config) {
	if len(asw.Groups) == 0 {
		return
	}
	groups := util.MapGet(root, "proxy-groups")
	if groups == nil || groups.Kind != yaml.SequenceNode {
		return
	}
	var metaIndex map[string]NodeMeta // built lazily, only if a group needs it
	for _, g := range groups.Content {
		if g.Kind != yaml.MappingNode {
			continue
		}
		nameNode := util.MapGet(g, "name")
		if nameNode == nil {
			continue
		}
		setting, ok := asw.Groups[nameNode.Value]
		if !ok || !setting.Enabled {
			continue
		}
		alts := KeywordAlternatives(setting.Keyword)
		opts := CleanProtocolOptions(setting.Protocols)
		if len(alts) == 0 && len(opts) == 0 {
			continue
		}
		restricted := false
		if proxies := util.MapGet(g, "proxies"); proxies != nil && proxies.Kind == yaml.SequenceNode {
			matched := make([]*yaml.Node, 0, len(proxies.Content))
			for _, member := range proxies.Content {
				if len(alts) > 0 && !KeywordMatches(member.Value, alts) {
					continue
				}
				if len(opts) > 0 {
					if metaIndex == nil {
						metaIndex = BuildNodeMetaIndex(root)
					}
					meta, known := metaIndex[member.Value]
					if !ProtocolMatches(meta, known, opts) {
						continue
					}
				}
				matched = append(matched, member)
			}
			if len(matched) == 0 {
				continue
			}
			proxies.Content = matched
			restricted = true
		}
		// Members pulled in via providers / include-all are filtered
		// by keyword with mihomo's own filter (substring regex).
		// Protocol options cannot be applied to them: their protocol
		// facts exist only in the kernel at runtime, and mihomo's
		// group filter is name-based — provider-fed groups keep
		// keyword-only scoping.
		if len(alts) > 0 && (util.MapGet(g, "use") != nil || util.MapGet(g, "include-all") != nil ||
			util.MapGet(g, "include-all-proxies") != nil || util.MapGet(g, "include-all-providers") != nil) {
			util.MapSet(g, "filter", util.StrNode(KeywordFilterRegex(alts)))
			restricted = true
		}
		if !restricted {
			continue
		}
		// A manual (select) group becomes a url-test group over the
		// matched members, with the stability option set. A group
		// that is already automatic keeps its own health-check
		// tuning; only its membership was restricted above.
		typ := ""
		if t := util.MapGet(g, "type"); t != nil {
			typ = t.Value
		}
		if typ == "" || typ == "select" {
			util.MapSet(g, "type", util.StrNode("url-test"))
			util.MapSet(g, "url", util.StrNode("https://cp.cloudflare.com/generate_204"))
			util.MapSet(g, "expected-status", util.IntNode(204))
			util.MapSet(g, "interval", util.IntNode(180))
			util.MapSet(g, "timeout", util.IntNode(5000))
			util.MapSet(g, "max-failed-times", util.IntNode(3))
			util.MapSet(g, "tolerance", util.IntNode(100))
		}
	}
}

// Save writes the auto-switch store file.
func Save(dataDir string, cfg Config) error {
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(Path(dataDir), b, 0o644)
}
