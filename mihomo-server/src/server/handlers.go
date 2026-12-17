package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mxserver/src/autoswitch"
	"mxserver/src/extend"
	"mxserver/src/kernelver"
	"mxserver/src/profiles"
	"mxserver/src/render"
	"mxserver/src/util"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	running, pid := s.kernel.Status()
	util.WriteJSON(w, http.StatusOK, map[string]any{
		"kernelRunning": running,
		"kernelPid":     pid,
		"activeProfile": s.profiles.ActiveName(),
		"apiAddr":       s.cfg.APIAddr,
	})
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, name := range s.profiles.Names() {
		out = append(out, s.profiles.Meta(name))
	}
	util.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	content, err := os.ReadFile(s.profiles.Path(name))
	if err != nil {
		util.WriteErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{
		"meta": s.profiles.Meta(name), "content": string(content),
	})
}

const minimalProfile = `proxies: []
proxy-groups:
  - name: PROXY
    type: select
    proxies:
      - DIRECT
rules:
  - MATCH,PROXY
`

func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string  `json:"name"`
		Content *string `json:"content"`
		Type    string  `json:"type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Type != "" && req.Type != "local" {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("profile type %q is not supported by mxserver (local and remote only)", req.Type))
		return
	}
	name, err := profiles.SanitizeName(req.Name)
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if util.FileExists(s.profiles.Path(name)) {
		util.WriteErr(w, http.StatusConflict, fmt.Errorf("profile %s already exists", name))
		return
	}
	content := minimalProfile
	if req.Content != nil {
		content = *req.Content
	}
	if _, err := util.ParseDoc([]byte(content)); err != nil {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("not a valid mihomo YAML: %w", err))
		return
	}
	if err := os.WriteFile(s.profiles.Path(name), []byte(content), 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.profiles.Meta(name))
}

func (s *Server) handlePutProfile(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	// The dashboard sends a JSON update ({name?, content?, updateInterval?});
	// curl users PUT the raw YAML body. Branch on the content type.
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		s.updateProfileJSON(w, r, name)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if _, err := util.ParseDoc(body); err != nil {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("not a valid mihomo YAML: %w", err))
		return
	}
	if err := os.WriteFile(s.profiles.Path(name), body, 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{"name": name, "size": len(body)})
}

func (s *Server) updateProfileJSON(w http.ResponseWriter, r *http.Request, name string) {
	if !util.FileExists(s.profiles.Path(name)) {
		util.WriteErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	var req struct {
		Name           *string `json:"name"`
		Content        *string `json:"content"`
		UpdateInterval *int    `json:"updateInterval"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Content != nil {
		if _, err := util.ParseDoc([]byte(*req.Content)); err != nil {
			util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("not a valid mihomo YAML: %w", err))
			return
		}
		if err := os.WriteFile(s.profiles.Path(name), []byte(*req.Content), 0o644); err != nil {
			util.WriteErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if req.UpdateInterval != nil {
		sc := s.profiles.LoadSidecar(name)
		sc.UpdateInterval = *req.UpdateInterval
		s.profiles.SaveSidecar(name, sc)
	}
	if req.Name != nil && *req.Name != name {
		newName, err := profiles.SanitizeName(*req.Name)
		if err != nil {
			util.WriteErr(w, http.StatusBadRequest, err)
			return
		}
		if util.FileExists(s.profiles.Path(newName)) {
			util.WriteErr(w, http.StatusConflict, fmt.Errorf("profile %s already exists", newName))
			return
		}
		os.Rename(s.profiles.Path(name), s.profiles.Path(newName))             //nolint:errcheck
		os.Rename(s.profiles.MetaPath(name), s.profiles.MetaPath(newName))     //nolint:errcheck
		os.Rename(s.profiles.RulesPath(name), s.profiles.RulesPath(newName))   //nolint:errcheck
		os.Rename(s.profiles.ExtendPath(name), s.profiles.ExtendPath(newName)) //nolint:errcheck
		if s.profiles.ActiveName() == name {
			os.WriteFile(filepath.Join(s.cfg.DataDir, "active.txt"), []byte(newName+"\n"), 0o644) //nolint:errcheck
		}
		name = newName
	}
	util.WriteJSON(w, http.StatusOK, s.profiles.Meta(name))
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if name == s.profiles.ActiveName() {
		util.WriteErr(w, http.StatusConflict, fmt.Errorf("profile %s is active; activate another one first", name))
		return
	}
	os.Remove(s.profiles.Path(name))
	os.Remove(s.profiles.RulesPath(name))
	os.Remove(s.profiles.ExtendPath(name))
	os.Remove(s.profiles.MetaPath(name))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDuplicateProfile(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	content, err := os.ReadFile(s.profiles.Path(name))
	if err != nil {
		util.WriteErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	json.NewDecoder(r.Body).Decode(&req) //nolint:errcheck — body is optional
	base := strings.ReplaceAll(strings.TrimSpace(req.Name), " ", "-")
	if base == "" {
		base = name + "-copy"
	}
	base, err = profiles.SanitizeName(base)
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	target := base
	for i := 2; util.FileExists(s.profiles.Path(target)); i++ {
		target = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.WriteFile(s.profiles.Path(target), content, 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	if sc := s.profiles.LoadSidecar(name); sc != (profiles.Sidecar{}) {
		s.profiles.SaveSidecar(target, sc)
	}
	if rules, err := os.ReadFile(s.profiles.RulesPath(name)); err == nil {
		os.WriteFile(s.profiles.RulesPath(target), rules, 0o644) //nolint:errcheck
	}
	if ext, err := os.ReadFile(s.profiles.ExtendPath(name)); err == nil {
		os.WriteFile(s.profiles.ExtendPath(target), ext, 0o644) //nolint:errcheck
	}
	util.WriteJSON(w, http.StatusOK, s.profiles.Meta(target))
}

func (s *Server) handleImportURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	name, err := profiles.SanitizeName(req.Name)
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	body, userinfo, err := s.profiles.FetchSubscription(req.URL)
	if err != nil {
		util.WriteErr(w, http.StatusBadGateway, err)
		return
	}
	if err := os.WriteFile(s.profiles.Path(name), body, 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	sc := s.profiles.LoadSidecar(name)
	sc.URL = req.URL
	sc.Userinfo = userinfo
	s.profiles.SaveSidecar(name, sc)
	util.WriteJSON(w, http.StatusOK, map[string]any{
		"name": name, "size": len(body),
		"subscriptionUserinfo": userinfo,
	})
}

// handleImportUI serves the dashboard's POST /profiles/import {url, name?}.
func (s *Server) handleImportUI(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL  string  `json:"url"`
		Name *string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	var name string
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		var err error
		name, err = profiles.SanitizeName(*req.Name)
		if err != nil {
			util.WriteErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		// Derive a name from the URL's last path segment (or host).
		raw := req.URL
		if u, err := reqURLPath(raw); err == nil {
			raw = u
		}
		derived, derr := profiles.SanitizeName(raw)
		if derr != nil || derived == "" {
			derived = "imported"
		}
		name = derived
		for i := 2; util.FileExists(s.profiles.Path(name)); i++ {
			name = fmt.Sprintf("%s-%d", derived, i)
		}
	}
	if err := s.profiles.ImportSubscription(name, req.URL); err != nil {
		util.WriteErr(w, http.StatusBadGateway, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.profiles.Meta(name))
}

func reqURLPath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	base := path.Base(u.Path)
	if base == "." || base == "/" || base == "" {
		base = u.Hostname()
	}
	return base, nil
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	sc := s.profiles.LoadSidecar(name)
	if sc.URL == "" {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("profile %s has no subscription URL to refresh from", name))
		return
	}
	if err := s.profiles.ImportSubscription(name, sc.URL); err != nil {
		util.WriteErr(w, http.StatusBadGateway, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.profiles.Meta(name))
}

func (s *Server) handleRefreshAndActivate(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	sc := s.profiles.LoadSidecar(name)
	if sc.URL == "" {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("profile %s has no subscription URL to refresh from", name))
		return
	}
	if err := s.profiles.ImportSubscription(name, sc.URL); err != nil {
		util.WriteErr(w, http.StatusBadGateway, err)
		return
	}
	if err := s.activate(name); err != nil {
		util.WriteErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{
		"meta": s.profiles.Meta(name), "kernel": s.kernelState(),
	})
}

func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	// The dashboard expects a ValidateResult body either way (its HTTP
	// client throws on non-2xx), so failures are reported in-band.
	fail := func(err error) {
		util.WriteJSON(w, http.StatusOK, map[string]any{"valid": false, "message": err.Error()})
	}
	out, err := render.BuildConfig(s.profiles, s.cfg.DataDir, s.cfg.APIAddr, s.cfg.Secret, name)
	if err != nil {
		fail(err)
		return
	}
	render.EnsureGeodata(s.cfg.DataDir, false)
	tmpPath := filepath.Join(s.cfg.DataDir, "validate.tmp.yaml")
	if err := os.WriteFile(tmpPath, out, 0o644); err != nil {
		fail(err)
		return
	}
	defer os.Remove(tmpPath)
	if err := render.ValidateConfigFile(s.cfg.MihomoBin, s.cfg.DataDir, s.cfg.Validate, tmpPath); err != nil {
		fail(err)
		return
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{"valid": true, "message": "ok"})
}

func (s *Server) handleActivate(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if _, err := os.Stat(s.profiles.Path(name)); err != nil {
		util.WriteErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	if err := s.activate(name); err != nil {
		util.WriteErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.kernelState())
}

func (s *Server) handleGetRules(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	rules := s.profiles.ReadOverrides(name)
	if rules == nil {
		rules = []string{}
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{"profile": name, "rules": rules})
}

// saveRules writes the override file; if the profile is active it is
// re-activated so the change takes effect immediately.
func (s *Server) saveRules(w http.ResponseWriter, name string, rules []string) {
	content := strings.Join(rules, "\n")
	if content != "" {
		content += "\n"
	}
	if err := os.WriteFile(s.profiles.RulesPath(name), []byte(content), 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	resp := map[string]any{"profile": name, "rules": rules, "applied": false}
	if name == s.profiles.ActiveName() {
		if err := s.activate(name); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, fmt.Errorf("rules saved but activation failed: %w", err))
			return
		}
		resp["applied"] = true
	}
	util.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutRules(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		Rules []string `json:"rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	s.saveRules(w, name, req.Rules)
}

func (s *Server) handleAppendRules(w http.ResponseWriter, r *http.Request) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		Rule  string   `json:"rule"`
		Rules []string `json:"rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	rules := s.profiles.ReadOverrides(name)
	if req.Rule != "" {
		rules = append(rules, req.Rule)
	}
	rules = append(rules, req.Rules...)
	s.saveRules(w, name, rules)
}

func (s *Server) handleKernel(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var err error
		switch action {
		case "start":
			s.renderActive()
			err = s.kernel.Start()
		case "stop":
			err = s.kernel.Stop()
		case "restart":
			s.renderActive()
			err = s.kernel.Restart()
		}
		if err != nil {
			util.WriteErr(w, http.StatusInternalServerError, err)
			return
		}
		util.WriteJSON(w, http.StatusOK, s.kernelState())
	}
}

func (s *Server) handleKernelStatus(w http.ResponseWriter, r *http.Request) {
	util.WriteJSON(w, http.StatusOK, s.kernelState())
}

// handleKernelRollback restores the config.yaml.bak left by the previous
// activation and restarts the kernel on it.
func (s *Server) handleKernelRollback(w http.ResponseWriter, r *http.Request) {
	cfgPath := filepath.Join(s.cfg.DataDir, "config.yaml")
	bak, err := os.ReadFile(cfgPath + ".bak")
	if err != nil {
		util.WriteErr(w, http.StatusNotFound, fmt.Errorf("no backup config to roll back to"))
		return
	}
	if err := os.WriteFile(cfgPath, bak, 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.restartOrStart(); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.kernelState())
}

// handleKernelRecover resets the running config to a minimal direct-only
// one — the last-resort escape hatch when even the backup is bad.
func (s *Server) handleKernelRecover(w http.ResponseWriter, r *http.Request) {
	out, err := render.RenderContent([]byte(minimalProfile), nil, extend.Config{}, extend.Config{}, autoswitch.Config{}, map[string]any{}, s.cfg.APIAddr, s.cfg.Secret)
	if err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	cfgPath := filepath.Join(s.cfg.DataDir, "config.yaml")
	if cur, err := os.ReadFile(cfgPath); err == nil {
		os.WriteFile(cfgPath+".bak", cur, 0o644) //nolint:errcheck
	}
	tmpPath := cfgPath + ".tmp"
	if err := os.WriteFile(tmpPath, out, 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := render.ValidateConfigFile(s.cfg.MihomoBin, s.cfg.DataDir, s.cfg.Validate, tmpPath); err != nil {
		os.Remove(tmpPath)
		util.WriteErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	os.Remove(filepath.Join(s.cfg.DataDir, "active.txt"))
	if err := s.restartOrStart(); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.kernelState())
}

func (s *Server) restartOrStart() error {
	if ok, _ := s.kernel.Status(); ok {
		return s.kernel.Restart()
	}
	return s.kernel.Start()
}

func (s *Server) handleKernelVersions(w http.ResponseWriter, r *http.Request) {
	set := map[string]bool{}
	if s.bundledVersion != "" {
		set[s.bundledVersion] = true
	}
	if entries, err := os.ReadDir(kernelver.KernelsDir(s.cfg.DataDir)); err == nil {
		for _, e := range entries {
			v := strings.TrimSuffix(strings.TrimPrefix(e.Name(), "mihomo-"), ".exe")
			if kernelver.StableVersionRe.MatchString(v) {
				set[v] = true
			}
		}
	}
	for _, v := range s.kv.RemoteVersions() {
		set[v] = true
	}
	versions := make([]string, 0, len(set))
	for v := range set {
		versions = append(versions, v)
	}
	kernelver.SortVersionsDesc(versions)
	out := map[string]any{"versions": versions, "bundled": s.bundledVersion}
	if s.kernelVersion != "" {
		out["current"] = s.kernelVersion
	}
	util.WriteJSON(w, http.StatusOK, out)
}

// applyKernelBin points validation, the info endpoint and the kernel
// supervisor at a binary, and records its version.
func (s *Server) applyKernelBin(path, version string) {
	s.kernel.SetBin(path)
	s.cfg.MihomoBin = path
	s.kernelVersion = version
}

func (s *Server) handleKernelSwitch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if !kernelver.StableVersionRe.MatchString(req.Version) {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("invalid or non-stable version %q", req.Version))
		return
	}
	s.switchMu.Lock()
	defer s.switchMu.Unlock()

	target := ""
	if req.Version == s.bundledVersion && s.bundledBin != "" && util.FileExists(s.bundledBin) {
		target = s.bundledBin
	}
	if target == "" && util.FileExists(kernelver.ManagedPath(s.cfg.DataDir, req.Version)) {
		target = kernelver.ManagedPath(s.cfg.DataDir, req.Version)
	}
	if target == "" {
		p, err := kernelver.Download(s.cfg.DataDir, req.Version)
		if err != nil {
			util.WriteErr(w, http.StatusBadGateway, err)
			return
		}
		target = p
	}

	running, _ := s.kernel.Status()
	if running {
		s.kernel.Stop() //nolint:errcheck
		time.Sleep(500 * time.Millisecond)
	}
	s.applyKernelBin(target, req.Version)
	os.WriteFile(kernelver.ChoicePath(s.cfg.DataDir), []byte(req.Version+"\n"), 0o644) //nolint:errcheck
	if running {
		s.renderActive()
		if err := s.kernel.Start(); err != nil {
			util.WriteErr(w, http.StatusInternalServerError, fmt.Errorf("switched to %s but the kernel failed to start: %w", req.Version, err))
			return
		}
	}
	log.Printf("kernel switched to %s (%s)", req.Version, target)
	util.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
