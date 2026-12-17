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
