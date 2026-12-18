package server

import (
	"encoding/json"
	"fmt"
	"log"
	"mxserver/src/kernel"
	"mxserver/src/kernelver"
	"mxserver/src/render"
	"mxserver/src/util"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Kernel switching is transactional: a new kernel must prove it can
// run the current config BEFORE the old kernel is stopped, and any
// failure after the stop rolls back to the previous binary and
// restarts it. A bad new release must never take the proxy down —
// worst case the switch is refused and the old kernel keeps serving.

// switchKernel downloads (if needed), preflights, and switches to
// version, preserving the running/stopped state. On error the
// previous kernel is left running (or restored) and the persisted
// choice is unchanged.
func (s *Server) switchKernel(version string) error {
	if !kernelver.StableVersionRe.MatchString(version) {
		return fmt.Errorf("invalid or non-stable version %q", version)
	}
	s.switchMu.Lock()
	defer s.switchMu.Unlock()

	target := ""
	if version == s.bundledVersion && s.bundledBin != "" && util.FileExists(s.bundledBin) {
		target = s.bundledBin
	}
	if target == "" && util.FileExists(kernelver.ManagedPath(s.cfg.DataDir, version)) {
		target = kernelver.ManagedPath(s.cfg.DataDir, version)
		// A managed file that no longer reports its version is
		// corrupt or truncated — re-download instead of trusting it.
		if got := kernelver.DetectVersion(target); got != version {
			log.Printf("kernel: managed %s reports %q, re-downloading", version, got)
			target = ""
		}
	}
	if target == "" {
		p, err := kernelver.Download(s.cfg.DataDir, version)
		if err != nil {
			return err
		}
		target = p
	}

	// Root kernel mode launches one fixed binary through the helper;
	// a managed kernel cannot run there. Refuse BEFORE stopping
	// anything (previously the stop happened first and the start
	// then refused, leaving TUN down).
	if s.kernel.HelperPath() != "" && target != kernel.RootBin {
		return fmt.Errorf("root kernel mode always runs %s — turn root kernel mode off to switch kernels, or update the bundled kernel via install-server", kernel.RootBin)
	}

	// Preflight with the NEW binary against the config it would run:
	// re-render first (validates with the current binary and keeps
	// the previous config on failure), then `newbin -t`. Either
	// failure leaves the running kernel completely untouched.
	if err := s.renderActive(); err != nil {
		return fmt.Errorf("current config does not render, kernel not switched: %w", err)
	}
	if cfg := s.kernel.ConfigPath(); util.FileExists(cfg) {
		if err := render.ValidateConfigFile(target, s.cfg.DataDir, true, cfg); err != nil {
			return fmt.Errorf("kernel %s rejects the current config, not switched: %w", version, err)
		}
	}

	prevBin, prevVersion := s.kernel.Bin(), s.kernelVersion
	running, _ := s.kernel.Status()
	if running {
		if err := s.kernel.Stop(); err != nil {
			return fmt.Errorf("stopping current kernel: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	s.applyKernelBin(target, version)
	if running {
		if err := s.kernel.Start(); err != nil {
			// Roll back: previous binary, previous choice, restarted.
			log.Printf("kernel: %s failed to start (%v) — rolling back to %s", version, err, prevVersion)
			s.applyKernelBin(prevBin, prevVersion)
			if rbErr := s.kernel.Start(); rbErr != nil {
				return fmt.Errorf("kernel %s failed to start (%v) and rollback to %s also failed: %w", version, err, prevVersion, rbErr)
			}
			return fmt.Errorf("kernel %s failed to start, rolled back to %s: %w", version, prevVersion, err)
		}
	}
	// Persist the choice only once the new kernel is proven running
	// (or cleanly selected while stopped), so a service restart can
	// never boot a kernel that already failed here.
	if err := os.WriteFile(kernelver.ChoicePath(s.cfg.DataDir), []byte(version+"\n"), 0o644); err != nil {
		log.Printf("kernel: persist choice %s: %v", version, err)
	}
	log.Printf("kernel switched to %s (%s)", version, target)
	return nil
}

func (s *Server) handleKernelSwitch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.switchKernel(req.Version); err != nil {
		util.WriteErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- kernel auto-update ----
//
// Periodically checks for a newer stable mihomo release and switches
// to it through the same transactional path as a manual switch
// (preflight + rollback), so an auto-update can never break the
// proxy: worst case it is refused and the old kernel keeps serving.
// Default ON; the dashboard toggle persists to
// data/kernel-autoupdate.json, and MX_KERNEL_AUTOUPDATE=off in the
// environment forces it off regardless.

type kernelAutoUpdateState struct {
	Enabled    bool      `json:"enabled"`
	Latest     string    `json:"latest,omitempty"`
	LastCheck  time.Time `json:"lastCheck,omitempty"`
	LastResult string    `json:"lastResult,omitempty"`
}

func (s *Server) autoUpdatePath() string {
	return filepath.Join(s.cfg.DataDir, "kernel-autoupdate.json")
}

func (s *Server) loadAutoUpdate() kernelAutoUpdateState {
	st := kernelAutoUpdateState{Enabled: true}
	if b, err := os.ReadFile(s.autoUpdatePath()); err == nil {
		var saved struct {
			Enabled *bool `json:"enabled"`
		}
		if json.Unmarshal(b, &saved) == nil && saved.Enabled != nil {
			st.Enabled = *saved.Enabled
		}
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("MX_KERNEL_AUTOUPDATE"))); v == "off" || v == "0" || v == "false" {
		st.Enabled = false
	}
	// Runtime status rides along in memory.
	s.autoMu.Lock()
	st.Latest, st.LastCheck, st.LastResult = s.autoLatest, s.autoLastCheck, s.autoLastResult
	s.autoMu.Unlock()
	return st
}

func (s *Server) saveAutoUpdateEnabled(enabled bool) error {
	b, err := json.Marshal(map[string]bool{"enabled": enabled})
	if err != nil {
		return err
	}
	return os.WriteFile(s.autoUpdatePath(), b, 0o644)
}

func (s *Server) setAutoResult(latest, result string) {
	s.autoMu.Lock()
	s.autoLatest, s.autoLastCheck, s.autoLastResult = latest, time.Now(), result
	s.autoMu.Unlock()
}

func (s *Server) handleKernelAutoUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		util.WriteErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.saveAutoUpdateEnabled(req.Enabled); err != nil {
		util.WriteErr(w, http.StatusInternalServerError, err)
		return
	}
	util.WriteJSON(w, http.StatusOK, s.loadAutoUpdate())
}

// checkKernelAutoUpdate runs one check: newest stable > current
// switches transactionally. Root mode is reported, not attempted —
// the helper's fixed binary only changes via install-server.
func (s *Server) checkKernelAutoUpdate() {
	st := s.loadAutoUpdate()
	if !st.Enabled {
		return
	}
	versions := s.kv.RemoteVersions()
	if len(versions) == 0 {
		s.setAutoResult("", "check failed: could not list mihomo releases")
		return
	}
	kernelver.SortVersionsDesc(versions)
	latest := versions[0]
	current := s.kernelVersion
	if current == "" || kernelver.CompareVersions(latest, current) <= 0 {
		s.setAutoResult(latest, "up to date ("+current+")")
		return
	}
	if s.kernel.HelperPath() != "" {
		s.setAutoResult(latest, fmt.Sprintf("%s available, but root kernel mode runs the bundled binary — update via install-server", latest))
		log.Printf("kernel auto-update: %s available but root kernel mode pins %s; skipping", latest, kernel.RootBin)
		return
	}
	log.Printf("kernel auto-update: %s -> %s", current, latest)
	if err := s.switchKernel(latest); err != nil {
		s.setAutoResult(latest, fmt.Sprintf("update to %s refused, still on %s: %v", latest, current, err))
		log.Printf("kernel auto-update: %v", err)
		return
	}
	s.setAutoResult(latest, fmt.Sprintf("updated %s -> %s", current, latest))
}

// startKernelAutoUpdate launches the periodic checker: first check a
// couple of minutes after boot (network/proxy settled), then every
// 6 hours. Checks are cheap (cached tag list) and switches are
// transactional, so this is safe to leave always running.
func (s *Server) startKernelAutoUpdate() {
	go func() {
		time.Sleep(2 * time.Minute)
		for {
			s.checkKernelAutoUpdate()
			time.Sleep(6 * time.Hour)
		}
	}()
}
