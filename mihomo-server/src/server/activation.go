package server

import (
	"log"
	"mxserver/src/autoswitch"
	"mxserver/src/extend"
	"mxserver/src/kernel"
	"mxserver/src/overrides"
	"mxserver/src/render"
	"mxserver/src/rootkernel"
	"mxserver/src/util"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *Server) activate(name string) error {
	return s.activateRendered(name, false, true)
}

// activateRendered validates and swaps in a profile's rendered config.
// forceRestart skips the hot-reload path (TUN changes need a real
// restart to re-create the interface); startIfStopped controls whether
// a stopped kernel is started (plain activation) or left stopped with
// the new config staged (settings writes).
func (s *Server) activateRendered(name string, forceRestart, startIfStopped bool) error {
	s.refreshEnvSecrets()
	render.EnsureGeodata(s.cfg.DataDir, false)
	out, err := render.BuildConfig(s.profiles, s.cfg.DataDir, s.cfg.APIAddr, s.cfg.Secret, name)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(s.cfg.DataDir, "config.yaml")
	tmpPath := cfgPath + ".tmp"
	if err := os.WriteFile(tmpPath, out, 0o644); err != nil {
		return err
	}
	if err := render.ValidateConfigFile(s.cfg.MihomoBin, s.cfg.DataDir, s.cfg.Validate, tmpPath); err != nil {
		os.Remove(tmpPath)
		return err
	}
	// Keep the previously working config as config.yaml.bak so the
	// dashboard's rollback action has something to restore.
	if cur, err := os.ReadFile(cfgPath); err == nil {
		os.WriteFile(cfgPath+".bak", cur, 0o644) //nolint:errcheck
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "active.txt"), []byte(name+"\n"), 0o644); err != nil {
		return err
	}
	if ok, _ := s.kernel.Status(); ok {
		if forceRestart {
			return s.kernel.Restart()
		}
		if !s.kernel.Reload(s.cfg.APIAddr, s.cfg.Secret) {
			return s.kernel.Restart()
		}
		return nil
	}
	if !startIfStopped {
		return nil
	}
	return s.kernel.Start()
}

// bootstrapProfile is the fallback config rendered when no profile
// is active: the kernel runs API-only — no proxy ports, no TUN, no
// rules — so the dashboard can connect and log in on a fresh install
// before any profile exists. Activating a profile replaces it
// through the normal path.
const bootstrapProfile = `mode: rule
log-level: info
tun:
  enable: false
proxies: []
proxy-groups: []
rules: []
`

// renderBootstrap renders the no-profile fallback config to
// data/config.yaml (validated, atomically swapped; the .bak rollback
// copy is not rotated — activation owns it).
func (s *Server) renderBootstrap() error {
	out, err := render.RenderContent([]byte(bootstrapProfile), nil, extend.Config{}, extend.Config{}, autoswitch.Config{}, overrides.Load(s.cfg.DataDir), s.cfg.APIAddr, s.cfg.Secret)
	if err != nil {
		log.Printf("render bootstrap: %v", err)
		return err
	}
	tmp := filepath.Join(s.cfg.DataDir, "config.yaml.tmp")
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		log.Printf("render bootstrap: %v", err)
		return err
	}
	if err := render.ValidateConfigFile(s.cfg.MihomoBin, s.cfg.DataDir, s.cfg.Validate, tmp); err != nil {
		os.Remove(tmp) //nolint:errcheck
		util.LogErrorf("render bootstrap: fallback config does not validate, kernel left stopped: %s", util.ErrorReason(err))
		util.LogDebugf("render bootstrap: validation output: %v", err)
		return err
	}
	if err := os.Rename(tmp, s.kernel.ConfigPath()); err != nil {
		log.Printf("render bootstrap: %v", err)
		return err
	}
	log.Printf("render: no active profile — wrote API-only bootstrap config so the dashboard can log in")
	return nil
}

// renderActive re-renders data/config.yaml from the active profile,
// or the API-only bootstrap config when no profile is active.
// Section saves with restart:false only touch the stored profile, so
// without this a kernel (re)start would boot the stale config left by
// the last activation and the dashboard would read the old values
// back. Best-effort: on any failure the existing config is kept, so a
// profile that no longer validates cannot brick the running setup —
// but the error is returned so callers that owe the user an answer
// (config saves) can surface it instead of failing silently.
// The .bak rollback copy is NOT rotated here — activation owns it.
func (s *Server) renderActive() error {
	// Pick up mxserver.env edits (secret/token) without requiring a
	// full service restart — core restart is enough.
	s.refreshEnvSecrets()
	// Whatever path the render takes (success, broken profile,
	// bootstrap), config.yaml's secret/external-controller end up
	// equal to the env values — forced, always.
	defer s.ensureConfigAuth()
	name := s.profiles.ActiveName()
	if name == "" {
		return s.renderBootstrap()
	}
	render.EnsureGeodata(s.cfg.DataDir, false)
	out, err := render.BuildConfig(s.profiles, s.cfg.DataDir, s.cfg.APIAddr, s.cfg.Secret, name)
	if err != nil {
		log.Printf("render: %v", err)
		s.syncConfigAuthFallback()
		return err
	}
	tmp := filepath.Join(s.cfg.DataDir, "config.yaml.tmp")
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		log.Printf("render: %v", err)
		return err
	}
	if err := render.ValidateConfigFile(s.cfg.MihomoBin, s.cfg.DataDir, s.cfg.Validate, tmp); err != nil {
		os.Remove(tmp) //nolint:errcheck
		util.LogErrorf("render: active profile %q no longer validates, keeping previous config: %s", name, util.ErrorReason(err))
		util.LogDebugf("render: validation output for %q: %v", name, err)
		s.syncConfigAuthFallback()
		return err
	}
	if err := os.Rename(tmp, s.kernel.ConfigPath()); err != nil {
		log.Printf("render: %v", err)
		return err
	}
	return nil
}

