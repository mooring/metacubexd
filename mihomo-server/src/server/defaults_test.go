package server

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseEnvFile(t *testing.T) {
	got := parseEnvFile("# comment\n" +
		"CONTROL_TOKEN=abc123\n" +
		"export CLASH_SECRET=\"s3cret\"\n" +
		"MX_ADDR=':8081'\n" +
		"\n" +
		"EMPTY=\n" +
		"NOEQUALS\n" +
		"SPACED = value with spaces \n")
	want := map[string]string{
		"CONTROL_TOKEN": "abc123",
		"CLASH_SECRET":  "s3cret",
		"MX_ADDR":       ":8081",
		"EMPTY":         "",
		"SPACED":        "value with spaces",
	}
	if len(got) != len(want) {
		t.Fatalf("parseEnvFile = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("parseEnvFile[%q] = %q, want %q", k, got[k], v)
		}
	}
}

func TestDefaultBaseDir(t *testing.T) {
	// Windows: %AppData%\mxserver (os.UserConfigDir is %AppData% there).
	if got := defaultBaseDir("windows", `C:\Users\niu\AppData\Roaming`); got != filepath.Join(`C:\Users\niu\AppData\Roaming`, "mxserver") {
		t.Errorf("windows base = %q", got)
	}
	// Other platforms keep the historical relative-dir behavior.
	if got := defaultBaseDir("linux", "/home/niu/.config"); got != "" {
		t.Errorf("linux base = %q, want empty", got)
	}
	if got := defaultBaseDir("darwin", "/Users/niu/Library/Application Support"); got != "" {
		t.Errorf("darwin base = %q, want empty", got)
	}
	if got := defaultBaseDir("windows", ""); got != "" {
		t.Errorf("windows without config dir = %q, want empty", got)
	}
}

func TestDefaultDirs(t *testing.T) {
	data, profiles, ui := defaultDirs("windows", `C:\Users\niu\AppData\Roaming`)
	base := filepath.Join(`C:\Users\niu\AppData\Roaming`, "mxserver")
	if data != filepath.Join(base, "data") || profiles != filepath.Join(base, "profiles") || ui != filepath.Join(base, "ui") {
		t.Errorf("windows dirs = %q %q %q", data, profiles, ui)
	}
	data, profiles, ui = defaultDirs("linux", "/home/niu/.config")
	if data != "./data" || profiles != "./profiles" || ui != "./ui" {
		t.Errorf("linux dirs = %q %q %q", data, profiles, ui)
	}
}

func TestMihomoCandidates(t *testing.T) {
	win := mihomoCandidates("", `C:\mx\data`, `C:\mx`, "windows")
	for _, want := range []string{filepath.Join(`C:\mx`, "mihomo.exe"), filepath.Join(`C:\mx\data`, "mihomo.exe")} {
		found := false
		for _, c := range win {
			if c == want {
				found = true
			}
		}
		if !found {
			t.Errorf("windows candidates %v missing %q", win, want)
		}
	}
	// Explicit path always wins (first candidate).
	if got := mihomoCandidates("/opt/mihomo", "/d", "/e", "linux"); len(got) == 0 || got[0] != "/opt/mihomo" {
		t.Errorf("explicit candidate = %v", got)
	}
	lin := mihomoCandidates("", "/var/lib/mihomo-server/data", "/usr/local/bin", "linux")
	joined := strings.Join(lin, " ")
	if !strings.Contains(joined, filepath.Join("/var/lib/mihomo-server/data", "mihomo")) {
		t.Errorf("linux candidates = %v", lin)
	}
}

func TestServiceArgs(t *testing.T) {
	base := `C:\Users\niu\AppData\Roaming\mxserver`
	args := serviceArgs(base, base)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-addr :8081",
		"-data " + filepath.Join(base, "data"),
		"-profiles " + filepath.Join(base, "profiles"),
		"-ui " + filepath.Join(base, "ui"),
		"-mihomo " + filepath.Join(base, "mihomo.exe"),
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("serviceArgs = %v, missing %q", args, want)
		}
	}
}

func TestInitEnvContent(t *testing.T) {
	content := initEnvContent(":8081")
	env := parseEnvFile(content)
	if env["MX_ADDR"] != ":8081" {
		t.Errorf("MX_ADDR = %q", env["MX_ADDR"])
	}
	if len(env["CONTROL_TOKEN"]) < 16 || len(env["CLASH_SECRET"]) < 16 {
		t.Errorf("tokens too short: %v", env)
	}
	if env["CONTROL_TOKEN"] == env["CLASH_SECRET"] {
		t.Error("control token and clash secret must differ")
	}
}
