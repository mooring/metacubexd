package server

import (
	"encoding/json"
	"fmt"
	"mxserver/src/autoswitch"
	"mxserver/src/extend"
	"mxserver/src/profiles"
	"mxserver/src/util"
	"net/http"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

func (s *Server) handleGetExtend(w http.ResponseWriter, r *http.Request) {
	util.WriteJSON(w, http.StatusOK, extend.Load(s.cfg.DataDir))
}

func (s *Server) handleSetExtend(w http.ResponseWriter, r *http.Request) {
	var req extend.Config
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	ext := extend.Config{
		Prepend: extend.CleanRules(req.Prepend),
		Append:  extend.CleanRules(req.Append),
		Delete:  extend.CleanRules(req.Delete),
	}
	// Check rule targets against the active profile BEFORE saving:
	// a rule pointing at a group the profile does not define makes
	// every render of that profile fail validation, which used to
	// poison the store silently and freeze the running config.
	if name := s.profiles.ActiveName(); name != "" {
		if content, err := os.ReadFile(s.profiles.Path(name)); err == nil {
			names := extend.ProfileTargetNames(content)
			for _, line := range append(append([]string{}, ext.Prepend...), ext.Append...) {
				if t := extend.RuleTarget(line); t != "" && !names[t] {
					util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("extend rule %q targets %q, which the active profile %q does not define — extend not saved", line, t, name))
					return
				}
			}
		}
	}
	out, err := yaml.Marshal(ext)
	if err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.WriteFile(extend.Path(s.cfg.DataDir), out, 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	// Re-apply the active profile so the new rules are live at once
	// (hot reload when possible). A validation failure is reported —
	// the extend stays saved so the offending rule can be fixed.
	if name := s.profiles.ActiveName(); name != "" {
		if err := s.activateRendered(name, false, false); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	util.WriteJSON(w, http.StatusOK, ext)
}

// Per-profile extend: same {prepend, append, delete} shape as the
// global extend, stored next to the profile and outranking the
// global lists at render. Saving the ACTIVE profile's extend
// re-applies it at once (hot reload), like the global save.
func (s *Server) profileExtendName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name, err := profiles.SanitizeName(r.PathValue("name"))
	if err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return "", false
	}
	if _, err := os.Stat(s.profiles.Path(name)); err != nil {
		util.WriteErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return "", false
	}
	return name, true
}

func (s *Server) handleGetProfileExtend(w http.ResponseWriter, r *http.Request) {
	name, ok := s.profileExtendName(w, r)
	if !ok {
		return
	}
	util.WriteJSON(w, http.StatusOK, extend.LoadFile(s.profiles.ExtendPath(name)))
}

func (s *Server) handleSetProfileExtend(w http.ResponseWriter, r *http.Request) {
	name, ok := s.profileExtendName(w, r)
	if !ok {
		return
	}
	var req extend.Config
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	ext := extend.Config{
		Prepend: extend.CleanRules(req.Prepend),
		Append:  extend.CleanRules(req.Append),
		Delete:  extend.CleanRules(req.Delete),
	}
	// Validate targets against THIS profile before saving, whether
	// or not it is active — a bad target would fail every later
	// activation of the profile.
	if content, err := os.ReadFile(s.profiles.Path(name)); err == nil {
		names := extend.ProfileTargetNames(content)
		for _, line := range append(append([]string{}, ext.Prepend...), ext.Append...) {
			if t := extend.RuleTarget(line); t != "" && !names[t] {
				util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("extend rule %q targets %q, which profile %q does not define — extend not saved", line, t, name))
				return
			}
		}
	}
	if err := extend.SaveFile(s.profiles.ExtendPath(name), ext); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	// Changed extend goes live immediately when it is the active
	// profile; an inactive profile picks it up at activation.
	if s.profiles.ActiveName() == name {
		if err := s.activateRendered(name, false, false); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	util.WriteJSON(w, http.StatusOK, ext)
}

func (s *Server) handleGetAutoSwitch(w http.ResponseWriter, r *http.Request) {
	util.WriteJSON(w, http.StatusOK, autoswitch.Load(s.cfg.DataDir))
}

func (s *Server) handleSetAutoSwitch(w http.ResponseWriter, r *http.Request) {
	var req autoswitch.Config
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	cfg := autoswitch.Config{Groups: map[string]autoswitch.Group{}}
	for name, g := range req.Groups {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		g.Protocols = autoswitch.CleanProtocolOptions(g.Protocols)
		// Entries with no keyword, no protocols and the switch off
		// carry no information; dropping them keeps the file minimal.
		if g.Keyword = strings.TrimSpace(g.Keyword); g.Keyword == "" && !g.Enabled && len(g.Protocols) == 0 {
			continue
		}
		cfg.Groups[name] = g
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.WriteFile(autoswitch.Path(s.cfg.DataDir), out, 0o644); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	// Re-apply the active profile so the change is live at once. A
	// validation failure is reported — the config stays saved so
	// the offending entry can be fixed.
	if name := s.profiles.ActiveName(); name != "" {
		if err := s.activateRendered(name, false, false); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	util.WriteJSON(w, http.StatusOK, cfg)
}
