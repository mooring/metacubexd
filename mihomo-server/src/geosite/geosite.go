package geosite

import (
	"fmt"
	"mxserver/src/util"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// The geosite database is a protobuf GeoSiteList: repeated entries,
// each entry a category/code name (the GEOSITE,<name> value) plus its
// domains. Domain types follow the v2ray format mihomo consumes:
// 0 keyword, 1 regex, 2 root domain (the value and its subdomains),
// 3 full (exact host). The Extend page's Geo dialog searches a typed
// domain against these entries and pages through all domains that
// share one matched name.
type Attribute struct {
	Key       string `json:"key"`
	BoolValue *bool  `json:"boolValue,omitempty"`
	IntValue  *int64 `json:"intValue,omitempty"`
}

type Domain struct {
	Type       int         `json:"type"`
	TypeName   string      `json:"typeName"`
	Value      string      `json:"value"`
	Attributes []Attribute `json:"attributes,omitempty"`
	Match      string      `json:"match,omitempty"`
}

type Entry struct {
	Name    string
	Domains []Domain
}

type DB struct {
	Entries []Entry
	ByName  map[string]int
}

func TypeName(t int) string {
	switch t {
	case 0:
		return "keyword"
	case 1:
		return "regex"
	case 2:
		return "domain"
	case 3:
		return "full"
	default:
		return "unknown"
	}
}

func readProtoVarint(b []byte, i int) (uint64, int, error) {
	var v uint64
	var shift uint
	for {
		if i >= len(b) {
			return 0, i, fmt.Errorf("truncated varint")
		}
		c := b[i]
		i++
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v, i, nil
		}
		shift += 7
		if shift >= 64 {
			return 0, i, fmt.Errorf("varint too long")
		}
	}
}

// forEachProtoField walks one protobuf message, handing each field to
// fn as (number, wire type, varint value, length-delimited bytes).
func forEachProtoField(b []byte, fn func(num, wt int, uv uint64, data []byte) error) error {
	i := 0
	for i < len(b) {
		key, ni, err := readProtoVarint(b, i)
		if err != nil {
			return err
		}
		i = ni
		num, wt := int(key>>3), int(key&7)
		switch wt {
		case 0:
			uv, ni, err := readProtoVarint(b, i)
			if err != nil {
				return err
			}
			i = ni
			if err := fn(num, wt, uv, nil); err != nil {
				return err
			}
		case 2:
			ln, ni, err := readProtoVarint(b, i)
			if err != nil {
				return err
			}
			i = ni
			if ln > uint64(len(b)-i) {
				return fmt.Errorf("truncated length-delimited field")
			}
			data := b[i : i+int(ln)]
			i += int(ln)
			if err := fn(num, wt, 0, data); err != nil {
				return err
			}
		case 1:
			if len(b)-i < 8 {
				return fmt.Errorf("truncated fixed64 field")
			}
			data := b[i : i+8]
			i += 8
			if err := fn(num, wt, 0, data); err != nil {
				return err
			}
		case 5:
			if len(b)-i < 4 {
				return fmt.Errorf("truncated fixed32 field")
			}
			data := b[i : i+4]
			i += 4
			if err := fn(num, wt, 0, data); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported wire type %d", wt)
		}
	}
	return nil
}

func parseGeoSiteAttribute(b []byte) Attribute {
	var attr Attribute
	_ = forEachProtoField(b, func(num, wt int, uv uint64, data []byte) error {
		switch {
		case num == 1 && wt == 2:
			attr.Key = string(data)
		case num == 2 && wt == 0:
			v := uv != 0
			attr.BoolValue = &v
		case num == 3 && wt == 0:
			v := int64(uv)
			attr.IntValue = &v
		}
		return nil
	})
	return attr
}

func parseGeoSiteDomain(b []byte) Domain {
	var d Domain
	_ = forEachProtoField(b, func(num, wt int, uv uint64, data []byte) error {
		switch {
		case num == 1 && wt == 0:
			d.Type = int(uv)
		case num == 2 && wt == 2:
			d.Value = string(data)
		case num == 3 && wt == 2:
			d.Attributes = append(d.Attributes, parseGeoSiteAttribute(data))
		}
		return nil
	})
	d.TypeName = TypeName(d.Type)
	return d
}

