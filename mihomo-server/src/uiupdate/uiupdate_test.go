package uiupdate

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.280.1", "1.278.1", 1},
		{"v1.280.1", "1.280.1", 0},
		{"1.278.1", "1.280.1", -1},
		{"1.280", "1.280.0", 0},
		{"1.280.1", "1.280", 1},
		{"2.0.0", "1.999.9", 1},
		{"", "1.0.0", -1},
		{"1.0.0", "", 1},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	dst := t.TempDir()
	zb := makeZip(t, map[string]string{"../evil.txt": "x", "index.html": "hi"})
	if err := ExtractZip(zb, dst); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dst), "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("evil.txt escaped destination")
	}
	zb = makeZip(t, map[string]string{"/abs.txt": "x"})
	if err := ExtractZip(zb, dst); err == nil {
		t.Fatal("expected absolute path rejection")
	}
}

func TestExtractZipOK(t *testing.T) {
	dst := t.TempDir()
	zb := makeZip(t, map[string]string{"index.html": "hi", "_nuxt/a.js": "js"})
	if err := ExtractZip(zb, dst); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dst, "_nuxt", "a.js"))
	if err != nil || string(b) != "js" {
		t.Fatalf("a.js = %q, %v", b, err)
	}
}

func serveManifest(t *testing.T, version string, zb []byte, sha string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/version.json", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Manifest{Version: version, Zip: "ui.zip", SHA256: sha})
	})
	mux.HandleFunc("/ui.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Write(zb)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestCheckAndUpdate(t *testing.T) {
	zb := makeZip(t, map[string]string{
		"index.html":     "new",
		"200.html":       "new",
		"ui-version.txt": "1.280.1\n",
	})
	sum := sha256.Sum256(zb)
	srv := serveManifest(t, "1.280.1", zb, hex.EncodeToString(sum[:]))

	base := t.TempDir()
	uiDir := filepath.Join(base, "ui")
	os.MkdirAll(uiDir, 0o755)
	os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(uiDir, "ui-version.txt"), []byte("1.278.1\n"), 0o644)

	u := &Updater{UIDir: uiDir, ManifestURL: srv.URL + "/version.json"}
	st, err := u.Check()
	if err != nil {
		t.Fatal(err)
	}
	if st.Current != "1.278.1" || st.Latest != "1.280.1" || !st.UpdateAvailable {
		t.Fatalf("status = %+v", st)
	}
	ver, err := u.Update()
	if err != nil {
		t.Fatal(err)
	}
	if ver != "1.280.1" {
		t.Fatalf("version = %q", ver)
	}
	if got := CurrentVersion(uiDir); got != "1.280.1" {
		t.Fatalf("current after update = %q", got)
	}
	b, _ := os.ReadFile(filepath.Join(uiDir, "index.html"))
	if string(b) != "new" {
		t.Fatalf("index = %q", b)
	}
	b, err = os.ReadFile(filepath.Join(base, "ui.bak", "index.html"))
	if err != nil || string(b) != "old" {
		t.Fatalf("backup index = %q, %v", b, err)
	}
	// Second check: no update available.
	st, err = u.Check()
	if err != nil || st.UpdateAvailable {
		t.Fatalf("status after = %+v, %v", st, err)
	}
}

func TestUpdateRejectsBadSHA(t *testing.T) {
	zb := makeZip(t, map[string]string{"index.html": "new"})
	srv := serveManifest(t, "1.280.1", zb, "0000")
	base := t.TempDir()
	uiDir := filepath.Join(base, "ui")
	os.MkdirAll(uiDir, 0o755)
	os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("old"), 0o644)
	u := &Updater{UIDir: uiDir, ManifestURL: srv.URL + "/version.json"}
	if _, err := u.Update(); err == nil {
		t.Fatal("expected sha mismatch error")
	}
	b, _ := os.ReadFile(filepath.Join(uiDir, "index.html"))
	if string(b) != "old" {
		t.Fatalf("ui changed despite bad sha: %q", b)
	}
}

func TestUpdateRejectsMissingIndex(t *testing.T) {
	zb := makeZip(t, map[string]string{"readme.txt": "x"})
	sum := sha256.Sum256(zb)
	srv := serveManifest(t, "1.280.1", zb, hex.EncodeToString(sum[:]))
	base := t.TempDir()
	uiDir := filepath.Join(base, "ui")
	os.MkdirAll(uiDir, 0o755)
	os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("old"), 0o644)
	u := &Updater{UIDir: uiDir, ManifestURL: srv.URL + "/version.json"}
	if _, err := u.Update(); err == nil {
		t.Fatal("expected missing index error")
	}
	b, _ := os.ReadFile(filepath.Join(uiDir, "index.html"))
	if string(b) != "old" {
		t.Fatalf("ui changed: %q", b)
	}
}

func TestCurrentVersionMissing(t *testing.T) {
	if got := CurrentVersion(t.TempDir()); got != "" {
		t.Fatalf("got %q", got)
	}
}
