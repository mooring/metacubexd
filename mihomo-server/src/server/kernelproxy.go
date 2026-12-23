package server

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
)

// kernelProxyPath is the same-origin prefix under which mxserver
// reverse-proxies the mihomo kernel API. The kernel binds loopback
// by default (127.0.0.1:9090), so a dashboard served to a browser on
// another machine cannot reach it directly — and on a cloud host the
// 9090 port is usually firewalled anyway. Proxying through the
// mxserver origin means only the UI port (8081) needs exposing; the
// kernel secret still gates every request, exactly as it would on a
// direct connection (bearer header for HTTP, ?token= for WebSocket).
const kernelProxyPath = "/api/kernel"

// kernelProxyTarget normalizes the configured external-controller
// address into a dialable loopback target: wildcard binds
// (0.0.0.0 / [::] / empty host) are reached via 127.0.0.1.
func kernelProxyTarget(apiAddr string) string {
	host, port, err := net.SplitHostPort(apiAddr)
	if err != nil {
		// Bare port or bare host without a port.
		if _, err := net.LookupPort("tcp", apiAddr); err == nil {
			return net.JoinHostPort("127.0.0.1", apiAddr)
		}
		return net.JoinHostPort(apiAddr, "9090")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// kernelProxyHandler reverse-proxies /api/kernel/* to the kernel
// API, stripping the prefix. httputil.ReverseProxy handles the
// WebSocket upgrade used by /traffic, /memory, /logs and
// /connections; FlushInterval -1 streams responses immediately.
// parseServerSideTarget validates a user-supplied server-side
// address ("127.0.0.1:9090") that mxserver should dial from its own
// host, so a dashboard on another machine can reach a kernel that
// only listens on the server's loopback. Loopback hosts only —
// anything else would turn mxserver into an SSRF relay into its LAN.
func parseServerSideTarget(addr string) (string, bool) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", false
	}
	switch host {
	case "127.0.0.1", "localhost", "::1":
	default:
		return "", false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port), true
}

func (s *Server) kernelProxyHandler() http.Handler {
	target := kernelProxyTarget(s.cfg.APIAddr)
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			// Optional server-side target segment:
			// /api/kernel/@127.0.0.1:9090/version dials that loopback
			// address from THIS host (the mxserver machine), not from
			// the browser's machine. Invalid/non-loopback targets fall
			// back to the managed kernel address.
			tgt := target
			path := strings.TrimPrefix(pr.In.URL.Path, kernelProxyPath)
			if strings.HasPrefix(path, "/@") {
				rest := path[2:]
				seg, tail, _ := strings.Cut(rest, "/")
				if parsed, ok := parseServerSideTarget(seg); ok {
					tgt = parsed
					path = "/" + tail
				}
			}
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = tgt
			pr.Out.URL.Path = path
			if pr.Out.URL.Path == "" {
				pr.Out.URL.Path = "/"
			}
			pr.Out.Host = tgt
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprintf(w, `{"message":"kernel unreachable via mxserver proxy: %s"}`, err)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reject an explicit non-loopback server-side target outright
		// instead of silently proxying somewhere else.
		path := strings.TrimPrefix(r.URL.Path, kernelProxyPath)
		if strings.HasPrefix(path, "/@") {
			seg, _, _ := strings.Cut(path[2:], "/")
			if _, ok := parseServerSideTarget(seg); !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, `{"message":"server-side target must be a loopback address (127.0.0.1:port)"}`)
				return
			}
		}
		proxy.ServeHTTP(w, r)
	})
}

// defaultBackendURL is what config.js hands the dashboard as its
// default backend: the same-origin kernel proxy on whatever host
// the browser used to reach mxserver, so it works from any machine
// without exposing the kernel port.
func defaultBackendURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + kernelProxyPath
}