func ParseList(b []byte) (*DB, error) {
	db := &DB{ByName: map[string]int{}}
	err := forEachProtoField(b, func(num, wt int, uv uint64, data []byte) error {
		if num != 1 || wt != 2 {
			return nil
		}
		var entry Entry
		_ = forEachProtoField(data, func(fn, fwt int, fuv uint64, fdata []byte) error {
			switch {
			case fn == 1 && fwt == 2:
				entry.Name = string(fdata)
			case fn == 2 && fwt == 2:
				entry.Domains = append(entry.Domains, parseGeoSiteDomain(fdata))
			}
			return nil
		})
		if entry.Name == "" {
			return nil
		}
		if entry.Domains == nil {
			entry.Domains = []Domain{}
		}
		db.ByName[strings.ToUpper(entry.Name)] = len(db.Entries)
		db.Entries = append(db.Entries, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return db, nil
}

// Store loads and caches the parsed geosite.dat from a data dir,
// re-parsing only when the file's size or mtime changes. Ensure,
// when set, is called to fetch the file when it is missing.
type Store struct {
	DataDir string
	Ensure  func()

	mu   sync.Mutex
	db   *DB
	mod  time.Time
	size int64
}

// Invalidate drops the cached parse (after a geo update).
func (st *Store) Invalidate() {
	st.mu.Lock()
	st.db = nil
	st.mu.Unlock()
}

func (st *Store) Load() (*DB, error) {
	path := filepath.Join(st.DataDir, "geosite.dat")
	if !util.FileExists(path) && st.Ensure != nil {
		st.Ensure()
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("geosite.dat is not available: %v", err)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.db != nil && st.size == fi.Size() && st.mod.Equal(fi.ModTime()) {
		return st.db, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	db, err := ParseList(b)
	if err != nil {
		return nil, fmt.Errorf("parsing geosite.dat: %v", err)
	}
	st.db, st.mod, st.size = db, fi.ModTime(), fi.Size()
	return db, nil
}

func NormalizeDomainInput(raw string) string {
	host := strings.TrimSpace(strings.ToLower(raw))
	if host == "" {
		return ""
	}
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	if strings.Contains(host, "/") {
		host = strings.Split(host, "/")[0]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.Count(host, ":") == 1 {
		host = strings.Split(host, ":")[0]
	}
	host = strings.TrimPrefix(host, "*.")
	return strings.Trim(host, ". ")
}

// MatchDomain reports how a geosite domain entry matches the typed
// host. Lower priority is a stronger match. The final "contains"
// fallback lets a partially typed value (e.g. "gitee") still find the
// entries whose stored value contains it.
func MatchDomain(host string, d Domain) (priority int, kind string, ok bool) {
	value := strings.ToLower(d.Value)
	switch d.Type {
	case 3: // full: exact host
		if host == value {
			return 0, "full", true
		}
	case 2: // root domain: the value itself or any subdomain
		if host == value || strings.HasSuffix(host, "."+value) {
			return 1, "domain", true
		}
	case 1: // regex
		if matched, err := regexp.MatchString(value, host); err == nil && matched {
			return 2, "regex", true
		}
	case 0: // keyword: substring of the host
		if strings.Contains(host, value) {
			return 3, "keyword", true
		}
	}
	// Partial-typing fallback only: the stored value contains the
	// typed text (e.g. "gitee" finds "gitee.com"). The reverse
	// direction is NOT a match — "google.com" containing the stored
	// "le.com" or "o" is coincidence, not containment.
	if len(host) >= 3 && len(value) > len(host) && strings.Contains(value, host) {
		return 4, "contains", true
	}
	return 0, "", false
}

type SearchMatch struct {
	Name    string   `json:"name"`
	Count   int      `json:"count"`
	Match   string   `json:"match"`
	Matched []Domain `json:"matched"`
}

type NameMatch struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// SearchDomain finds the entries whose domains match host, best
// matches first, capped at 50. Each match carries up to three
// example domains, the entry's best ones.
func (db *DB) SearchDomain(host string) []SearchMatch {
	type hit struct {
		d        Domain
		priority int
	}
	type scored struct {
		match    SearchMatch
		priority int
		valueLen int
	}
	var found []scored
	for _, entry := range db.Entries {
		var hits []hit
		for _, d := range entry.Domains {
			priority, kind, ok := MatchDomain(host, d)
			if !ok {
				continue
			}
			m := d
			m.Match = kind
			hits = append(hits, hit{d: m, priority: priority})
		}
		if len(hits) == 0 {
			continue
		}
		// The entry's face is its BEST matches, not the first ones in
		// file order (GOOGLE's file starts with full subdomains, while
		// its decisive entry is the google.com root domain).
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].priority != hits[j].priority {
				return hits[i].priority < hits[j].priority
			}
			return len(hits[i].d.Value) < len(hits[j].d.Value)
		})
		best := hits[0]
		matched := make([]Domain, 0, 3)
		for _, h := range hits {
			if len(matched) >= 3 {
				break
			}
			matched = append(matched, h.d)
		}
		found = append(found, scored{
			match:    SearchMatch{Name: entry.Name, Count: len(entry.Domains), Match: best.d.Match, Matched: matched},
			priority: best.priority,
			valueLen: len(best.d.Value),
		})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].priority != found[j].priority {
			return found[i].priority < found[j].priority
		}
		if found[i].valueLen != found[j].valueLen {
			return found[i].valueLen < found[j].valueLen
		}
		return found[i].match.Name < found[j].match.Name
	})
	if len(found) > 50 {
		found = found[:50]
	}
	matches := make([]SearchMatch, 0, len(found))
	for _, f := range found {
		matches = append(matches, f.match)
	}
	return matches
}

// SearchNames returns the geosite names containing q
// (case-insensitive), prefix matches first, then alphabetical,
// capped at 50, plus the full match count.
func (db *DB) SearchNames(q string) ([]NameMatch, int) {
	q = strings.ToUpper(q)
	var names []NameMatch
	for _, entry := range db.Entries {
		if strings.Contains(strings.ToUpper(entry.Name), q) {
			names = append(names, NameMatch{Name: entry.Name, Count: len(entry.Domains)})
		}
	}
	sort.Slice(names, func(i, j int) bool {
		pi := strings.HasPrefix(strings.ToUpper(names[i].Name), q)
		pj := strings.HasPrefix(strings.ToUpper(names[j].Name), q)
		if pi != pj {
			return pi
		}
		return names[i].Name < names[j].Name
	})
	total := len(names)
	if len(names) > 50 {
		names = names[:50]
	}
	if names == nil {
		names = []NameMatch{}
	}
	return names, total
}

// Entry returns the named entry (case-insensitive).
func (db *DB) Entry(name string) (Entry, bool) {
	idx, ok := db.ByName[strings.ToUpper(name)]
	if !ok {
		return Entry{}, false
	}
	return db.Entries[idx], true
}
