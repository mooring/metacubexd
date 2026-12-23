package kernel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Kernel struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	done      chan struct{} // closed when the current cmd exits
	bin       string
	dataDir   string
	cfgPath   string
	logPath   string
	apiAddr   string
	secret    string
	startedAt time.Time
	lastExit  *int
	lastErr   string

	// Root mode (macOS): when helper is non-empty the kernel is
	// launched as root through the fixed-path helper via passwordless
	// sudo instead of as our own child, so it can create a TUN device
	// while mxserver itself stays unprivileged. rootPID tracks the
	// helper-launched process; done closes when it exits.
	helper  string
	rootPID int
}

func (k *Kernel) runningLocked() (bool, int) {
	if k.helper != "" {
		if PidAlive(k.rootPID) {
			return true, k.rootPID
		}
		return false, 0
	}
	if k.cmd != nil && k.cmd.Process != nil && k.cmd.ProcessState == nil {
		return true, k.cmd.Process.Pid
	}
	return false, 0
}

// SetSecret updates the API secret used for liveness/reload checks,
// e.g. after mxserver.env was edited and re-read.
func (k *Kernel) SetSecret(secret string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.secret = secret
}

func (k *Kernel) Status() (bool, int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.runningLocked()
}

// details returns the bookkeeping the UI's KernelState shape needs.
func (k *Kernel) Details() (startedAt time.Time, lastExit *int, lastErr string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.startedAt, k.lastExit, k.lastErr
}

// SetBin points the supervisor at a different mihomo binary (kernel
// version switch). Takes effect on the next Start.
func (k *Kernel) SetBin(path string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.bin = path
}

// apiBase turns a listen address into the base URL of mihomo's API
// on this host (wildcard binds are reached via loopback).
func APIBase(addr string) string {
	host := addr
	if strings.HasPrefix(host, "0.0.0.0") {
		host = "127.0.0.1" + strings.TrimPrefix(host, "0.0.0.0")
	}
	if strings.HasPrefix(host, "[::]") {
		host = "[::1]" + strings.TrimPrefix(host, "[::]")
	}
	return "http://" + host
}

// apiAlive reports whether a mihomo API answers /version with this
// secret — i.e. a kernel WE manage (ours or an orphaned one started
// with the same secret) is the one listening.
func APIAlive(base, secret string) bool {
	req, err := http.NewRequest(http.MethodGet, base+"/version", nil)
	if err != nil {
		return false
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body) //nolint:errcheck
	return resp.StatusCode == http.StatusOK
}

// apiAnswers reports whether anything HTTP answers on the API base at
// all (used to spot a foreign mihomo holding the port with another
// secret: it answers, but 401s).
func APIAnswers(base string) bool {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(base + "/version")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body) //nolint:errcheck
	return true
}

// logTail returns the last few kernel log lines, for error messages:
// when a kernel dies at startup (port in use, bad config) the log is
// the only place the reason exists.
func (k *Kernel) LogTail() string {
	b, err := os.ReadFile(k.logPath)
	if err != nil || len(b) == 0 {
		return "no kernel log"
	}
	if len(b) > 1200 {
		b = b[len(b)-1200:]
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	return strings.Join(lines, " | ")
}

func (k *Kernel) Start() error {
	k.mu.Lock()
	if ok, _ := k.runningLocked(); ok {
		k.mu.Unlock()
		return nil
	}
	if _, err := os.Stat(k.cfgPath); err != nil {
		k.mu.Unlock()
		return fmt.Errorf("no active config (%s): activate a profile first", k.cfgPath)
	}
	if k.helper != "" {
		return k.startViaHelper()
	}
	lf, err := os.OpenFile(k.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		k.mu.Unlock()
		return err
	}
	cmd := exec.Command(k.bin, "-d", k.dataDir, "-f", k.cfgPath)
	cmd.Stdout = lf
	cmd.Stderr = lf
	if err := cmd.Start(); err != nil {
		lf.Close() //nolint:errcheck
		k.mu.Unlock()
		return err
	}
	done := make(chan struct{})
	k.cmd = cmd
	k.done = done
	k.startedAt = time.Now()
	k.mu.Unlock()
	go func() {
		err := cmd.Wait()
		lf.Close() //nolint:errcheck
		k.mu.Lock()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code := ee.ExitCode()
				k.lastExit = &code
			}
			k.lastErr = err.Error()
		}
		k.mu.Unlock()
		close(done)
	}()
	log.Printf("kernel started (pid %d)", cmd.Process.Pid)
	// A spawned process is not a running kernel: it can die instantly
	// (the API port is held by an orphaned mihomo, the config is bad)
	// while the spawn itself succeeded. Wait until OUR kernel answers
	// before reporting success — otherwise activation claims success
	// and the dashboard keeps reading the old kernel's proxies.
	if err := k.waitReady(done); err != nil {
		k.mu.Lock()
		if k.cmd == cmd {
			k.cmd = nil
			k.lastErr = err.Error()
		}
		k.mu.Unlock()
		cmd.Process.Kill() //nolint:errcheck
		return err
	}
	return nil
}

