package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"mxserver/src/overrides"
	"mxserver/src/rootkernel"
	"mxserver/src/util"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// tunStatus reports the dashboard's TunStatus shape from the ACTIVE
// PROFILE's tun block — the profile is the persistent source of truth,
// so what the UI shows is exactly what survives a kernel restart.
// mxserver has no privileged helper: the kernel runs with the server's
// own privileges (root on a server install), so 'tun' mode simply
// means the active config enables the tun device.
func (s *Server) tunStatus() map[string]any {
	st := map[string]any{"enabled": false, "mode": "sidecar"}
	// Effective tun: the active profile's block with the global
	// config override merged over it.
	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if name := s.profiles.ActiveName(); name != "" {
		if raw, err := os.ReadFile(s.profiles.Path(name)); err == nil {
			if doc, err := util.ParseDoc(raw); err == nil {
				root = doc.Content[0]
			}
		}
	}
	if ov, has := overrides.Load(s.cfg.DataDir)["tun"]; has {
		overrides.ApplySectionValue(root, "tun", ov) //nolint:errcheck
	}
	tun := util.MapGet(root, "tun")
	if tun == nil || tun.Kind != yaml.MappingNode {
		return st
	}
	if en := util.MapGet(tun, "enable"); en != nil && en.Value == "true" {
		st["enabled"] = true
		st["mode"] = "tun"
	}
	if sk := util.MapGet(tun, "stack"); sk != nil && sk.Value != "" {
		st["stack"] = sk.Value
	}
	return st
}

// setTun writes enable/stack into the global config overrides' tun
// block (so the setting holds for every profile) and re-applies the
// active profile with a forced kernel restart (a hot reload does
// not reliably re-create the tun interface). When neither the
// profile nor the overrides have a tun block at all, the stored
// block is completed with the defaults that make it actually
// capture traffic; otherwise only the given fields change.
func (s *Server) setTun(enabled bool, stack *string) error {
	name := s.profiles.ActiveName()
	if name == "" {
		return fmt.Errorf("no active profile: import and activate one first")
	}
	ov := overrides.Load(s.cfg.DataDir)
	tunMap, _ := ov["tun"].(map[string]any)
	hasBlock := tunMap != nil
	if !hasBlock {
		if raw, err := os.ReadFile(s.profiles.Path(name)); err == nil {
			if doc, err := util.ParseDoc(raw); err == nil {
				hasBlock = util.MapGet(doc.Content[0], "tun") != nil
			}
		}
		tunMap = map[string]any{}
	}
	tunMap["enable"] = enabled
	if stack != nil && *stack != "" {
		tunMap["stack"] = strings.ToLower(*stack)
	}
	if !hasBlock {
		if _, ok := tunMap["stack"]; !ok {
			tunMap["stack"] = "mixed"
		}
		tunMap["auto-route"] = true
		tunMap["auto-detect-interface"] = true
	}
	ov["tun"] = tunMap
	if err := overrides.Save(s.cfg.DataDir, ov); err != nil {
		return err
	}
	return s.activateRendered(name, true, false)
}

func (s *Server) handleGetTun(w http.ResponseWriter, r *http.Request) {
	util.WriteJSON(w, http.StatusOK, s.tunStatus())
}

