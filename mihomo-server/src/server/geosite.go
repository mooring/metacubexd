package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mxserver/src/geosite"
	"mxserver/src/render"
	"mxserver/src/util"
)

func (s *Server) handleGeoSiteSearch(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("domain")
	host := geosite.NormalizeDomainInput(raw)
	if len(host) < 2 {
		util.WriteJSON(w, http.StatusOK, map[string]any{"query": raw, "domain": host, "total": 0, "matches": []geosite.SearchMatch{}})
		return
	}
	db, err := s.geo.Load()
	if err != nil {
		util.WriteErr(w, http.StatusNotFound, err)
		return
	}
	matches := db.SearchDomain(host)
	util.WriteJSON(w, http.StatusOK, map[string]any{"query": raw, "domain": host, "total": len(matches), "matches": matches})
}

// handleGeoSiteNames answers the dialog's geoname field: every
// geosite name containing the typed text (case-insensitive), prefix
// matches first, then alphabetical, capped at 50 with the full
// match count reported.
func (s *Server) handleGeoSiteNames(w http.ResponseWriter, r *http.Request) {
	q := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("q")))
	if q == "" {
		util.WriteJSON(w, http.StatusOK, map[string]any{"query": q, "total": 0, "names": []geosite.NameMatch{}})
		return
	}
	db, err := s.geo.Load()
	if err != nil {
		util.WriteErr(w, http.StatusNotFound, err)
		return
	}
	names, total := db.SearchNames(q)
	util.WriteJSON(w, http.StatusOK, map[string]any{"query": q, "total": total, "names": names})
}

func (s *Server) handleGeoSiteDomains(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("missing geosite name"))
		return
	}
	db, err := s.geo.Load()
	if err != nil {
		util.WriteErr(w, http.StatusNotFound, err)
		return
	}
	entry, ok := db.Entry(name)
	if !ok {
		util.WriteErr(w, http.StatusNotFound, fmt.Errorf("geosite name %q not found", name))
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	total := len(entry.Domains)
	pages := (total + pageSize - 1) / pageSize
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if end > total {
		end = total
	}
	domains := entry.Domains[start:end]
	if domains == nil {
		domains = []geosite.Domain{}
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{
		"name": entry.Name, "total": total, "page": page, "pageSize": pageSize, "pages": pages, "domains": domains,
	})
}

func (s *Server) handleGeoUpdate(w http.ResponseWriter, r *http.Request) {
	render.EnsureGeodata(s.cfg.DataDir, true)
	s.geo.Invalidate()
	files := []string{}
	for _, name := range render.GeodataFiles {
		if util.FileExists(filepath.Join(s.cfg.DataDir, name)) {
			files = append(files, name)
		}
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{"ok": len(files) > 0, "files": files})
}

func (s *Server) handleRuntimeConfig(w http.ResponseWriter, r *http.Request) {
	b, _ := os.ReadFile(filepath.Join(s.cfg.DataDir, "config.yaml"))
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Write(b) //nolint:errcheck
}
