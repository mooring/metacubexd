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
	"syscall"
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
	out, err := render.RenderContent([]byte(bootstrapProfile), nil, extend.Config{}, autoswitch.Config{}, overrides.Load(s.cfg.DataDir), s.cfg.APIAddr, s.cfg.Secret)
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
	name := s.profiles.ActiveName()
	if name == "" {
		return s.renderBootstrap()
	}
	render.EnsureGeodata(s.cfg.DataDir, false)
	out, err := render.BuildConfig(s.profiles, s.cfg.DataDir, s.cfg.APIAddr, s.cfg.Secret, name)
	if err != nil {
		log.Printf("render: %v", err)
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
	syscall.Kill(pid, syscall.SIGTERM) //nolint:errcheck
	for i := 0; i < 25 && kernel.APIAlive(base, s.cfg.Secret); i++ {
		time.Sleep(120 * time.Millisecond)
	}
	if kernel.APIAlive(base, s.cfg.Secret) {
		syscall.Kill(pid, syscall.SIGKILL) //nolint:errcheck
		time.Sleep(300 * time.Millisecond)
	}
}

// pidListeningOn finds the pid listening on a TCP port via /proc
// (Linux). Returns 0 when it cannot be determined.
func pidListeningOn(port int) int {
	inodes := map[string]bool{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			parts := strings.Split(fields[1], ":")
			if len(parts) != 2 {
				continue
			}
			p, err := strconv.ParseInt(parts[1], 16, 32)
			if err != nil || int(p) != port {
				continue
			}
			inodes[fields[9]] = true
		}
	}
	if len(inodes) == 0 {
		return 0
	}
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", e.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join("/proc", e.Name(), "fd", fd.Name()))
			if err != nil {
				continue
			}
			if strings.HasPrefix(target, "socket:[") {
				inode := strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")
				if inodes[inode] {
					return pid
				}
			}
		}
	}
	return 0
}