func (s *Server) handleSetTun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool    `json:"enabled"`
		Stack   *string `json:"stack"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.setTun(req.Enabled, req.Stack); err != nil {
		util.WriteErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.tunStatus())
}

// handleTunUninstall: there is no helper service to remove — tearing
// TUN down to the sidecar is the whole operation.
func (s *Server) handleTunUninstall(w http.ResponseWriter, r *http.Request) {
	if st := s.tunStatus(); st["enabled"] == true {
		if err := s.setTun(false, nil); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	util.WriteJSON(w, http.StatusOK, s.tunStatus())
}

func (s *Server) handleGetRootKernel(w http.ResponseWriter, r *http.Request) {
	util.WriteJSON(w, http.StatusOK, s.rk.Status())
}

func (s *Server) handleSetRootKernel(w http.ResponseWriter, r *http.Request) {
	if !rootkernel.Supported() {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("root kernel mode is only available on macOS, Linux and FreeBSD"))
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("invalid body: %v", err))
		return
	}
	running, _ := s.kernel.Status()
	if rootkernel.AlreadyRoot() {
		// mxserver runs as root; kernel already root, helper unneeded.
		util.WriteJSON(w, http.StatusOK, s.rk.Status())
		return
	}
	if req.Enabled {
		if s.kernel.HelperPath() != "" {
			util.WriteJSON(w, http.StatusOK, s.rk.Status())
			return
		}
		if !s.rk.HelperInstalled() {
			util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("root helper not installed — run the install commands from the sudoers specification once in Terminal (or re-run make install-server), then flip the switch again"))
			return
		}
		// Stop BEFORE switching the mode: Stop() dispatches on the
		// current mode, and the running kernel is a user-mode child.
		if running {
			if err := s.kernel.Stop(); err != nil {
				util.WriteErr(w, http.StatusUnprocessableEntity, fmt.Errorf("stopping the current kernel: %v", err))
				return
			}
		}
		s.kernel.SetHelper(rootkernel.HelperPath())
		if err := s.rk.SaveMode(true); err != nil {
			s.kernel.SetHelper("")
			util.WriteErr(w, http.StatusInternalServerError, err)
			return
		}
		if running {
			if err := s.kernel.Start(); err != nil {
				// Roll back to user mode rather than leaving the
				// kernel down under a mode that just failed.
				s.kernel.SetHelper("")
				s.rk.SaveMode(false) //nolint:errcheck
				s.kernel.Start()     //nolint:errcheck
				util.WriteErr(w, http.StatusUnprocessableEntity, fmt.Errorf("starting the kernel as root failed (rolled back to user mode): %v", err))
				return
			}
		}
		util.WriteJSON(w, http.StatusOK, s.rk.Status())
		return
	}
	// Disable: stop through the helper while it is still configured,
	// then switch back to running the kernel as our own child.
	if s.kernel.HelperPath() == "" {
		s.rk.SaveMode(false) //nolint:errcheck
		util.WriteJSON(w, http.StatusOK, s.rk.Status())
		return
	}
	if running {
		if err := s.kernel.Stop(); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, fmt.Errorf("stopping the root kernel: %v", err))
			return
		}
	}
	s.kernel.SetHelper("")
	if err := s.rk.SaveMode(false); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	if running {
		if err := s.kernel.Start(); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, fmt.Errorf("root kernel mode is off, but restarting the kernel as user failed: %v", err))
			return
		}
	}
	util.WriteJSON(w, http.StatusOK, s.rk.Status())
}

// The dashboard's config editors work per top-level section of the
// ACTIVE profile: GET reads one key, PUT updates it in the stored
// profile — map values MERGE into the existing section (the config
// page persists partial PATCH bodies), scalars and arrays replace,
// and a null value deletes the key. The generic config page
// hot-applies each edit through mihomo's PATCH /configs first and
// then persists it here with restart:false; dedicated editors
// (tunnels, sniffer, ...) PUT without the flag and get one
// re-activation with a kernel restart.
var sectionKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

func (s *Server) handleGetConfigSection(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	if !sectionKeyRe.MatchString(key) {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("invalid section key %q", key))
		return
	}
	// The effective value: the active profile's section with the
	// global config override merged over it — what the kernel
	// actually runs and what the Config page should show.
	var base any
	if name := s.profiles.ActiveName(); name != "" {
		if raw, err := os.ReadFile(s.profiles.Path(name)); err == nil {
			if doc, err := util.ParseDoc(raw); err == nil {
				if node := util.MapGet(doc.Content[0], key); node != nil {
					node.Decode(&base) //nolint:errcheck
				}
			}
		}
	}
	ov, has := overrides.Load(s.cfg.DataDir)[key]
	if !has {
		util.WriteJSON(w, http.StatusOK, base)
		return
	}
	baseMap, baseIsMap := base.(map[string]any)
	ovMap, ovIsMap := ov.(map[string]any)
	if baseIsMap && ovIsMap {
		merged := make(map[string]any, len(baseMap)+len(ovMap))
		for k, v := range baseMap {
			merged[k] = v
		}
		for k, v := range ovMap {
			merged[k] = v
		}
		util.WriteJSON(w, http.StatusOK, merged)
		return
	}
	util.WriteJSON(w, http.StatusOK, ov)
}

func (s *Server) handleSetConfigSection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key     string          `json:"key"`
		Value   json.RawMessage `json:"value"`
		Restart *bool           `json:"restart"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if !sectionKeyRe.MatchString(req.Key) {
		util.WriteErr(w, http.StatusBadRequest, fmt.Errorf("invalid section key %q", req.Key))
		return
	}
	var value any
	if len(req.Value) > 0 {
		if err := json.Unmarshal(req.Value, &value); err != nil {
			util.WriteErr(w, http.StatusBadRequest, err)
			return
		}
	}
	// Config-page settings are global: they go to the overrides
	// store and are applied over EVERY profile at render time, so
	// they survive profile switches, refreshes, reloads and kernel
	// restarts. The stored profiles are not modified.
	if err := overrides.Set(s.cfg.DataDir, req.Key, value); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	name := s.profiles.ActiveName()
	if name == "" {
		// Nothing to apply to yet — the value takes effect when the
		// first profile is activated. Still re-render so the running
		// bootstrap config carries the saved values across a kernel
		// reload.
		if err := s.renderActive(); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, fmt.Errorf("value saved to the global overrides, but the running config could not be updated: %w", err))
			return
		}
		util.WriteJSON(w, http.StatusOK, s.kernelState())
		return
	}
	if req.Restart != nil && !*req.Restart {
		// The caller already hot-applied the change through mihomo's
		// PATCH /configs; this write is the persistence half, so the
		// kernel process is left exactly as it is. But data/config.yaml
		// must be re-rendered with the saved values: the dashboard's
		// Reload action makes the kernel re-read that file directly,
		// and a stale render would silently revert the change. A
		// failed render (e.g. a global extend rule pointing at a
		// group the profile does not define) is reported, not hidden:
		// the value stays saved, but it cannot take effect until the
		// render is fixed.
		if err := s.renderActive(); err != nil {
			util.WriteErr(w, http.StatusUnprocessableEntity, fmt.Errorf("value saved to the global overrides, but the running config could not be updated: %w", err))
			return
		}
		util.WriteJSON(w, http.StatusOK, s.kernelState())
		return
	}
	// Only a tun section genuinely needs a process restart (the
	// interface must be recreated); every other section hot-reloads
	// in place. A full restart here made plain config saves fail
	// with 422 whenever the kernel was slow to come back, even
	// though the value was already persisted to the profile.
	if err := s.activateRendered(name, req.Key == "tun", false); err != nil {
		util.WriteErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.kernelState())
}

