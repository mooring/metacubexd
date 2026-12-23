package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKernelProxyTarget(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:9090":   "127.0.0.1:9090",
		"0.0.0.0:9090":     "127.0.0.1:9090",
		"[::]:9090":        "127.0.0.1:9090",
		":9091":            "127.0.0.1:9091",
		"192.168.0.2:9090": "192.168.0.2:9090",
	}
	for in, want := range cases {
		if got := kernelProxyTarget(in); got != want {
			t.Errorf("kernelProxyTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKernelProxyForwardsPrefixStrippedWithAuth(t *testing.T) {
	var gotPath, gotAuth, gotQuery string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		fmt.Fprint(w, `{"meta":true,"version":"v1.19.35"}`)
	}))
	defer backend.Close()

	s := &Server{cfg: Config{APIAddr: strings.TrimPrefix(backend.URL, "http://")}}
	req := httptest.NewRequest("GET", "/api/kernel/version?token=abc", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	rec := httptest.NewRecorder()
	s.kernelProxyHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if gotPath != "/version" || gotAuth != "Bearer s3cret" || gotQuery != "token=abc" {
		t.Errorf("backend saw path=%q auth=%q query=%q", gotPath, gotAuth, gotQuery)
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), "v1.19.35") {
		t.Errorf("body = %s", body)
	}
}

func TestKernelProxyUnreachableIs502(t *testing.T) {
	s := &Server{cfg: Config{APIAddr: "127.0.0.1:1"}}
	req := httptest.NewRequest("GET", "/api/kernel/version", nil)
	rec := httptest.NewRecorder()
	s.kernelProxyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}

func TestDefaultBackendURLUsesRequestHost(t *testing.T) {
	req := httptest.NewRequest("GET", "http://106.55.238.69:8081/config.js", nil)
	if got, want := defaultBackendURL(req), "http://106.55.238.69:8081/api/kernel"; got != want {
		t.Errorf("defaultBackendURL = %q, want %q", got, want)
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	if got, want := defaultBackendURL(req), "https://106.55.238.69:8081/api/kernel"; got != want {
		t.Errorf("defaultBackendURL (https) = %q, want %q", got, want)
	}
}

func TestParseServerSideTarget(t *testing.T) {
	for addr, want := range map[string]string{
		"127.0.0.1:9090": "127.0.0.1:9090",
		"localhost:9091": "127.0.0.1:9091",
		"[::1]:9090":     "[::1]:9090",
	} {
		got, ok := parseServerSideTarget(addr)
		if !ok || got != want {
			t.Errorf("parseServerSideTarget(%q) = %q,%v want %q,true", addr, got, ok, want)
		}
	}
	for _, addr := range []string{
		"192.168.0.19:9090", "0.0.0.0:9090", "example.com:9090",
		"127.0.0.1:0", "127.0.0.1:99999", "127.0.0.1", "127.0.0.1:abc", "",
	} {
		if got, ok := parseServerSideTarget(addr); ok {
			t.Errorf("parseServerSideTarget(%q) = %q,true want rejected", addr, got)
		}
	}
}
