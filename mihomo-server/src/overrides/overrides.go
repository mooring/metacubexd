package overrides

import (
	"log"
	"mxserver/src/util"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

func Path(dataDir string) string {
	return filepath.Join(dataDir, "config-overrides.yaml")
}

// loadConfigOverrides reads the global store. A missing file is an
// empty store; a malformed one is logged and ignored so a bad edit
// cannot take every profile's activation down with it.
func Load(dataDir string) map[string]any {
	out := map[string]any{}
	b, err := os.ReadFile(Path(dataDir))
	if err != nil {
		return out
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		log.Printf("config-overrides: ignoring malformed %s: %v", Path(dataDir), err)
		return out
	}
	for k, v := range parsed {
		out[k] = v
	}
	return out
}

func Save(dataDir string, m map[string]any) error {
	out, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(Path(dataDir), out, 0o644)
}

// setConfigOverride merges one key into the global store, with the
// same semantics applySectionValue applies at render time.
func Set(dataDir string, key string, value any) error {
	m := Load(dataDir)
	if value == nil {
		delete(m, key)
	} else if obj, isObj := value.(map[string]any); isObj {
		cur, _ := m[key].(map[string]any)
		if cur == nil {
			cur = map[string]any{}
		}
		for k, v := range obj {
			if v == nil {
				delete(cur, k)
			} else {
				cur[k] = v
			}
		}
		m[key] = cur
	} else {
		m[key] = value
	}
	return Save(dataDir, m)
}

// applySectionValue sets one top-level key on a config document:
// map values merge into an existing mapping key-by-key (a null
// sub-value clears that sub-key — the config page persists the same
// PARTIAL value it hot-applied, so replacing the whole section
// would drop sibling fields); scalars and arrays replace; a null
// value deletes the key.
func ApplySectionValue(root *yaml.Node, key string, value any) error {
	if value == nil {
		util.MapDelete(root, key)
		return nil
	}
	if obj, isObj := value.(map[string]any); isObj {
		if existing := util.MapGet(root, key); existing != nil && existing.Kind == yaml.MappingNode {
			keys := make([]string, 0, len(obj))
			for k := range obj {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if obj[k] == nil {
					util.MapDelete(existing, k)
					continue
				}
				child, err := util.JSONToYAML(obj[k])
				if err != nil {
					return err
				}
				util.MapSet(existing, k, child)
			}
			return nil
		}
	}
	node, err := util.JSONToYAML(value)
	if err != nil {
		return err
	}
	util.MapSet(root, key, node)
	return nil
}