// reclaimOrphan handles a mihomo left behind by a previous mxserver
// that was killed without its shutdown hook (SIGKILL, OOM, kill -9):
// the orphan keeps serving its old profile on the API port while the
// new instance manages a child that cannot bind — the dashboard then
// shows one active profile and another profile's proxies. An orphan
// is identified by answering /version with OUR secret; it is killed
// so autostart can bind a fresh kernel. A listener answering with a
// DIFFERENT secret is a foreign mihomo: left alone, with a warning.
func (s *Server) reclaimOrphan() {
	// Root mode: a helper-launched kernel from a previous mxserver
	// run is root-owned, so the /proc-based reclaim below cannot
	// touch it. If it answers with our secret it is ours — adopt it.
	// If the helper has one running that does NOT answer with our
	// secret (the config changed under it), stop it through the
	// helper so autostart can bind cleanly.
	if s.kernel.HelperPath() != "" {
		if pid := s.rk.HelperPID(); pid > 0 {
			if kernel.APIAlive(kernel.APIBase(s.cfg.APIAddr), s.cfg.Secret) {
				s.kernel.AdoptRoot(pid)
				return
			}
			log.Printf("root kernel: stopping stale helper kernel (pid %d) that does not answer with our secret", pid)
			exec.Command("sudo", "-n", rootkernel.HelperPath(), "stop").Run() //nolint:errcheck
		}
	}
	base := kernel.APIBase(s.cfg.APIAddr)
	if !kernel.APIAlive(base, s.cfg.Secret) {
		if kernel.APIAnswers(base) {
			log.Printf("warning: another mihomo answers on %s with a different secret — mxserver cannot manage it; stop it or change -api-addr", s.cfg.APIAddr)
		}
		return
	}
	_, portStr, err := net.SplitHostPort(s.cfg.APIAddr)
	if err != nil {
		return
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return
	}
	pid := pidListeningOn(port)
	if pid <= 0 {
		log.Printf("warning: an orphaned mihomo holds %s but its pid was not found; kernel start may fail", s.cfg.APIAddr)
		return
	}
	log.Printf("reclaiming %s: killing orphaned mihomo (pid %d) from a previous mxserver run", s.cfg.APIAddr, pid)
	kernel.KillProcess(pid, false) //nolint:errcheck
	for i := 0; i < 25 && kernel.APIAlive(base, s.cfg.Secret); i++ {
		time.Sleep(120 * time.Millisecond)
	}
	if kernel.APIAlive(base, s.cfg.Secret) {
		kernel.KillProcess(pid, true) //nolint:errcheck
		time.Sleep(300 * time.Millisecond)
	}
}

// ensureConfigAuth forces config.yaml's secret/external-controller
// to the current env values when they differ.
func (s *Server) ensureConfigAuth() {
	path := s.kernel.ConfigPath()
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	content := string(b)
	want := render.ControllerAddr(s.cfg.APIAddr)
	if strings.Contains(content, "\nsecret: "+s.cfg.Secret+"\n") &&
		strings.Contains(content, "\nexternal-controller: "+want+"\n") {
		return
	}
	if strings.HasPrefix(content, "secret: "+s.cfg.Secret+"\n") &&
		strings.Contains(content, "\nexternal-controller: "+want+"\n") {
		return
	}
	s.syncConfigAuthFallback()
}

// syncConfigAuthFallback patches secret/external-controller in the
// existing config.yaml when a full render failed, so the dashboard
// can always log in with the mxserver.env secret even while the
// active profile is broken.
func (s *Server) syncConfigAuthFallback() {
	if err := syncConfigAuth(s.kernel.ConfigPath(), s.cfg.APIAddr, s.cfg.Secret); err != nil {
		log.Printf("render: sync config auth fallback: %v", err)
		return
	}
	log.Printf("render: synced secret/external-controller in existing config.yaml from env")
}

// syncConfigAuth rewrites the top-level secret and
// external-controller lines of a config file in place, adding them
// when missing. Other lines are preserved verbatim. The controller is
// written through render.ControllerAddr so an existing loopback bind
// is widened like a freshly rendered config's is.
func syncConfigAuth(path, apiAddr, secret string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	apiAddr = render.ControllerAddr(apiAddr)
	lines := strings.Split(string(b), "\n")
	seenSecret, seenController := false, false
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "secret:"):
			lines[i] = "secret: " + secret
			seenSecret = true
		case strings.HasPrefix(line, "external-controller:"):
			lines[i] = "external-controller: " + apiAddr
			seenController = true
		}
	}
	var head []string
	if !seenController {
		head = append(head, "external-controller: "+apiAddr)
	}
	if !seenSecret {
		head = append(head, "secret: "+secret)
	}
	lines = append(head, lines...)
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
}
