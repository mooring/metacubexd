package render

import (
	"mxserver/src/autoswitch"
	"mxserver/src/extend"
	"strings"
	"testing"
)

// Per-profile extend outranks global extend: profile prepend runs
// before global prepend, profile append before global append, and
// both delete lists remove exact-matching profile rules.
func TestRenderContentProfileExtendPriority(t *testing.T) {
	raw := []byte("proxies: []\nrules:\n  - DOMAIN,keep.example,DIRECT\n  - DOMAIN,gone-global.example,DIRECT\n  - DOMAIN,gone-profile.example,DIRECT\n  - MATCH,DIRECT\n")
	global := extend.Config{
		Prepend: []string{"DOMAIN,global-pre.example,DIRECT"},
		Append:  []string{"DOMAIN,global-app.example,DIRECT"},
		Delete:  []string{"DOMAIN,gone-global.example,DIRECT"},
	}
	profile := extend.Config{
		Prepend: []string{"DOMAIN,profile-pre.example,DIRECT"},
		Append:  []string{"DOMAIN,profile-app.example,DIRECT"},
		Delete:  []string{"DOMAIN,gone-profile.example,DIRECT"},
	}
	out, err := RenderContent(raw, []string{"DOMAIN,override.example,DIRECT"}, global, profile, autoswitch.Config{}, map[string]any{}, "127.0.0.1:9090", "s")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	order := []string{"profile-pre", "global-pre", "override.example", "keep.example", "MATCH,DIRECT", "profile-app", "global-app"}
	prev := -1
	for _, want := range order {
		i := strings.Index(s, want)
		if i < 0 {
			t.Fatalf("missing %q in rendered config:\n%s", want, s)
		}
		if i < prev {
			t.Fatalf("%q out of order in rendered config:\n%s", want, s)
		}
		prev = i
	}
	for _, gone := range []string{"gone-global", "gone-profile"} {
		if strings.Contains(s, gone) {
			t.Fatalf("deleted rule %q still present:\n%s", gone, s)
		}
	}
}

// A loopback -api-addr must be widened to all interfaces in the
// rendered config: with `external-controller: 127.0.0.1:9090` a
// dashboard loaded from another host gets "Backend unreachable"
// (observed on macOS 2026-12-23). An explicit non-loopback bind is
// kept as written.
func TestRenderContentControllerBind(t *testing.T) {
	raw := []byte("mixed-port: 7890\nrules:\n  - MATCH,DIRECT\n")
	for apiAddr, want := range map[string]string{
		"127.0.0.1:9090":   "0.0.0.0:9090",
		"localhost:9090":   "0.0.0.0:9090",
		"0.0.0.0:9090":     "0.0.0.0:9090",
		"[::1]:9090":       "0.0.0.0:9090",
		"192.168.0.3:9090": "192.168.0.3:9090",
	} {
		out, err := RenderContent(raw, nil, extend.Config{}, extend.Config{}, autoswitch.Config{}, map[string]any{}, apiAddr, "s")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), "external-controller: "+want+"\n") {
			t.Errorf("api-addr %q: want external-controller %q, got:\n%s", apiAddr, want, out)
		}
	}
}
