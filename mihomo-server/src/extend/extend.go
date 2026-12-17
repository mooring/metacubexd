package extend

import (
	"log"
	"mxserver/src/util"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is a rules extend, in the shape Clash Verge uses: prepend
// rules run before a profile's own rules, append rules after them,
// and delete removes exact-matching rules from the profile's list.
// There is one global extend (applies to EVERY profile) plus an
// optional per-profile extend, which outranks the global one at
// render time; the stored profiles are never modified.
type Config struct {
	Prepend []string `yaml:"prepend" json:"prepend"`
	Append  []string `yaml:"append" json:"append"`
	Delete  []string `yaml:"delete" json:"delete"`
}

func Path(dataDir string) string {
	return filepath.Join(dataDir, "extend.yaml")
}

// ProfilePath is one profile's own extend file, next to the profile
// like its .rules/.meta.json sidecars. No .yaml suffix: the profile
// store lists *.yaml/*.yml as profiles, and this is not one.
func ProfilePath(profilesDir, name string) string {
	return filepath.Join(profilesDir, name+".extend")
}

// loadExtend reads the global extend file. A missing file is an empty
// extend; a malformed one is logged and ignored so a bad edit cannot
// take every profile's activation down with it.
// RuleTarget returns the proxy or group a rule line sends traffic
// to: the last comma field, skipping a trailing no-resolve option.
// Logical rules (AND/OR/NOT) contain commas inside their condition
// lists, but the target still follows the final comma.
func RuleTarget(line string) string {
	i := strings.LastIndex(line, ",")
	if i < 0 {
		return ""
	}
	target := strings.TrimSpace(line[i+1:])
	if target == "no-resolve" {
		rest := line[:i]
		j := strings.LastIndex(rest, ",")
		if j < 0 {
			return ""
		}
		target = strings.TrimSpace(rest[j+1:])
	}
	return target
}

// ProfileTargetNames collects every name an extend rule may target
// in a profile: its proxies and proxy-groups, plus the builtins.
func ProfileTargetNames(content []byte) map[string]bool {
	names := map[string]bool{"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true}
	doc, err := util.ParseDoc(content)
	if err != nil {
		return names
	}
	root := doc.Content[0]
	for _, key := range []string{"proxies", "proxy-groups"} {
		seq := util.MapGet(root, key)
		if seq == nil || seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range seq.Content {
			if nv := util.MapGet(item, "name"); nv != nil && nv.Value != "" {
				names[nv.Value] = true
			}
		}
	}
	return names
}

func Load(dataDir string) Config {
	return LoadFile(Path(dataDir))
}

// LoadFile reads one extend file (global or per-profile). A missing
// file is an empty extend; a malformed one is logged and ignored so
// a bad edit cannot take profile activation down with it.
func LoadFile(path string) Config {
	ext := Config{Prepend: []string{}, Append: []string{}, Delete: []string{}}
	b, err := os.ReadFile(path)
	if err != nil {
		return ext
	}
	var parsed Config
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		log.Printf("extend: ignoring malformed %s: %v", path, err)
		return ext
	}
	if parsed.Prepend != nil {
		ext.Prepend = parsed.Prepend
	}
	if parsed.Append != nil {
		ext.Append = parsed.Append
	}
	if parsed.Delete != nil {
		ext.Delete = parsed.Delete
	}
	return ext
}

func CleanRules(in []string) []string {
	out := []string{}
	for _, r := range in {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// Save writes the global extend file (the handler validates first).
func Save(dataDir string, cfg Config) error {
	return SaveFile(Path(dataDir), cfg)
}

// SaveFile writes one extend file (the handler validates first).
func SaveFile(path string, cfg Config) error {
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