// waitReady polls until the kernel answers its API, the process
// exits, or 15s pass. A short grace after the first answer guards
// against crediting an orphan's answer to a child that is about to
// die on the bind.
func (k *Kernel) waitReady(done chan struct{}) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		select {
		case <-done:
			return fmt.Errorf("kernel exited during startup — %s", k.LogTail())
		default:
		}
		if APIAlive(APIBase(k.apiAddr), k.secret) {
			select {
			case <-done:
				return fmt.Errorf("kernel exited during startup — %s", k.LogTail())
			case <-time.After(300 * time.Millisecond):
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("kernel did not answer on %s within 30s — %s", k.apiAddr, k.LogTail())
		}
		time.Sleep(120 * time.Millisecond)
	}
}

// SetHelper switches the supervisor between running the kernel as
// its own child (path "") and launching it as root through the
// fixed-path helper. Callers stop the kernel before switching.
func (k *Kernel) SetHelper(path string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.helper = path
}

// HelperPath returns the configured root helper path ("" in user mode).
func (k *Kernel) HelperPath() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.helper
}

// Bin returns the kernel binary the supervisor currently runs (it
// changes on a kernel version switch).
func (k *Kernel) Bin() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.bin
}

// startViaHelper launches the kernel as root: `sudo -n <helper> start`
// prints the kernel pid. Entered with k.mu held; unlocks before the
// readiness wait, mirroring Start. The helper's paths are fixed
// constants, so root mode only lines up with the standard install
// layout — anything else is refused loudly instead of silently
// running a different binary or config than the dashboard shows.
func (k *Kernel) startViaHelper() error {
	if k.bin != RootBin {
		k.mu.Unlock()
		return fmt.Errorf("root kernel mode always runs %s, but the selected kernel is %s — switch back to the bundled kernel or turn root kernel mode off", RootBin, k.bin)
	}
	if k.dataDir != RootDataDir || k.cfgPath != filepath.Join(RootDataDir, "config.yaml") || k.logPath != filepath.Join(RootDataDir, "mihomo.log") {
		k.mu.Unlock()
		return fmt.Errorf("root kernel mode requires the standard install paths (data dir %s)", RootDataDir)
	}
	helper := k.helper
	// Stdout and stderr stay separate: stdout is exactly the pid,
	// and a helper diagnostic on stderr must not corrupt the parse.
	startCmd := exec.Command("sudo", "-n", helper, "start")
	var startOut, startErr bytes.Buffer
	startCmd.Stdout = &startOut
	startCmd.Stderr = &startErr
	if err := startCmd.Run(); err != nil {
		k.mu.Unlock()
		return fmt.Errorf("root helper start failed: %v — %s", err, strings.TrimSpace(startErr.String()))
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(startOut.String()))
	if perr != nil || pid <= 0 {
		// The helper may have launched a kernel before producing
		// garbage — stop is idempotent and only ever kills a
		// verified-ours pid, so use it to avoid orphaning it.
		exec.Command("sudo", "-n", helper, "stop").Run() //nolint:errcheck
		k.mu.Unlock()
		return fmt.Errorf("root helper start: unexpected output %q (stderr: %s)", strings.TrimSpace(startOut.String()), strings.TrimSpace(startErr.String()))
	}
	done := make(chan struct{})
	k.rootPID = pid
	k.done = done
	k.startedAt = time.Now()
	k.mu.Unlock()
	go k.watchRoot(pid, done)
	log.Printf("kernel started as root via helper (pid %d)", pid)
	if err := k.waitReady(done); err != nil {
		exec.Command("sudo", "-n", helper, "stop").Run() //nolint:errcheck
		k.mu.Lock()
		if k.rootPID == pid {
			k.rootPID = 0
			k.lastErr = err.Error()
		}
		k.mu.Unlock()
		return err
	}
	return nil
}

