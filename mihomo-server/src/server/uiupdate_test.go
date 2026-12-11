package server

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

func TestUIUpdateHandlers(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"index.html":     "new",
		"ui-version.txt": "1.280.1\n",
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	sum := sha256.Sum256(buf.Bytes())

	mux := http.NewServeMux()
	mux.HandleFunc("/version.json", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"version": "1.280.1", "zip": "ui.zip",
			"sha256": hex.EncodeToString(sum[:]),
		})
	})
	mux.HandleFunc("/ui.zip", func(w http.ResponseWriter, r *http.Request) {
		w.Write(buf.Bytes())
	})
	manifest := httptest.NewServer(mux)
	defer manifest.Close()
	t.Setenv("MX_UI_UPDATE_URL", manifest.URL+"/version.json")

	uiDir := filepath.Join(t.TempDir(), "ui")
	os.MkdirAll(uiDir, 0o755)
	os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(uiDir, "ui-version.txt"), []byte("1.278.1\n"), 0o644)

	s := &Server{cfg: Config{UIDir: uiDir}}

	rec := httptest.NewRecorder()
	s.handleUIUpdateCheck(rec, httptest.NewRequest("GET", "/api/control/ui/update-check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("check code %d body %s", rec.Code, rec.Body)
	}
	var st struct {
		Current         string `json:"current"`
		Latest          string `json:"latest"`
		UpdateAvailable bool   `json:"updateAvailable"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Current != "1.278.1" || st.Latest != "1.280.1" || !st.UpdateAvailable {
		t.Fatalf("status %+v", st)
	}

	rec = httptest.NewRecorder()
	s.handleUIUpdate(rec, httptest.NewRequest("POST", "/api/control/ui/update", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("update code %d body %s", rec.Code, rec.Body)
	}
	var res struct {
		Version string `json:"version"`
	}
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Version != "1.280.1" {
		t.Fatalf("result %+v", res)
	}
	b, _ := os.ReadFile(filepath.Join(uiDir, "index.html"))
	if string(b) != "new" {
		t.Fatalf("index %q", b)
	}
}