// handleKernelLogs streams the kernel log file as Server-Sent Events in
// the dashboard's ControlLogEvent shape: one flat 'state' frame first,
// then a 'log' frame per line, following appends until the client goes
// away. The kernel's stdout/stderr both land in mihomo.log.
func (s *Server) handleKernelLogs(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		util.WriteErr(w, http.StatusInternalServerError, fmt.Errorf("streaming unsupported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}
	// The 'state' frame is the flat KernelState plus its type tag.
	state := map[string]any{}
	if b, err := json.Marshal(s.kernelState()); err == nil {
		json.Unmarshal(b, &state) //nolint:errcheck
	}
	state["type"] = "state"
	send(state)

	logPath := s.kernel.LogPath()
	var offset int64
	if fi, err := os.Stat(logPath); err == nil {
		// Replay at most the last 64 KiB as backlog.
		if fi.Size() > 64<<10 {
			offset = fi.Size() - (64 << 10)
		}
	}
	deadline := time.NewTicker(300 * time.Millisecond)
	defer deadline.Stop()
	for {
		if f, err := os.Open(logPath); err == nil {
			if _, err := f.Seek(offset, io.SeekStart); err == nil {
				sc := bufio.NewScanner(f)
				sc.Buffer(make([]byte, 64<<10), 1<<20)
				for sc.Scan() {
					line := sc.Text()
					send(map[string]any{
						"type": "log", "stream": "stdout",
						"line": line, "ts": time.Now().UnixMilli(),
					})
				}
				if pos, err := f.Seek(0, io.SeekCurrent); err == nil {
					offset = pos
				}
			}
			f.Close()
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
		}
	}
}