// watchRoot closes done when the helper-launched kernel exits. The
// process is root-owned, so there is no exit code to collect — the
// log tail (waitReady / error paths read the same file) carries the
// reason, exactly as in user mode.
func (k *Kernel) watchRoot(pid int, done chan struct{}) {
	for PidAlive(pid) {
		time.Sleep(300 * time.Millisecond)
	}
	k.mu.Lock()
	if k.rootPID == pid {
		k.rootPID = 0
		k.lastErr = "root kernel process exited"
	}
	k.mu.Unlock()
	close(done)
}

// adoptRoot takes over a helper-launched kernel that is already
// running (mxserver restarted under it): the API check has already
// proven it answers with our secret.
func (k *Kernel) AdoptRoot(pid int) {
	k.mu.Lock()
	done := make(chan struct{})
	k.rootPID = pid
	k.done = done
	k.startedAt = time.Now()
	k.mu.Unlock()
	go k.watchRoot(pid, done)
	log.Printf("kernel: adopted root kernel (pid %d) started by the helper", pid)
}

func (k *Kernel) Stop() error {
	k.mu.Lock()
	helper, pid := k.helper, k.rootPID
	if helper != "" {
		k.rootPID = 0
		k.startedAt = time.Time{}
		k.mu.Unlock()
		if pid <= 0 {
			return nil
		}
		out, err := exec.Command("sudo", "-n", helper, "stop").CombinedOutput()
		if err != nil {
			return fmt.Errorf("root helper stop failed: %v — %s", err, strings.TrimSpace(string(out)))
		}
		log.Printf("kernel stopped (root, pid %d)", pid)
		return nil
	}
	defer k.mu.Unlock()
	if ok, _ := k.runningLocked(); !ok {
		k.cmd = nil
		return nil
	}
	p := k.cmd.Process
	k.cmd = nil
	k.startedAt = time.Time{}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		// Windows processes have no SIGTERM; terminate directly.
		if kerr := p.Kill(); kerr != nil {
			return kerr
		}
	}
	go func() {
		time.Sleep(5 * time.Second)
		p.Kill() //nolint:errcheck
	}()
	log.Printf("kernel stopped (pid %d)", p.Pid)
	return nil
}

func (k *Kernel) Restart() error {
	if err := k.Stop(); err != nil {
		return err
	}
	time.Sleep(300 * time.Millisecond)
	return k.Start()
}

// Reload asks the running kernel to hot-swap to the current config file
// through mihomo's own API. Returns false if the caller should restart.
func (k *Kernel) Reload(apiAddr, secret string) bool {
	if ok, _ := k.Status(); !ok {
		return false
	}
	host := APIBase(apiAddr)
	abs, err := filepath.Abs(k.cfgPath)
	if err != nil {
		return false
	}
	body, _ := json.Marshal(map[string]string{"path": abs})
	req, err := http.NewRequest(http.MethodPut, host+"/configs", bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// New builds a Kernel supervisor for the given binary and paths.
func New(bin, dataDir, cfgPath, logPath, apiAddr, secret string) *Kernel {
	return &Kernel{
		bin:     bin,
		dataDir: dataDir,
		cfgPath: cfgPath,
		logPath: logPath,
		apiAddr: apiAddr,
		secret:  secret,
	}
}

// ConfigPath returns the active config path the kernel runs with.
func (k *Kernel) ConfigPath() string {
	return k.cfgPath
}

// LogPath returns the kernel log file path.
func (k *Kernel) LogPath() string {
	return k.logPath
}

// DataDir returns the kernel's data (home) directory.
func (k *Kernel) DataDir() string {
	return k.dataDir
}

// DefaultVersion is the mihomo kernel version the build ships and the
// root helper installs: fetch-assets.sh, installer/build-setup.sh and
// `mxserver-kernel-helper.sh install-kernel` all default to it, so a
// root-mode kernel that reports something else is a stale install.
const DefaultVersion = "v1.19.35"

// The fixed install paths root kernel mode is pinned to: the
// privileged helper only ever runs this binary with this data dir,
// and the sudoers grant names exactly these paths.
const (
	RootBin         = "/usr/local/bin/mihomo"
	RootDataDir     = "/var/lib/mihomo-server/data"
	RootSudoersPath = "/etc/sudoers.d/mxserver"
)
