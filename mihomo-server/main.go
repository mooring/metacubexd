// mxserver: a small Go control server for mihomo.
//
// It supervises a mihomo binary (sidecar), stores named profiles on disk,
// serves the prebuilt MetaCubeXD web UI, and exposes a token-authenticated
// control API for the things mihomo's own API cannot do: profile CRUD,
// subscription import, profile activation (switching), and appending
// persistent override rules.
//
// The browser talks to mihomo's external-controller API directly for
// nodes / connections / rules / logs; this server only manages files and
// the kernel process.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

// ---------------------------------------------------------------------------
// Config

type Config struct {
	Addr        string // UI + control API listen address
	DataDir     string // mihomo home: active config, logs, caches
	ProfilesDir string
	UIDir       string
	MihomoBin   string
	APIAddr     string // external-controller written into the active config
	Token       string // control API bearer token
	Secret      string // mihomo API secret injected at activation
	Validate    bool   // run `mihomo -t` before swapping the active config
	Autostart   bool   // start the kernel on boot if a config exists
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func genToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		log.Fatalf("rand: %v", err)
	}
	return hex.EncodeToString(b)
}

// ---------------------------------------------------------------------------
// YAML helpers (node API: the stored profile bytes are never rewritten;
// all edits happen on the generated active config)

func parseDoc(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("top level is not a YAML mapping")
	}
	return &doc, nil
}

func mapGet(root *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return root.Content[i+1]
		}
	}
	return nil
}

func mapSet(root *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			root.Content[i+1] = val
			return
		}
	}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, val)
}

func mapDelete(root *yaml.Node, key string) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			root.Content = append(root.Content[:i], root.Content[i+2:]...)
			return
		}
	}
}

func strNode(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

func intNode(n int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(n)}
}

func boolNode(b bool) *yaml.Node {
	v := "false"
	if b {
		v = "true"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: v}
}

func encodeDoc(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---------------------------------------------------------------------------
// Kernel supervisor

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

// pidAlive reports whether pid exists. A root-owned process signals
// EPERM rather than success for an unprivileged caller — that still
// proves existence, which is all the root-mode watcher needs.
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func (k *Kernel) runningLocked() (bool, int) {
	if k.helper != "" {
		if pidAlive(k.rootPID) {
			return true, k.rootPID
		}
		return false, 0
	}
	if k.cmd != nil && k.cmd.Process != nil && k.cmd.ProcessState == nil {
		return true, k.cmd.Process.Pid
	}
	return false, 0
}

func (k *Kernel) Status() (bool, int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.runningLocked()
}

// details returns the bookkeeping the UI's KernelState shape needs.
func (k *Kernel) details() (startedAt time.Time, lastExit *int, lastErr string) {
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
func apiBase(addr string) string {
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
func apiAlive(base, secret string) bool {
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
func apiAnswers(base string) bool {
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
func (k *Kernel) logTail() string {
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
			return fmt.Errorf("kernel exited during startup — %s", k.logTail())
		default:
		}
		if apiAlive(apiBase(k.apiAddr), k.secret) {
			select {
			case <-done:
				return fmt.Errorf("kernel exited during startup — %s", k.logTail())
			case <-time.After(300 * time.Millisecond):
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("kernel did not answer on %s within 30s — %s", k.apiAddr, k.logTail())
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
	if k.bin != rootKernelBin {
		k.mu.Unlock()
		return fmt.Errorf("root kernel mode always runs %s, but the selected kernel is %s — switch back to the bundled kernel or turn root kernel mode off", rootKernelBin, k.bin)
	}
	if k.dataDir != rootKernelDataDir || k.cfgPath != filepath.Join(rootKernelDataDir, "config.yaml") || k.logPath != filepath.Join(rootKernelDataDir, "mihomo.log") {
		k.mu.Unlock()
		return fmt.Errorf("root kernel mode requires the standard install paths (data dir %s)", rootKernelDataDir)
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
	for pidAlive(pid) {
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
func (k *Kernel) adoptRoot(pid int) {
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
		return err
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
	host := apiBase(apiAddr)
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

// ---------------------------------------------------------------------------
// Server

type Server struct {
	cfg           Config
	kernel        *Kernel
	kernelVersion string

	// Kernel version management: the binary the server was started
	// with (bundled) versus managed downloads under <data>/kernels.
	bundledBin     string
	bundledVersion string
	switchMu       sync.Mutex
	relMu          sync.Mutex
	relCache       []string
	relCachedAt    time.Time

	// Parsed geosite.dat cache for the Extend page's Geo search. The
	// file is re-parsed only when its size or mtime changes.
	geoMu     sync.Mutex
	geoDB     *geoSiteDB
	geoDBMod  time.Time
	geoDBSize int64
}

// kernelState is the dashboard's KernelState shape (types/control.ts):
// it also carries the external-controller address and secret, which is
// how the UI learns where the kernel API lives.
type kernelState struct {
	Status             string `json:"status"`
	Pid                int    `json:"pid,omitempty"`
	StartedAt          int64  `json:"startedAt,omitempty"`
	Version            string `json:"version,omitempty"`
	ExternalController string `json:"externalController"`
	Secret             string `json:"secret"`
	LastExitCode       *int   `json:"lastExitCode,omitempty"`
	LastError          string `json:"lastError,omitempty"`
}

func (s *Server) kernelState() kernelState {
	running, pid := s.kernel.Status()
	startedAt, lastExit, lastErr := s.kernel.details()
	st := kernelState{
		Status:             "stopped",
		ExternalController: s.cfg.APIAddr,
		Secret:             s.cfg.Secret,
		LastExitCode:       lastExit,
		LastError:          lastErr,
	}
	if running {
		st.Status = "running"
		st.Pid = pid
		st.Version = s.kernelVersion
		if !startedAt.IsZero() {
			st.StartedAt = startedAt.UnixMilli()
		}
	}
	return st
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func sanitizeName(name string) (string, error) {
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, "/\\") {
		return "", fmt.Errorf("invalid profile name %q", name)
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.'
		if !ok {
			return "", fmt.Errorf("invalid character %q in profile name", r)
		}
	}
	return name, nil
}

func (s *Server) profilePath(name string) string {
	return filepath.Join(s.cfg.ProfilesDir, name+".yaml")
}

func (s *Server) rulesPath(name string) string {
	return filepath.Join(s.cfg.ProfilesDir, name+".rules")
}

func (s *Server) activeName() string {
	b, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "active.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *Server) readOverrides(name string) []string {
	b, err := os.ReadFile(s.rulesPath(name))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// --- profile metadata (dashboard contract) ----------------------------------

// profileSidecar persists what the profile file itself cannot say: the
// subscription URL a remote profile was imported from (needed for
// refresh), the raw subscription-userinfo header, and the auto-update
// interval the UI sets. Stored as <name>.meta.json next to the profile.
type profileSidecar struct {
	URL            string `json:"url,omitempty"`
	Userinfo       string `json:"userinfo,omitempty"`
	UpdateInterval int    `json:"updateInterval,omitempty"`
}

func (s *Server) metaPath(name string) string {
	return filepath.Join(s.cfg.ProfilesDir, name+".meta.json")
}

func (s *Server) loadSidecar(name string) profileSidecar {
	var sc profileSidecar
	b, err := os.ReadFile(s.metaPath(name))
	if err != nil {
		return sc
	}
	json.Unmarshal(b, &sc) //nolint:errcheck
	return sc
}

func (s *Server) saveSidecar(name string, sc profileSidecar) {
	b, err := json.Marshal(sc)
	if err != nil {
		return
	}
	os.WriteFile(s.metaPath(name), b, 0o644) //nolint:errcheck
}

type subInfo struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"`
}

// parseUserinfo parses a subscription-userinfo header
// ("upload=..; download=..; total=..; expire=.."). Returns nil when the
// header carries no numbers at all.
func parseUserinfo(raw string) *subInfo {
	if raw == "" {
		return nil
	}
	si := &subInfo{}
	seen := false
	for _, part := range strings.Split(raw, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(kv[1]), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(kv[0]) {
		case "upload":
			si.Upload, seen = v, true
		case "download":
			si.Download, seen = v, true
		case "total":
			si.Total, seen = v, true
		case "expire":
			si.Expire, seen = v, true
		}
	}
	if !seen {
		return nil
	}
	return si
}

// profileMeta builds the dashboard's ProfileMeta shape for one profile.
func (s *Server) profileMeta(name string) map[string]any {
	sc := s.loadSidecar(name)
	typ := "local"
	if sc.URL != "" {
		typ = "remote"
	}
	var updated int64
	if fi, err := os.Stat(s.profilePath(name)); err == nil {
		updated = fi.ModTime().UnixMilli()
	}
	m := map[string]any{
		"id": name, "name": name, "type": typ, "updatedAt": updated,
	}
	if sc.URL != "" {
		m["url"] = sc.URL
	}
	if sc.UpdateInterval > 0 {
		m["updateInterval"] = sc.UpdateInterval
	}
	if si := parseUserinfo(sc.Userinfo); si != nil {
		m["subscriptionInfo"] = si
	}
	if name == s.activeName() {
		m["active"] = true
	}
	return m
}

func (s *Server) profileNames() []string {
	entries, err := os.ReadDir(s.cfg.ProfilesDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !(strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml")) {
			continue
		}
		names = append(names, strings.TrimSuffix(strings.TrimSuffix(n, ".yaml"), ".yml"))
	}
	sort.Strings(names)
	return names
}

// buildConfig renders the active config for a profile: the stored YAML with
// the controller address/secret injected and override rules prepended.
func (s *Server) buildConfig(name string) ([]byte, error) {
	raw, err := os.ReadFile(s.profilePath(name))
	if err != nil {
		return nil, err
	}
	out, err := s.renderContent(raw, s.readOverrides(name), s.loadExtend(), s.loadAutoSwitch(), s.loadConfigOverrides())
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", name, err)
	}
	return out, nil
}

// renderContent injects the controller address/secret into a config
// document and prepends any override rules.
func (s *Server) renderContent(raw []byte, overrides []string, ext ExtendConfig, asw AutoSwitchConfig, cfgOverrides map[string]any) ([]byte, error) {
	doc, err := parseDoc(raw)
	if err != nil {
		return nil, err
	}
	root := doc.Content[0]
	// Global config-page settings overwrite the profile's own values
	// for the same keys, on every profile. The controller/secret
	// injection below runs after this, so those stay server-owned
	// even if a 'secret' key was saved into the overrides.
	keys := make([]string, 0, len(cfgOverrides))
	for k := range cfgOverrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := applySectionValue(root, k, cfgOverrides[k]); err != nil {
			return nil, fmt.Errorf("config override %q: %w", k, err)
		}
	}
	mapSet(root, "external-controller", strNode(s.cfg.APIAddr))
	mapSet(root, "secret", strNode(s.cfg.Secret))
	applyDefaults(root)

	// Compose the final rule list: global extend prepend, per-profile
	// override rules, the profile's own rules (minus the extend's
	// delete list, exact string match), global extend append.
	if len(overrides) > 0 || len(ext.Prepend) > 0 || len(ext.Append) > 0 || len(ext.Delete) > 0 {
		rules := mapGet(root, "rules")
		if rules == nil || rules.Kind != yaml.SequenceNode {
			rules = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			mapSet(root, "rules", rules)
		}
		del := make(map[string]bool, len(ext.Delete))
		for _, d := range ext.Delete {
			del[strings.TrimSpace(d)] = true
		}
		nodes := make([]*yaml.Node, 0, len(ext.Prepend)+len(overrides)+len(rules.Content)+len(ext.Append))
		for _, r := range ext.Prepend {
			nodes = append(nodes, strNode(r))
		}
		for _, r := range overrides {
			nodes = append(nodes, strNode(r))
		}
		for _, rn := range rules.Content {
			if del[strings.TrimSpace(rn.Value)] {
				continue
			}
			nodes = append(nodes, rn)
		}
		for _, r := range ext.Append {
			nodes = append(nodes, strNode(r))
		}
		rules.Content = nodes
	}
	applyAutoSwitch(root, asw)
	return encodeDoc(doc)
}

// applyDefaults fills the server's default settings into a rendered
// config wherever the profile does not set them itself: allow-lan and
// unified-delay on, TUN device enabled with the mixed stack. A key the
// profile sets explicitly always wins — in particular a stored
// tun.enable: false from the dashboard's TUN switch stays off. A
// profile with no tun block at all gets a complete one (auto-route +
// auto-detect-interface, same shape the TUN endpoint writes). The
// stored profile is never modified.
func applyDefaults(root *yaml.Node) {
	if mapGet(root, "allow-lan") == nil {
		mapSet(root, "allow-lan", boolNode(true))
	}
	if mapGet(root, "unified-delay") == nil {
		mapSet(root, "unified-delay", boolNode(true))
	}
	tun := mapGet(root, "tun")
	if tun == nil || tun.Kind != yaml.MappingNode {
		tun = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapSet(root, "tun", tun)
		mapSet(tun, "enable", boolNode(true))
		mapSet(tun, "stack", strNode("mixed"))
		mapSet(tun, "auto-route", boolNode(true))
		mapSet(tun, "auto-detect-interface", boolNode(true))
		return
	}
	if mapGet(tun, "enable") == nil {
		mapSet(tun, "enable", boolNode(true))
	}
	if mapGet(tun, "stack") == nil {
		mapSet(tun, "stack", strNode("mixed"))
	}
}

// Geodata files mihomo needs in its data dir for GEOIP/GEOSITE rules.
// mihomo downloads them itself from GitHub, which is unreachable from
// some networks (activation then fails at `mihomo -t` with "Can't find
// MMDB, start download"). Fetch missing ones from the jsDelivr mirror
// of the official meta-rules-dat release branch instead. Best-effort:
// failures are logged and validation proceeds, so mihomo's own
// downloader remains the fallback.
var geodataFiles = []string{"geoip.metadb", "geosite.dat"}

func (s *Server) ensureGeodata(force bool) {
	for _, name := range geodataFiles {
		dst := filepath.Join(s.cfg.DataDir, name)
		if !force && fileExists(dst) {
			continue
		}
		url := "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/" + name
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			log.Printf("geodata: download %s: %v (mihomo will try on its own)", name, err)
			cancel()
			continue
		}
		func() {
			defer resp.Body.Close()
			defer cancel()
			if resp.StatusCode != http.StatusOK {
				log.Printf("geodata: download %s: HTTP %s (mihomo will try on its own)", name, resp.Status)
				return
			}
			tmp := dst + ".tmp"
			f, err := os.Create(tmp)
			if err != nil {
				return
			}
			_, copyErr := io.Copy(f, resp.Body)
			closeErr := f.Close()
			if copyErr == nil && closeErr == nil && os.Rename(tmp, dst) == nil {
				log.Printf("geodata: downloaded %s from mirror", name)
				return
			}
			os.Remove(tmp)
		}()
	}
}

// validateConfigFile runs `mihomo -t` on a rendered config file.
// It is a no-op when validation is disabled or no binary is known.
func (s *Server) validateConfigFile(path string) error {
	if !s.cfg.Validate || s.cfg.MihomoBin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.cfg.MihomoBin, "-t", "-d", s.cfg.DataDir, "-f", path)
	if b, err := cmd.CombinedOutput(); err != nil {
		if strings.TrimSpace(string(b)) == "" {
			// No output at all means the binary itself could not
			// run (wrong platform, corrupt) — say so, instead of
			// blaming the config with an empty reason.
			return fmt.Errorf("mihomo -t could not run %s: %w", s.cfg.MihomoBin, err)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) > 6 {
			lines = lines[len(lines)-6:]
		}
		return fmt.Errorf("mihomo -t rejected the config: %s", strings.Join(lines, " | "))
	}
	return nil
}

func (s *Server) activate(name string) error {
	return s.activateRendered(name, false, true)
}

// activateRendered validates and swaps in a profile's rendered config.
// forceRestart skips the hot-reload path (TUN changes need a real
// restart to re-create the interface); startIfStopped controls whether
// a stopped kernel is started (plain activation) or left stopped with
// the new config staged (settings writes).
func (s *Server) activateRendered(name string, forceRestart, startIfStopped bool) error {
	s.ensureGeodata(false)
	out, err := s.buildConfig(name)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(s.cfg.DataDir, "config.yaml")
	tmpPath := cfgPath + ".tmp"
	if err := os.WriteFile(tmpPath, out, 0o644); err != nil {
		return err
	}
	if err := s.validateConfigFile(tmpPath); err != nil {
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
	out, err := s.renderContent([]byte(bootstrapProfile), nil, ExtendConfig{}, AutoSwitchConfig{}, s.loadConfigOverrides())
	if err != nil {
		log.Printf("render bootstrap: %v", err)
		return err
	}
	tmp := filepath.Join(s.cfg.DataDir, "config.yaml.tmp")
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		log.Printf("render bootstrap: %v", err)
		return err
	}
	if err := s.validateConfigFile(tmp); err != nil {
		os.Remove(tmp) //nolint:errcheck
		logErrorf("render bootstrap: fallback config does not validate, kernel left stopped: %s", errorReason(err))
		logDebugf("render bootstrap: validation output: %v", err)
		return err
	}
	if err := os.Rename(tmp, s.kernel.cfgPath); err != nil {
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
	name := s.activeName()
	if name == "" {
		return s.renderBootstrap()
	}
	s.ensureGeodata(false)
	out, err := s.buildConfig(name)
	if err != nil {
		log.Printf("render: %v", err)
		return err
	}
	tmp := filepath.Join(s.cfg.DataDir, "config.yaml.tmp")
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		log.Printf("render: %v", err)
		return err
	}
	if err := s.validateConfigFile(tmp); err != nil {
		os.Remove(tmp) //nolint:errcheck
		logErrorf("render: active profile %q no longer validates, keeping previous config: %s", name, errorReason(err))
		logDebugf("render: validation output for %q: %v", name, err)
		return err
	}
	if err := os.Rename(tmp, s.kernel.cfgPath); err != nil {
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
		if pid := s.rootHelperPID(); pid > 0 {
			if apiAlive(apiBase(s.cfg.APIAddr), s.cfg.Secret) {
				s.kernel.adoptRoot(pid)
				return
			}
			log.Printf("root kernel: stopping stale helper kernel (pid %d) that does not answer with our secret", pid)
			exec.Command("sudo", "-n", rootHelperPath(), "stop").Run() //nolint:errcheck
		}
	}
	base := apiBase(s.cfg.APIAddr)
	if !apiAlive(base, s.cfg.Secret) {
		if apiAnswers(base) {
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
	for i := 0; i < 25 && apiAlive(base, s.cfg.Secret); i++ {
		time.Sleep(120 * time.Millisecond)
	}
	if apiAlive(base, s.cfg.Secret) {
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

// --- handlers ---------------------------------------------------------------

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	running, pid := s.kernel.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"kernelRunning": running,
		"kernelPid":     pid,
		"activeProfile": s.activeName(),
		"apiAddr":       s.cfg.APIAddr,
	})
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, name := range s.profileNames() {
		out = append(out, s.profileMeta(name))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	content, err := os.ReadFile(s.profilePath(name))
	if err != nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"meta": s.profileMeta(name), "content": string(content),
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
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Type != "" && req.Type != "local" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("profile type %q is not supported by mxserver (local and remote only)", req.Type))
		return
	}
	name, err := sanitizeName(req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if fileExists(s.profilePath(name)) {
		writeErr(w, http.StatusConflict, fmt.Errorf("profile %s already exists", name))
		return
	}
	content := minimalProfile
	if req.Content != nil {
		content = *req.Content
	}
	if _, err := parseDoc([]byte(content)); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("not a valid mihomo YAML: %w", err))
		return
	}
	if err := os.WriteFile(s.profilePath(name), []byte(content), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.profileMeta(name))
}

func (s *Server) handlePutProfile(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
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
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if _, err := parseDoc(body); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("not a valid mihomo YAML: %w", err))
		return
	}
	if err := os.WriteFile(s.profilePath(name), body, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "size": len(body)})
}

func (s *Server) updateProfileJSON(w http.ResponseWriter, r *http.Request, name string) {
	if !fileExists(s.profilePath(name)) {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	var req struct {
		Name           *string `json:"name"`
		Content        *string `json:"content"`
		UpdateInterval *int    `json:"updateInterval"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Content != nil {
		if _, err := parseDoc([]byte(*req.Content)); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("not a valid mihomo YAML: %w", err))
			return
		}
		if err := os.WriteFile(s.profilePath(name), []byte(*req.Content), 0o644); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if req.UpdateInterval != nil {
		sc := s.loadSidecar(name)
		sc.UpdateInterval = *req.UpdateInterval
		s.saveSidecar(name, sc)
	}
	if req.Name != nil && *req.Name != name {
		newName, err := sanitizeName(*req.Name)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if fileExists(s.profilePath(newName)) {
			writeErr(w, http.StatusConflict, fmt.Errorf("profile %s already exists", newName))
			return
		}
		os.Rename(s.profilePath(name), s.profilePath(newName)) //nolint:errcheck
		os.Rename(s.metaPath(name), s.metaPath(newName))       //nolint:errcheck
		os.Rename(s.rulesPath(name), s.rulesPath(newName))     //nolint:errcheck
		if s.activeName() == name {
			os.WriteFile(filepath.Join(s.cfg.DataDir, "active.txt"), []byte(newName+"\n"), 0o644) //nolint:errcheck
		}
		name = newName
	}
	writeJSON(w, http.StatusOK, s.profileMeta(name))
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if name == s.activeName() {
		writeErr(w, http.StatusConflict, fmt.Errorf("profile %s is active; activate another one first", name))
		return
	}
	os.Remove(s.profilePath(name))
	os.Remove(s.rulesPath(name))
	os.Remove(s.metaPath(name))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDuplicateProfile(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	content, err := os.ReadFile(s.profilePath(name))
	if err != nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	json.NewDecoder(r.Body).Decode(&req) //nolint:errcheck — body is optional
	base := req.Name
	if base == "" {
		base = name + "-copy"
	}
	base, err = sanitizeName(base)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	target := base
	for i := 2; fileExists(s.profilePath(target)); i++ {
		target = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.WriteFile(s.profilePath(target), content, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if sc := s.loadSidecar(name); sc != (profileSidecar{}) {
		s.saveSidecar(target, sc)
	}
	if rules, err := os.ReadFile(s.rulesPath(name)); err == nil {
		os.WriteFile(s.rulesPath(target), rules, 0o644) //nolint:errcheck
	}
	writeJSON(w, http.StatusOK, s.profileMeta(target))
}

// fetchSubscription downloads a subscription the way a Clash client
// would (clash.meta UA — panels content-negotiate on it) and validates
// that the body is a mihomo YAML document.
func (s *Server) fetchSubscription(url string) (body []byte, userinfo string, err error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, "", fmt.Errorf("url must be http(s)")
	}
	hreq, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	hreq.Header.Set("User-Agent", "clash.meta")
	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(hreq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("fetch returned %s", resp.Status)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, "", err
	}
	if _, err := parseDoc(body); err != nil {
		return nil, "", fmt.Errorf("fetched content is not a valid mihomo YAML: %w", err)
	}
	return body, resp.Header.Get("subscription-userinfo"), nil
}

// importSubscription fetches a subscription into the profile store and
// records its origin in the sidecar so it can be refreshed later.
func (s *Server) importSubscription(name, url string) error {
	body, userinfo, err := s.fetchSubscription(url)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.profilePath(name), body, 0o644); err != nil {
		return err
	}
	sc := s.loadSidecar(name)
	sc.URL = url
	sc.Userinfo = userinfo
	s.saveSidecar(name, sc)
	return nil
}

func (s *Server) handleImportURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name, err := sanitizeName(req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	body, userinfo, err := s.fetchSubscription(req.URL)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	if err := os.WriteFile(s.profilePath(name), body, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	sc := s.loadSidecar(name)
	sc.URL = req.URL
	sc.Userinfo = userinfo
	s.saveSidecar(name, sc)
	writeJSON(w, http.StatusOK, map[string]any{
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
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var name string
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		var err error
		name, err = sanitizeName(*req.Name)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		// Derive a name from the URL's last path segment (or host).
		raw := req.URL
		if u, err := reqURLPath(raw); err == nil {
			raw = u
		}
		derived, derr := sanitizeName(raw)
		if derr != nil || derived == "" {
			derived = "imported"
		}
		name = derived
		for i := 2; fileExists(s.profilePath(name)); i++ {
			name = fmt.Sprintf("%s-%d", derived, i)
		}
	}
	if err := s.importSubscription(name, req.URL); err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, s.profileMeta(name))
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
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sc := s.loadSidecar(name)
	if sc.URL == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("profile %s has no subscription URL to refresh from", name))
		return
	}
	if err := s.importSubscription(name, sc.URL); err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, s.profileMeta(name))
}

func (s *Server) handleRefreshAndActivate(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sc := s.loadSidecar(name)
	if sc.URL == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("profile %s has no subscription URL to refresh from", name))
		return
	}
	if err := s.importSubscription(name, sc.URL); err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	if err := s.activate(name); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"meta": s.profileMeta(name), "kernel": s.kernelState(),
	})
}

func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// The dashboard expects a ValidateResult body either way (its HTTP
	// client throws on non-2xx), so failures are reported in-band.
	fail := func(err error) {
		writeJSON(w, http.StatusOK, map[string]any{"valid": false, "message": err.Error()})
	}
	out, err := s.buildConfig(name)
	if err != nil {
		fail(err)
		return
	}
	s.ensureGeodata(false)
	tmpPath := filepath.Join(s.cfg.DataDir, "validate.tmp.yaml")
	if err := os.WriteFile(tmpPath, out, 0o644); err != nil {
		fail(err)
		return
	}
	defer os.Remove(tmpPath)
	if err := s.validateConfigFile(tmpPath); err != nil {
		fail(err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": true, "message": "ok"})
}

func (s *Server) handleActivate(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if _, err := os.Stat(s.profilePath(name)); err != nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no such profile: %s", name))
		return
	}
	if err := s.activate(name); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, s.kernelState())
}

func (s *Server) handleGetRules(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rules := s.readOverrides(name)
	if rules == nil {
		rules = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"profile": name, "rules": rules})
}

// saveRules writes the override file; if the profile is active it is
// re-activated so the change takes effect immediately.
func (s *Server) saveRules(w http.ResponseWriter, name string, rules []string) {
	content := strings.Join(rules, "\n")
	if content != "" {
		content += "\n"
	}
	if err := os.WriteFile(s.rulesPath(name), []byte(content), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	resp := map[string]any{"profile": name, "rules": rules, "applied": false}
	if name == s.activeName() {
		if err := s.activate(name); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("rules saved but activation failed: %w", err))
			return
		}
		resp["applied"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutRules(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		Rules []string `json:"rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.saveRules(w, name, req.Rules)
}

func (s *Server) handleAppendRules(w http.ResponseWriter, r *http.Request) {
	name, err := sanitizeName(r.PathValue("name"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		Rule  string   `json:"rule"`
		Rules []string `json:"rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rules := s.readOverrides(name)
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
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, s.kernelState())
	}
}

func (s *Server) handleKernelStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.kernelState())
}

// handleKernelRollback restores the config.yaml.bak left by the previous
// activation and restarts the kernel on it.
func (s *Server) handleKernelRollback(w http.ResponseWriter, r *http.Request) {
	cfgPath := filepath.Join(s.cfg.DataDir, "config.yaml")
	bak, err := os.ReadFile(cfgPath + ".bak")
	if err != nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no backup config to roll back to"))
		return
	}
	if err := os.WriteFile(cfgPath, bak, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.restartOrStart(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.kernelState())
}

// handleKernelRecover resets the running config to a minimal direct-only
// one — the last-resort escape hatch when even the backup is bad.
func (s *Server) handleKernelRecover(w http.ResponseWriter, r *http.Request) {
	out, err := s.renderContent([]byte(minimalProfile), nil, ExtendConfig{}, AutoSwitchConfig{}, map[string]any{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cfgPath := filepath.Join(s.cfg.DataDir, "config.yaml")
	if cur, err := os.ReadFile(cfgPath); err == nil {
		os.WriteFile(cfgPath+".bak", cur, 0o644) //nolint:errcheck
	}
	tmpPath := cfgPath + ".tmp"
	if err := os.WriteFile(tmpPath, out, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.validateConfigFile(tmpPath); err != nil {
		os.Remove(tmpPath)
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	os.Remove(filepath.Join(s.cfg.DataDir, "active.txt"))
	if err := s.restartOrStart(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.kernelState())
}

func (s *Server) restartOrStart() error {
	if ok, _ := s.kernel.Status(); ok {
		return s.kernel.Restart()
	}
	return s.kernel.Start()
}

// --- kernel version management ----------------------------------------------

// Only stable vX.Y.Z tags are offered/accepted: mihomo also publishes
// prerelease tags that should never be a one-click switch target.
var stableVersionRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func sortVersionsDesc(vs []string) {
	parts := func(v string) [3]int {
		m := stableVersionRe.FindStringSubmatch(v)
		var p [3]int
		for i := 0; i < 3 && m != nil; i++ {
			p[i], _ = strconv.Atoi(m[i+1])
		}
		return p
	}
	sort.Slice(vs, func(i, j int) bool {
		a, b := parts(vs[i]), parts(vs[j])
		for k := 0; k < 3; k++ {
			if a[k] != b[k] {
				return a[k] > b[k]
			}
		}
		return false
	})
}

// detectKernelVersion runs `<bin> -v` and extracts the vX.Y.Z token.
func detectKernelVersion(bin string) string {
	out, err := exec.Command(bin, "-v").Output()
	if err != nil {
		return ""
	}
	for _, f := range strings.Fields(string(out)) {
		if stableVersionRe.MatchString(f) {
			return f
		}
	}
	return ""
}

func (s *Server) kernelsDir() string {
	return filepath.Join(s.cfg.DataDir, "kernels")
}

func (s *Server) managedKernelPath(version string) string {
	return filepath.Join(s.kernelsDir(), "mihomo-"+version)
}

func (s *Server) kernelChoicePath() string {
	return filepath.Join(s.cfg.DataDir, "kernel.txt")
}

// remoteVersions lists recent stable mihomo release tags from the
// GitHub API (the tags endpoint — the releases payload is megabytes
// of asset metadata), cached for 30 minutes. Any failure yields nil —
// the version list then shows local kernels only.
func (s *Server) remoteVersions() []string {
	s.relMu.Lock()
	defer s.relMu.Unlock()
	if s.relCache != nil && time.Since(s.relCachedAt) < 30*time.Minute {
		return s.relCache
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.github.com/repos/MetaCubeX/mihomo/tags?per_page=30", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "mxserver")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var tags []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&tags); err != nil {
		return nil
	}
	var out []string
	for _, tag := range tags {
		if stableVersionRe.MatchString(tag.Name) {
			out = append(out, tag.Name)
		}
	}
	s.relCache = out
	s.relCachedAt = time.Now()
	return out
}

func (s *Server) handleKernelVersions(w http.ResponseWriter, r *http.Request) {
	set := map[string]bool{}
	if s.bundledVersion != "" {
		set[s.bundledVersion] = true
	}
	if entries, err := os.ReadDir(s.kernelsDir()); err == nil {
		for _, e := range entries {
			if v := strings.TrimPrefix(e.Name(), "mihomo-"); stableVersionRe.MatchString(v) {
				set[v] = true
			}
		}
	}
	for _, v := range s.remoteVersions() {
		set[v] = true
	}
	versions := make([]string, 0, len(set))
	for v := range set {
		versions = append(versions, v)
	}
	sortVersionsDesc(versions)
	out := map[string]any{"versions": versions, "bundled": s.bundledVersion}
	if s.kernelVersion != "" {
		out["current"] = s.kernelVersion
	}
	writeJSON(w, http.StatusOK, out)
}

// downloadKernel fetches a mihomo release binary (direct from GitHub,
// with public mirror prefixes as fallbacks — the same reachability
// problem as the geodata), verifies it reports the requested version,
// and installs it under the kernels dir.
func (s *Server) downloadKernel(version string) (string, error) {
	if runtime.GOOS == "windows" {
		return "", fmt.Errorf("kernel download is not supported on windows")
	}
	asset := fmt.Sprintf("mihomo-%s-%s-%s.gz", runtime.GOOS, runtime.GOARCH, version)
	direct := "https://github.com/MetaCubeX/mihomo/releases/download/" + version + "/" + asset
	urls := []string{
		direct,
		"https://ghproxy.net/" + direct,
		"https://gh-proxy.com/" + direct,
	}
	if err := os.MkdirAll(s.kernelsDir(), 0o755); err != nil {
		return "", err
	}
	tmp := s.managedKernelPath(version) + ".tmp"
	var lastErr error
	for _, u := range urls {
		if err := s.fetchKernelAsset(u, tmp); err != nil {
			lastErr = err
			log.Printf("kernel download %s: %v", u, err)
			continue
		}
		if got := detectKernelVersion(tmp); got != version {
			lastErr = fmt.Errorf("downloaded binary reports version %q, want %s", got, version)
			os.Remove(tmp)
			continue
		}
		final := s.managedKernelPath(version)
		if err := os.Rename(tmp, final); err != nil {
			return "", err
		}
		return final, nil
	}
	os.Remove(tmp)
	return "", fmt.Errorf("download %s: %w", version, lastErr)
}

func (s *Server) fetchKernelAsset(url, dst string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mxserver")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %s", resp.Status)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return err
	}
	defer gz.Close()
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, gz)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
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
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !stableVersionRe.MatchString(req.Version) {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid or non-stable version %q", req.Version))
		return
	}
	s.switchMu.Lock()
	defer s.switchMu.Unlock()

	target := ""
	if req.Version == s.bundledVersion && s.bundledBin != "" && fileExists(s.bundledBin) {
		target = s.bundledBin
	}
	if target == "" && fileExists(s.managedKernelPath(req.Version)) {
		target = s.managedKernelPath(req.Version)
	}
	if target == "" {
		p, err := s.downloadKernel(req.Version)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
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
	os.WriteFile(s.kernelChoicePath(), []byte(req.Version+"\n"), 0o644) //nolint:errcheck
	if running {
		s.renderActive()
		if err := s.kernel.Start(); err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("switched to %s but the kernel failed to start: %w", req.Version, err))
			return
		}
	}
	log.Printf("kernel switched to %s (%s)", req.Version, target)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- global extend (Clash Verge style) ----------------------------------------

// ExtendConfig is the global rules extend, in the shape Clash Verge
// uses: prepend rules run before everything, append rules after
// everything, and delete removes exact-matching rules from a
// profile's own list. One global file applies to EVERY profile at
// render time; the stored profiles are never modified.
type ExtendConfig struct {
	Prepend []string `yaml:"prepend" json:"prepend"`
	Append  []string `yaml:"append" json:"append"`
	Delete  []string `yaml:"delete" json:"delete"`
}

func (s *Server) extendPath() string {
	return filepath.Join(s.cfg.DataDir, "extend.yaml")
}

// loadExtend reads the global extend file. A missing file is an empty
// extend; a malformed one is logged and ignored so a bad edit cannot
// take every profile's activation down with it.
// ruleTarget returns the proxy or group a rule line sends traffic
// to: the last comma field, skipping a trailing no-resolve option.
// Logical rules (AND/OR/NOT) contain commas inside their condition
// lists, but the target still follows the final comma.
func ruleTarget(line string) string {
	i := strings.LastIndex(line, ",")
	if i < 0 {
		return ""
	}
	target := strings.TrimSpace(line[i+1:])
	if target == "no-resolve" {
		rest := line[:i]
		j := strings.LastIndex(rest, ",")
		if j < 0 {
			return ""
		}
		target = strings.TrimSpace(rest[j+1:])
	}
	return target
}

// profileTargetNames collects every name an extend rule may target
// in a profile: its proxies and proxy-groups, plus the builtins.
func profileTargetNames(content []byte) map[string]bool {
	names := map[string]bool{"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true}
	doc, err := parseDoc(content)
	if err != nil {
		return names
	}
	root := doc.Content[0]
	for _, key := range []string{"proxies", "proxy-groups"} {
		seq := mapGet(root, key)
		if seq == nil || seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range seq.Content {
			if nv := mapGet(item, "name"); nv != nil && nv.Value != "" {
				names[nv.Value] = true
			}
		}
	}
	return names
}

// Leveled server logs, mihomo-style, so failures can be filtered
// and grepped by level: the one-line reason at error level, the
// full tool output at debug level.
func logErrorf(format string, args ...any) { log.Printf("level=error "+format, args...) }
func logDebugf(format string, args ...any) { log.Printf("level=debug "+format, args...) }

// errorReason extracts the human reason from mihomo's output: the
// msg="..." of its level=error lines, joined onto one line.
func errorReason(err error) string {
	if err == nil {
		return ""
	}
	var msgs []string
	for _, line := range strings.Split(err.Error(), " | ") {
		if !strings.Contains(line, "level=error") {
			continue
		}
		if i := strings.Index(line, `msg="`); i >= 0 {
			rest := line[i+5:]
			if j := strings.Index(rest, `"`); j >= 0 {
				msgs = append(msgs, rest[:j])
			}
		}
	}
	if len(msgs) > 0 {
		return strings.Join(msgs, "; ")
	}
	s := err.Error()
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func (s *Server) loadExtend() ExtendConfig {
	ext := ExtendConfig{Prepend: []string{}, Append: []string{}, Delete: []string{}}
	b, err := os.ReadFile(s.extendPath())
	if err != nil {
		return ext
	}
	var parsed ExtendConfig
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		log.Printf("extend: ignoring malformed %s: %v", s.extendPath(), err)
		return ext
	}
	if parsed.Prepend != nil {
		ext.Prepend = parsed.Prepend
	}
	if parsed.Append != nil {
		ext.Append = parsed.Append
	}
	if parsed.Delete != nil {
		ext.Delete = parsed.Delete
	}
	return ext
}

func cleanRules(in []string) []string {
	out := []string{}
	for _, r := range in {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}

func (s *Server) handleGetExtend(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadExtend())
}

func (s *Server) handleSetExtend(w http.ResponseWriter, r *http.Request) {
	var req ExtendConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ext := ExtendConfig{
		Prepend: cleanRules(req.Prepend),
		Append:  cleanRules(req.Append),
		Delete:  cleanRules(req.Delete),
	}
	// Check rule targets against the active profile BEFORE saving:
	// a rule pointing at a group the profile does not define makes
	// every render of that profile fail validation, which used to
	// poison the store silently and freeze the running config.
	if name := s.activeName(); name != "" {
		if content, err := os.ReadFile(s.profilePath(name)); err == nil {
			names := profileTargetNames(content)
			for _, line := range append(append([]string{}, ext.Prepend...), ext.Append...) {
				if t := ruleTarget(line); t != "" && !names[t] {
					writeErr(w, http.StatusBadRequest, fmt.Errorf("extend rule %q targets %q, which the active profile %q does not define — extend not saved", line, t, name))
					return
				}
			}
		}
	}
	out, err := yaml.Marshal(ext)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.WriteFile(s.extendPath(), out, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Re-apply the active profile so the new rules are live at once
	// (hot reload when possible). A validation failure is reported —
	// the extend stays saved so the offending rule can be fixed.
	if name := s.activeName(); name != "" {
		if err := s.activateRendered(name, false, false); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, ext)
}

// --- global config overrides (config-page settings) --------------------------

// The dashboard's Config page edits mihomo settings (mode, ports,
// dns, sniffer, tun, ...). Those are the operator's settings, not a
// subscription's: they are stored globally in
// <data>/config-overrides.yaml and applied OVER every profile at
// render time, so they survive profile switches, subscription
// refreshes, config reloads and kernel restarts. Values are keyed
// by top-level config key; map values merge key-by-key (a null
// sub-value clears that sub-key), a null value clears the key.

func (s *Server) configOverridesPath() string {
	return filepath.Join(s.cfg.DataDir, "config-overrides.yaml")
}

// loadConfigOverrides reads the global store. A missing file is an
// empty store; a malformed one is logged and ignored so a bad edit
// cannot take every profile's activation down with it.
func (s *Server) loadConfigOverrides() map[string]any {
	out := map[string]any{}
	b, err := os.ReadFile(s.configOverridesPath())
	if err != nil {
		return out
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		log.Printf("config-overrides: ignoring malformed %s: %v", s.configOverridesPath(), err)
		return out
	}
	for k, v := range parsed {
		out[k] = v
	}
	return out
}

func (s *Server) saveConfigOverrides(m map[string]any) error {
	out, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(s.configOverridesPath(), out, 0o644)
}

// setConfigOverride merges one key into the global store, with the
// same semantics applySectionValue applies at render time.
func (s *Server) setConfigOverride(key string, value any) error {
	m := s.loadConfigOverrides()
	if value == nil {
		delete(m, key)
	} else if obj, isObj := value.(map[string]any); isObj {
		cur, _ := m[key].(map[string]any)
		if cur == nil {
			cur = map[string]any{}
		}
		for k, v := range obj {
			if v == nil {
				delete(cur, k)
			} else {
				cur[k] = v
			}
		}
		m[key] = cur
	} else {
		m[key] = value
	}
	return s.saveConfigOverrides(m)
}

// applySectionValue sets one top-level key on a config document:
// map values merge into an existing mapping key-by-key (a null
// sub-value clears that sub-key — the config page persists the same
// PARTIAL value it hot-applied, so replacing the whole section
// would drop sibling fields); scalars and arrays replace; a null
// value deletes the key.
func applySectionValue(root *yaml.Node, key string, value any) error {
	if value == nil {
		mapDelete(root, key)
		return nil
	}
	if obj, isObj := value.(map[string]any); isObj {
		if existing := mapGet(root, key); existing != nil && existing.Kind == yaml.MappingNode {
			keys := make([]string, 0, len(obj))
			for k := range obj {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if obj[k] == nil {
					mapDelete(existing, k)
					continue
				}
				child, err := jsonToYAML(obj[k])
				if err != nil {
					return err
				}
				mapSet(existing, k, child)
			}
			return nil
		}
	}
	node, err := jsonToYAML(value)
	if err != nil {
		return err
	}
	mapSet(root, key, node)
	return nil
}

// --- per-group auto-switch (keyword-driven) ----------------------------------

// AutoSwitchConfig maps a proxy-group name to its auto-switch setting.
// The keyword is the same text the dashboard's per-group find box
// holds: a case-insensitive substring ('|' separates alternatives).
// Protocols are the dashboard's per-group protocol filter tokens
// (capabilities udp|xudp|tfo, types type:<lowercase>) for the same
// group. When enabled, the group is rendered as a url-test group
// over only the members matching BOTH the keyword and the protocol
// selection — so the kernel's automatic selection runs inside the
// same subset the user filtered to in the dashboard. One global
// file applies to every profile at render time; stored profiles
// are never modified.
type AutoSwitchConfig struct {
	Groups map[string]AutoSwitchGroup `yaml:"groups" json:"groups"`
}

type AutoSwitchGroup struct {
	Keyword   string   `yaml:"keyword" json:"keyword"`
	Enabled   bool     `yaml:"enabled" json:"enabled"`
	Protocols []string `yaml:"protocols,omitempty" json:"protocols,omitempty"`
}

func (s *Server) autoSwitchPath() string {
	return filepath.Join(s.cfg.DataDir, "autoswitch.yaml")
}

// loadAutoSwitch reads the auto-switch file. A missing file is an
// empty config; a malformed one is logged and ignored so a bad edit
// cannot take every profile's activation down with it.
func (s *Server) loadAutoSwitch() AutoSwitchConfig {
	cfg := AutoSwitchConfig{Groups: map[string]AutoSwitchGroup{}}
	b, err := os.ReadFile(s.autoSwitchPath())
	if err != nil {
		return cfg
	}
	var parsed AutoSwitchConfig
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		log.Printf("autoswitch: ignoring malformed %s: %v", s.autoSwitchPath(), err)
		return cfg
	}
	if parsed.Groups != nil {
		cfg.Groups = parsed.Groups
	}
	return cfg
}

// keywordAlternatives splits a keyword into its '|'-separated,
// trimmed, non-empty alternatives.
func keywordAlternatives(keyword string) []string {
	out := []string{}
	for _, alt := range strings.Split(keyword, "|") {
		if alt = strings.TrimSpace(alt); alt != "" {
			out = append(out, alt)
		}
	}
	return out
}

// keywordMatches reports whether a node name contains any keyword
// alternative, case-insensitively (substring semantics, like a find
// box — emoji and CJK names work unchanged).
func keywordMatches(name string, alternatives []string) bool {
	lower := strings.ToLower(name)
	for _, alt := range alternatives {
		if strings.Contains(lower, strings.ToLower(alt)) {
			return true
		}
	}
	return false
}

// cleanProtocolOptions normalizes protocol filter tokens to the
// dashboard's vocabulary — capabilities udp|xudp|tfo and types
// type:<lowercase mihomo type> — deduplicated, anything else dropped.
func cleanProtocolOptions(opts []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, o := range opts {
		o = strings.ToLower(strings.TrimSpace(o))
		if o == "" || seen[o] {
			continue
		}
		if o != "udp" && o != "xudp" && o != "tfo" &&
			!(strings.HasPrefix(o, "type:") && len(o) > len("type:")) {
			continue
		}
		seen[o] = true
		out = append(out, o)
	}
	return out
}

// nodeMeta is the render-time view of one member's protocol facts,
// resolved from the profile document itself (the kernel is not
// consulted at render time). It mirrors what the dashboard's
// protocol filter sees in the kernel's proxy list as closely as
// static config allows.
type nodeMeta struct {
	typ  string // lowercase mihomo type
	udp  bool
	xudp bool
	tfo  bool
}

// inherentUDPTypes are transports that are UDP by construction —
// the kernel reports udp for them with or without the flag
// (verified against the kernel's /proxies output; wireguard is
// notably NOT one of them — its adapter reports udp false).
var inherentUDPTypes = map[string]bool{
	"hysteria": true, "hysteria2": true, "tuic": true,
}

func boolField(m *yaml.Node, key string) (value, present bool) {
	n := mapGet(m, key)
	if n == nil {
		return false, false
	}
	return n.Value == "true", true
}

func stringField(m *yaml.Node, key string) string {
	n := mapGet(m, key)
	if n == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(n.Value))
}

// buildNodeMetaIndex resolves protocol facts for every name a group
// member can reference: proxies from their own definitions; groups
// aggregated over their static members (only udp rolls up — any
// member — matching what the kernel reports for group entries).
// Names with no definition in the document (provider members,
// builtins) stay absent from the index, and a non-empty protocol
// selection never matches an absent name — the dashboard's rule for
// nodes it cannot describe.
func buildNodeMetaIndex(root *yaml.Node) map[string]nodeMeta {
	index := map[string]nodeMeta{}
	if proxies := mapGet(root, "proxies"); proxies != nil && proxies.Kind == yaml.SequenceNode {
		for _, p := range proxies.Content {
			if p.Kind != yaml.MappingNode {
				continue
			}
			name := mapGet(p, "name")
			if name == nil || name.Value == "" {
				continue
			}
			meta := nodeMeta{}
			if t := mapGet(p, "type"); t != nil {
				meta.typ = strings.ToLower(t.Value)
			}
			// udp, mirroring the kernel's reported value: UDP-native
			// transports always report true; http and wireguard
			// always report false (the flag is ignored there);
			// everything else reports the profile's udp flag.
			switch {
			case inherentUDPTypes[meta.typ]:
				meta.udp = true
			case meta.typ == "http" || meta.typ == "wireguard":
				meta.udp = false
			default:
				if v, ok := boolField(p, "udp"); ok {
					meta.udp = v
				}
			}
			// xudp, also kernel-mirrored: it is the packet-encoding
			// choice, not a general capability. vless defaults to
			// xudp encoding (anything but packetaddr reports true),
			// vmess reports true only with packet-encoding: xudp,
			// and every other transport reports false.
			switch pe := stringField(p, "packet-encoding"); meta.typ {
			case "vless":
				meta.xudp = pe != "packetaddr"
			case "vmess":
				meta.xudp = pe == "xudp"
			}
			if v, ok := boolField(p, "tfo"); ok {
				meta.tfo = v
			}
			index[name.Value] = meta
		}
	}
	groups := mapGet(root, "proxy-groups")
	if groups == nil || groups.Kind != yaml.SequenceNode {
		return index
	}
	members := map[string][]string{}
	groupType := map[string]string{}
	for _, g := range groups.Content {
		if g.Kind != yaml.MappingNode {
			continue
		}
		name := mapGet(g, "name")
		if name == nil || name.Value == "" {
			continue
		}
		if t := mapGet(g, "type"); t != nil {
			groupType[name.Value] = strings.ToLower(t.Value)
		}
		if ps := mapGet(g, "proxies"); ps != nil && ps.Kind == yaml.SequenceNode {
			for _, m := range ps.Content {
				members[name.Value] = append(members[name.Value], m.Value)
			}
		}
	}
	// Group metas depend on member metas (groups can nest), so
	// resolve with memoized recursion and a cycle guard. Only udp
	// rolls up (any member) — the kernel reports a group's own
	// xudp and tfo as false even when members have them.
	var resolve func(name string, visiting map[string]bool) nodeMeta
	resolve = func(name string, visiting map[string]bool) nodeMeta {
		if meta, ok := index[name]; ok {
			return meta
		}
		meta := nodeMeta{typ: groupType[name]}
		if visiting[name] {
			return meta
		}
		visiting[name] = true
		for _, member := range members[name] {
			mm := resolve(member, visiting)
			meta.udp = meta.udp || mm.udp
		}
		delete(visiting, name)
		index[name] = meta
		return meta
	}
	for name := range members {
		resolve(name, map[string]bool{})
	}
	return index
}

// protocolMatches mirrors the dashboard's matchesProxyFilterOptions
// over render-time meta: capability tokens OR together, type tokens
// OR together, the two facets AND; an empty selection matches all.
func protocolMatches(meta nodeMeta, known bool, opts []string) bool {
	if len(opts) == 0 {
		return true
	}
	if !known {
		return false
	}
	var caps, types []string
	for _, o := range opts {
		if strings.HasPrefix(o, "type:") {
			types = append(types, strings.TrimPrefix(o, "type:"))
		} else {
			caps = append(caps, o)
		}
	}
	if len(caps) > 0 {
		ok := false
		for _, c := range caps {
			switch c {
			case "udp":
				ok = ok || meta.udp
			case "xudp":
				ok = ok || meta.xudp
			case "tfo":
				ok = ok || meta.tfo
			}
		}
		if !ok {
			return false
		}
	}
	for _, t := range types {
		if meta.typ != t {
			continue
		}
		return true
	}
	return len(types) == 0
}

// keywordFilterRegex renders the alternatives as a mihomo `filter`
// regex with substring semantics, for groups whose members come from
// providers / include-all instead of an explicit proxies list.
func keywordFilterRegex(alternatives []string) string {
	quoted := make([]string, len(alternatives))
	for i, alt := range alternatives {
		quoted[i] = regexp.QuoteMeta(alt)
	}
	return "(?i)(" + strings.Join(quoted, "|") + ")"
}

// applyAutoSwitch rewrites the proxy-groups of a rendered document
// per the auto-switch config. A group whose keyword + protocol
// selection matches nothing is left untouched — an emptied group
// would be a dead group.
func applyAutoSwitch(root *yaml.Node, asw AutoSwitchConfig) {
	if len(asw.Groups) == 0 {
		return
	}
	groups := mapGet(root, "proxy-groups")
	if groups == nil || groups.Kind != yaml.SequenceNode {
		return
	}
	var metaIndex map[string]nodeMeta // built lazily, only if a group needs it
	for _, g := range groups.Content {
		if g.Kind != yaml.MappingNode {
			continue
		}
		nameNode := mapGet(g, "name")
		if nameNode == nil {
			continue
		}
		setting, ok := asw.Groups[nameNode.Value]
		if !ok || !setting.Enabled {
			continue
		}
		alts := keywordAlternatives(setting.Keyword)
		opts := cleanProtocolOptions(setting.Protocols)
		if len(alts) == 0 && len(opts) == 0 {
			continue
		}
		restricted := false
		if proxies := mapGet(g, "proxies"); proxies != nil && proxies.Kind == yaml.SequenceNode {
			matched := make([]*yaml.Node, 0, len(proxies.Content))
			for _, member := range proxies.Content {
				if len(alts) > 0 && !keywordMatches(member.Value, alts) {
					continue
				}
				if len(opts) > 0 {
					if metaIndex == nil {
						metaIndex = buildNodeMetaIndex(root)
					}
					meta, known := metaIndex[member.Value]
					if !protocolMatches(meta, known, opts) {
						continue
					}
				}
				matched = append(matched, member)
			}
			if len(matched) == 0 {
				continue
			}
			proxies.Content = matched
			restricted = true
		}
		// Members pulled in via providers / include-all are filtered
		// by keyword with mihomo's own filter (substring regex).
		// Protocol options cannot be applied to them: their protocol
		// facts exist only in the kernel at runtime, and mihomo's
		// group filter is name-based — provider-fed groups keep
		// keyword-only scoping.
		if len(alts) > 0 && (mapGet(g, "use") != nil || mapGet(g, "include-all") != nil ||
			mapGet(g, "include-all-proxies") != nil || mapGet(g, "include-all-providers") != nil) {
			mapSet(g, "filter", strNode(keywordFilterRegex(alts)))
			restricted = true
		}
		if !restricted {
			continue
		}
		// A manual (select) group becomes a url-test group over the
		// matched members, with the stability option set. A group
		// that is already automatic keeps its own health-check
		// tuning; only its membership was restricted above.
		typ := ""
		if t := mapGet(g, "type"); t != nil {
			typ = t.Value
		}
		if typ == "" || typ == "select" {
			mapSet(g, "type", strNode("url-test"))
			mapSet(g, "url", strNode("https://cp.cloudflare.com/generate_204"))
			mapSet(g, "expected-status", intNode(204))
			mapSet(g, "interval", intNode(180))
			mapSet(g, "timeout", intNode(5000))
			mapSet(g, "max-failed-times", intNode(3))
			mapSet(g, "tolerance", intNode(100))
		}
	}
}

func (s *Server) handleGetAutoSwitch(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadAutoSwitch())
}

func (s *Server) handleSetAutoSwitch(w http.ResponseWriter, r *http.Request) {
	var req AutoSwitchConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cfg := AutoSwitchConfig{Groups: map[string]AutoSwitchGroup{}}
	for name, g := range req.Groups {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		g.Protocols = cleanProtocolOptions(g.Protocols)
		// Entries with no keyword, no protocols and the switch off
		// carry no information; dropping them keeps the file minimal.
		if g.Keyword = strings.TrimSpace(g.Keyword); g.Keyword == "" && !g.Enabled && len(g.Protocols) == 0 {
			continue
		}
		cfg.Groups[name] = g
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.WriteFile(s.autoSwitchPath(), out, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Re-apply the active profile so the change is live at once. A
	// validation failure is reported — the config stays saved so
	// the offending entry can be fixed.
	if name := s.activeName(); name != "" {
		if err := s.activateRendered(name, false, false); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, cfg)
}

// --- TUN mode -----------------------------------------------------------------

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
	if name := s.activeName(); name != "" {
		if raw, err := os.ReadFile(s.profilePath(name)); err == nil {
			if doc, err := parseDoc(raw); err == nil {
				root = doc.Content[0]
			}
		}
	}
	if ov, has := s.loadConfigOverrides()["tun"]; has {
		applySectionValue(root, "tun", ov) //nolint:errcheck
	}
	tun := mapGet(root, "tun")
	if tun == nil || tun.Kind != yaml.MappingNode {
		return st
	}
	if en := mapGet(tun, "enable"); en != nil && en.Value == "true" {
		st["enabled"] = true
		st["mode"] = "tun"
	}
	if sk := mapGet(tun, "stack"); sk != nil && sk.Value != "" {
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
	name := s.activeName()
	if name == "" {
		return fmt.Errorf("no active profile: import and activate one first")
	}
	overrides := s.loadConfigOverrides()
	tunMap, _ := overrides["tun"].(map[string]any)
	hasBlock := tunMap != nil
	if !hasBlock {
		if raw, err := os.ReadFile(s.profilePath(name)); err == nil {
			if doc, err := parseDoc(raw); err == nil {
				hasBlock = mapGet(doc.Content[0], "tun") != nil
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
	overrides["tun"] = tunMap
	if err := s.saveConfigOverrides(overrides); err != nil {
		return err
	}
	return s.activateRendered(name, true, false)
}

func (s *Server) handleGetTun(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.tunStatus())
}

func (s *Server) handleSetTun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool    `json:"enabled"`
		Stack   *string `json:"stack"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.setTun(req.Enabled, req.Stack); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, s.tunStatus())
}

// handleTunUninstall: there is no helper service to remove — tearing
// TUN down to the sidecar is the whole operation.
func (s *Server) handleTunUninstall(w http.ResponseWriter, r *http.Request) {
	if st := s.tunStatus(); st["enabled"] == true {
		if err := s.setTun(false, nil); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.tunStatus())
}

// --- dashboard info / geo / runtime config ----------------------------------

// serverVersion is reported to the dashboard in /api/control/info.
const serverVersion = "1.1.0"

var controlFeatures = []string{"profiles", "logs-sse", "kernel-control", "kernel-version", "geo-assets", "geosite-search", "runtime-config", "tun", "config-sections", "config-overrides", "extend", "autoswitch"}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	kernel := map[string]any{"bundled": s.cfg.MihomoBin != "", "path": s.cfg.MihomoBin}
	if s.kernelVersion != "" {
		kernel["version"] = s.kernelVersion
	}
	features := controlFeatures
	if rootKernelSupported() {
		features = append(append([]string{}, controlFeatures...), "root-kernel")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hasAgent": true,
		"version":  serverVersion,
		"platform": map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH},
		"kernel":   kernel,
		"features": features,
	})
}

// --- root kernel mode (macOS + Linux user services) -----------------------
//
// When mxserver runs unprivileged — a per-user LaunchAgent on macOS,
// a `systemd --user` service on Linux — it cannot create a TUN
// device. Root kernel mode launches mihomo as root instead — but
// mxserver never holds the user's password and never gets a general
// sudo grant. The privilege is exactly one fixed-path helper
// (mxserver-kernel-helper.sh, installed root-owned) and exactly
// three pinned commands in /etc/sudoers.d/mxserver: `<helper>
// start`, `<helper> stop`, `<helper> status`, NOPASSWD, no
// wildcards, nothing else. The helper itself takes no
// caller-supplied path or argument beyond the verb and always runs
// the same binary with the same config. The Config page's how-to
// dialog collects the live paths, generates this exact
// specification from them, and shows the detection results.
const (
	rootKernelBin         = "/usr/local/bin/mihomo"
	rootKernelDataDir     = "/var/lib/mihomo-server/data"
	rootKernelSudoersPath = "/etc/sudoers.d/mxserver"
)

// rootKernelSupported: the helper + sudoers mechanism exists on
// macOS and Linux. (On a Linux system service mxserver already runs
// as root and the mode is simply unnecessary; it stays available so
// user-level installs behave the same on both platforms.)
func rootKernelSupported() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "linux"
}

// rootHelperPath is the ONE path the sudoers grant pins — the
// platform's standard home for privileged helpers.
func rootHelperPath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/PrivilegedHelperTools/mxserver-kernel-helper"
	}
	return "/usr/local/libexec/mxserver-kernel-helper"
}

func (s *Server) rootKernelSettingPath() string {
	return filepath.Join(s.cfg.DataDir, "kernel-root.txt")
}

// loadRootKernelMode restores a persisted root-mode choice at boot.
func (s *Server) loadRootKernelMode() {
	if !rootKernelSupported() {
		return
	}
	b, err := os.ReadFile(s.rootKernelSettingPath())
	if err != nil || strings.TrimSpace(string(b)) != "enabled" {
		return
	}
	s.kernel.SetHelper(rootHelperPath())
	log.Printf("root kernel mode: enabled (helper %s)", rootHelperPath())
}

func (s *Server) saveRootKernelMode(enabled bool) error {
	if !enabled {
		if err := os.Remove(s.rootKernelSettingPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(s.rootKernelSettingPath(), []byte("enabled\n"), 0o644)
}

// rootKernelRule is the entire sudoers specification: one line, the
// login user, the exact helper path, the exact three commands.
func (s *Server) rootKernelRule() string {
	name := "USER"
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	return name + " ALL=(root) NOPASSWD: " +
		rootHelperPath() + " start, " +
		rootHelperPath() + " stop, " +
		rootHelperPath() + " status"
}

// rootKernelPaths collects the live paths the how-to dialog shows:
// this mxserver executable, the currently selected kernel binary,
// the data dir, and the fixed helper location. Collected per request
// so the generated specification always matches the running install.
func (s *Server) rootKernelPaths() map[string]string {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	} else if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return map[string]string{
		"mxserver": exe,
		"mihomo":   s.kernel.Bin(),
		"dataDir":  s.cfg.DataDir,
		"helper":   rootHelperPath(),
	}
}

// rootKernelInstallCommands is the one-time manual install shown in
// the Config page dialog (`make install-server` performs the same
// steps). The helper source is the copy staged next to the running
// mxserver binary; the write of the sudoers file is a single
// `printf | sudo tee` line carrying the exact generated rule. The
// password is entered in Terminal for these sudo calls — never in
// the dashboard, never stored by mxserver.
func (s *Server) rootKernelInstallCommands() string {
	src := filepath.Join(filepath.Dir(s.rootKernelPaths()["mxserver"]), "mxserver-kernel-helper")
	install := "sudo install -o root -m 0555 " + src + " " + rootHelperPath()
	if runtime.GOOS == "linux" {
		// GNU install -D creates the libexec dir on the way.
		install = "sudo install -D -o root -m 0555 " + src + " " + rootHelperPath()
	}
	return strings.Join([]string{
		install,
		"printf '%s\\n' '" + s.rootKernelRule() + "' | sudo tee " + rootKernelSudoersPath + " >/dev/null",
		"sudo chmod 0440 " + rootKernelSudoersPath,
		"sudo visudo -cf " + rootKernelSudoersPath,
	}, "\n")
}

// rootHelperFileOK: the helper exists at the pinned path, is a
// regular executable file, and is owned by root (a user-writable or
// user-owned helper would void the whole grant).
func (s *Server) rootHelperFileOK() bool {
	fi, err := os.Stat(rootHelperPath())
	if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return false
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != 0 {
		return false
	}
	return true
}

// rootHelperGrantWorks proves the sudoers grant end to end:
// `sudo -n <helper> status` actually runs the helper without a
// password — status exits 0 (kernel running) or 3 (stopped); a
// missing or password-gated grant makes sudo itself exit 1 before
// the helper ever runs.
func (s *Server) rootHelperGrantWorks() bool {
	err := exec.Command("sudo", "-n", rootHelperPath(), "status").Run()
	if err == nil {
		return true
	}
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 3 {
		return true
	}
	return false
}

func (s *Server) rootHelperInstalled() bool {
	return s.rootHelperFileOK() && s.rootHelperGrantWorks()
}

// rootHelperPID returns the helper-launched kernel's pid, or 0.
func (s *Server) rootHelperPID() int {
	out, err := exec.Command("sudo", "-n", rootHelperPath(), "status").Output()
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return pid
}

func (s *Server) rootKernelStatus() map[string]any {
	supported := rootKernelSupported()
	running, _ := s.kernel.Status()
	st := map[string]any{
		"supported":   supported,
		"enabled":     s.kernel.HelperPath() != "",
		"installed":   false,
		"helperPath":  rootHelperPath(),
		"sudoersPath": rootKernelSudoersPath,
		"sudoers":     "",
		"commands":    "",
		"paths":       s.rootKernelPaths(),
		"detections":  map[string]bool{},
	}
	if supported {
		fileOK := s.rootHelperFileOK()
		grant := fileOK && s.rootHelperGrantWorks()
		st["installed"] = fileOK && grant
		st["sudoers"] = s.rootKernelRule()
		st["commands"] = s.rootKernelInstallCommands()
		st["detections"] = map[string]bool{
			// The running install matches the helper's fixed paths:
			// the system kernel binary and the standard data dir.
			"layout":       s.kernel.Bin() == rootKernelBin && s.cfg.DataDir == rootKernelDataDir,
			"helperFile":   fileOK,
			"grant":        grant,
			"enabled":      s.kernel.HelperPath() != "",
			"kernelRoot":   s.kernel.HelperPath() != "" && running,
			"helperKernel": s.rootHelperPID() > 0,
		}
	}
	return st
}

func (s *Server) handleGetRootKernel(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.rootKernelStatus())
}

func (s *Server) handleSetRootKernel(w http.ResponseWriter, r *http.Request) {
	if !rootKernelSupported() {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("root kernel mode is only available on macOS and Linux"))
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid body: %v", err))
		return
	}
	running, _ := s.kernel.Status()
	if req.Enabled {
		if s.kernel.HelperPath() != "" {
			writeJSON(w, http.StatusOK, s.rootKernelStatus())
			return
		}
		if !s.rootHelperInstalled() {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("root helper not installed — run the install commands from the sudoers specification once in Terminal (or re-run make install-server), then flip the switch again"))
			return
		}
		// Stop BEFORE switching the mode: Stop() dispatches on the
		// current mode, and the running kernel is a user-mode child.
		if running {
			if err := s.kernel.Stop(); err != nil {
				writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("stopping the current kernel: %v", err))
				return
			}
		}
		s.kernel.SetHelper(rootHelperPath())
		if err := s.saveRootKernelMode(true); err != nil {
			s.kernel.SetHelper("")
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if running {
			if err := s.kernel.Start(); err != nil {
				// Roll back to user mode rather than leaving the
				// kernel down under a mode that just failed.
				s.kernel.SetHelper("")
				s.saveRootKernelMode(false) //nolint:errcheck
				s.kernel.Start()            //nolint:errcheck
				writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("starting the kernel as root failed (rolled back to user mode): %v", err))
				return
			}
		}
		writeJSON(w, http.StatusOK, s.rootKernelStatus())
		return
	}
	// Disable: stop through the helper while it is still configured,
	// then switch back to running the kernel as our own child.
	if s.kernel.HelperPath() == "" {
		s.saveRootKernelMode(false) //nolint:errcheck
		writeJSON(w, http.StatusOK, s.rootKernelStatus())
		return
	}
	if running {
		if err := s.kernel.Stop(); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("stopping the root kernel: %v", err))
			return
		}
	}
	s.kernel.SetHelper("")
	if err := s.saveRootKernelMode(false); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if running {
		if err := s.kernel.Start(); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("root kernel mode is off, but restarting the kernel as user failed: %v", err))
			return
		}
	}
	writeJSON(w, http.StatusOK, s.rootKernelStatus())
}

// --- geosite search ---------------------------------------------------------

// The geosite database is a protobuf GeoSiteList: repeated entries,
// each entry a category/code name (the GEOSITE,<name> value) plus its
// domains. Domain types follow the v2ray format mihomo consumes:
// 0 keyword, 1 regex, 2 root domain (the value and its subdomains),
// 3 full (exact host). The Extend page's Geo dialog searches a typed
// domain against these entries and pages through all domains that
// share one matched name.
type geoSiteAttribute struct {
	Key       string `json:"key"`
	BoolValue *bool  `json:"boolValue,omitempty"`
	IntValue  *int64 `json:"intValue,omitempty"`
}

type geoSiteDomain struct {
	Type       int                `json:"type"`
	TypeName   string             `json:"typeName"`
	Value      string             `json:"value"`
	Attributes []geoSiteAttribute `json:"attributes,omitempty"`
	Match      string             `json:"match,omitempty"`
}

type geoSiteEntry struct {
	Name    string
	Domains []geoSiteDomain
}

type geoSiteDB struct {
	Entries []geoSiteEntry
	ByName  map[string]int
}

func geoTypeName(t int) string {
	switch t {
	case 0:
		return "keyword"
	case 1:
		return "regex"
	case 2:
		return "domain"
	case 3:
		return "full"
	default:
		return "unknown"
	}
}

func readProtoVarint(b []byte, i int) (uint64, int, error) {
	var v uint64
	var shift uint
	for {
		if i >= len(b) {
			return 0, i, fmt.Errorf("truncated varint")
		}
		c := b[i]
		i++
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v, i, nil
		}
		shift += 7
		if shift >= 64 {
			return 0, i, fmt.Errorf("varint too long")
		}
	}
}

// forEachProtoField walks one protobuf message, handing each field to
// fn as (number, wire type, varint value, length-delimited bytes).
func forEachProtoField(b []byte, fn func(num, wt int, uv uint64, data []byte) error) error {
	i := 0
	for i < len(b) {
		key, ni, err := readProtoVarint(b, i)
		if err != nil {
			return err
		}
		i = ni
		num, wt := int(key>>3), int(key&7)
		switch wt {
		case 0:
			uv, ni, err := readProtoVarint(b, i)
			if err != nil {
				return err
			}
			i = ni
			if err := fn(num, wt, uv, nil); err != nil {
				return err
			}
		case 2:
			ln, ni, err := readProtoVarint(b, i)
			if err != nil {
				return err
			}
			i = ni
			if ln > uint64(len(b)-i) {
				return fmt.Errorf("truncated length-delimited field")
			}
			data := b[i : i+int(ln)]
			i += int(ln)
			if err := fn(num, wt, 0, data); err != nil {
				return err
			}
		case 1:
			if len(b)-i < 8 {
				return fmt.Errorf("truncated fixed64 field")
			}
			data := b[i : i+8]
			i += 8
			if err := fn(num, wt, 0, data); err != nil {
				return err
			}
		case 5:
			if len(b)-i < 4 {
				return fmt.Errorf("truncated fixed32 field")
			}
			data := b[i : i+4]
			i += 4
			if err := fn(num, wt, 0, data); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported wire type %d", wt)
		}
	}
	return nil
}

func parseGeoSiteAttribute(b []byte) geoSiteAttribute {
	var attr geoSiteAttribute
	_ = forEachProtoField(b, func(num, wt int, uv uint64, data []byte) error {
		switch {
		case num == 1 && wt == 2:
			attr.Key = string(data)
		case num == 2 && wt == 0:
			v := uv != 0
			attr.BoolValue = &v
		case num == 3 && wt == 0:
			v := int64(uv)
			attr.IntValue = &v
		}
		return nil
	})
	return attr
}

func parseGeoSiteDomain(b []byte) geoSiteDomain {
	var d geoSiteDomain
	_ = forEachProtoField(b, func(num, wt int, uv uint64, data []byte) error {
		switch {
		case num == 1 && wt == 0:
			d.Type = int(uv)
		case num == 2 && wt == 2:
			d.Value = string(data)
		case num == 3 && wt == 2:
			d.Attributes = append(d.Attributes, parseGeoSiteAttribute(data))
		}
		return nil
	})
	d.TypeName = geoTypeName(d.Type)
	return d
}

func parseGeoSiteList(b []byte) (*geoSiteDB, error) {
	db := &geoSiteDB{ByName: map[string]int{}}
	err := forEachProtoField(b, func(num, wt int, uv uint64, data []byte) error {
		if num != 1 || wt != 2 {
			return nil
		}
		var entry geoSiteEntry
		_ = forEachProtoField(data, func(fn, fwt int, fuv uint64, fdata []byte) error {
			switch {
			case fn == 1 && fwt == 2:
				entry.Name = string(fdata)
			case fn == 2 && fwt == 2:
				entry.Domains = append(entry.Domains, parseGeoSiteDomain(fdata))
			}
			return nil
		})
		if entry.Name == "" {
			return nil
		}
		if entry.Domains == nil {
			entry.Domains = []geoSiteDomain{}
		}
		db.ByName[strings.ToUpper(entry.Name)] = len(db.Entries)
		db.Entries = append(db.Entries, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return db, nil
}

func (s *Server) loadGeoSiteDB() (*geoSiteDB, error) {
	path := filepath.Join(s.cfg.DataDir, "geosite.dat")
	if !fileExists(path) {
		s.ensureGeodata(false)
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("geosite.dat is not available: %v", err)
	}
	s.geoMu.Lock()
	defer s.geoMu.Unlock()
	if s.geoDB != nil && s.geoDBSize == st.Size() && s.geoDBMod.Equal(st.ModTime()) {
		return s.geoDB, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	db, err := parseGeoSiteList(b)
	if err != nil {
		return nil, fmt.Errorf("parsing geosite.dat: %v", err)
	}
	s.geoDB, s.geoDBMod, s.geoDBSize = db, st.ModTime(), st.Size()
	return db, nil
}

func normalizeDomainInput(raw string) string {
	host := strings.TrimSpace(strings.ToLower(raw))
	if host == "" {
		return ""
	}
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	if strings.Contains(host, "/") {
		host = strings.Split(host, "/")[0]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.Count(host, ":") == 1 {
		host = strings.Split(host, ":")[0]
	}
	host = strings.TrimPrefix(host, "*.")
	return strings.Trim(host, ". ")
}

// matchGeoDomain reports how a geosite domain entry matches the typed
// host. Lower priority is a stronger match. The final "contains"
// fallback lets a partially typed value (e.g. "gitee") still find the
// entries whose stored value contains it.
func matchGeoDomain(host string, d geoSiteDomain) (priority int, kind string, ok bool) {
	value := strings.ToLower(d.Value)
	switch d.Type {
	case 3: // full: exact host
		if host == value {
			return 0, "full", true
		}
	case 2: // root domain: the value itself or any subdomain
		if host == value || strings.HasSuffix(host, "."+value) {
			return 1, "domain", true
		}
	case 1: // regex
		if matched, err := regexp.MatchString(value, host); err == nil && matched {
			return 2, "regex", true
		}
	case 0: // keyword: substring of the host
		if strings.Contains(host, value) {
			return 3, "keyword", true
		}
	}
	// Partial-typing fallback only: the stored value contains the
	// typed text (e.g. "gitee" finds "gitee.com"). The reverse
	// direction is NOT a match — "google.com" containing the stored
	// "le.com" or "o" is coincidence, not containment.
	if len(host) >= 3 && len(value) > len(host) && strings.Contains(value, host) {
		return 4, "contains", true
	}
	return 0, "", false
}

type geoSearchMatch struct {
	Name    string          `json:"name"`
	Count   int             `json:"count"`
	Match   string          `json:"match"`
	Matched []geoSiteDomain `json:"matched"`
}

func (s *Server) handleGeoSiteSearch(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("domain")
	host := normalizeDomainInput(raw)
	if len(host) < 2 {
		writeJSON(w, http.StatusOK, map[string]any{"query": raw, "domain": host, "total": 0, "matches": []geoSearchMatch{}})
		return
	}
	db, err := s.loadGeoSiteDB()
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	type scored struct {
		match    geoSearchMatch
		priority int
		valueLen int
	}
	var found []scored
	for _, entry := range db.Entries {
		type hit struct {
			d        geoSiteDomain
			priority int
		}
		var hits []hit
		for _, d := range entry.Domains {
			priority, kind, ok := matchGeoDomain(host, d)
			if !ok {
				continue
			}
			m := d
			m.Match = kind
			hits = append(hits, hit{d: m, priority: priority})
		}
		if len(hits) == 0 {
			continue
		}
		// The entry's face is its BEST matches, not the first ones in
		// file order (GOOGLE's file starts with full subdomains, while
		// its decisive entry is the google.com root domain).
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].priority != hits[j].priority {
				return hits[i].priority < hits[j].priority
			}
			return len(hits[i].d.Value) < len(hits[j].d.Value)
		})
		best := hits[0]
		matched := make([]geoSiteDomain, 0, 3)
		for _, h := range hits {
			if len(matched) >= 3 {
				break
			}
			matched = append(matched, h.d)
		}
		found = append(found, scored{
			match:    geoSearchMatch{Name: entry.Name, Count: len(entry.Domains), Match: best.d.Match, Matched: matched},
			priority: best.priority,
			valueLen: len(best.d.Value),
		})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].priority != found[j].priority {
			return found[i].priority < found[j].priority
		}
		if found[i].valueLen != found[j].valueLen {
			return found[i].valueLen < found[j].valueLen
		}
		return found[i].match.Name < found[j].match.Name
	})
	if len(found) > 50 {
		found = found[:50]
	}
	matches := make([]geoSearchMatch, 0, len(found))
	for _, f := range found {
		matches = append(matches, f.match)
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": raw, "domain": host, "total": len(matches), "matches": matches})
}

type geoSiteNameMatch struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// handleGeoSiteNames answers the dialog's geoname field: every
// geosite name containing the typed text (case-insensitive), prefix
// matches first, then alphabetical, capped at 50 with the full
// match count reported.
func (s *Server) handleGeoSiteNames(w http.ResponseWriter, r *http.Request) {
	q := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("q")))
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"query": q, "total": 0, "names": []geoSiteNameMatch{}})
		return
	}
	db, err := s.loadGeoSiteDB()
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var names []geoSiteNameMatch
	for _, entry := range db.Entries {
		if strings.Contains(strings.ToUpper(entry.Name), q) {
			names = append(names, geoSiteNameMatch{Name: entry.Name, Count: len(entry.Domains)})
		}
	}
	sort.Slice(names, func(i, j int) bool {
		pi := strings.HasPrefix(strings.ToUpper(names[i].Name), q)
		pj := strings.HasPrefix(strings.ToUpper(names[j].Name), q)
		if pi != pj {
			return pi
		}
		return names[i].Name < names[j].Name
	})
	total := len(names)
	if len(names) > 50 {
		names = names[:50]
	}
	if names == nil {
		names = []geoSiteNameMatch{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "total": total, "names": names})
}

func (s *Server) handleGeoSiteDomains(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("missing geosite name"))
		return
	}
	db, err := s.loadGeoSiteDB()
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	idx, ok := db.ByName[strings.ToUpper(name)]
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("geosite name %q not found", name))
		return
	}
	entry := db.Entries[idx]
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
		domains = []geoSiteDomain{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": entry.Name, "total": total, "page": page, "pageSize": pageSize, "pages": pages, "domains": domains,
	})
}

func (s *Server) handleGeoUpdate(w http.ResponseWriter, r *http.Request) {
	s.ensureGeodata(true)
	s.geoMu.Lock()
	s.geoDB = nil
	s.geoMu.Unlock()
	files := []string{}
	for _, name := range geodataFiles {
		if fileExists(filepath.Join(s.cfg.DataDir, name)) {
			files = append(files, name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": len(files) > 0, "files": files})
}

func (s *Server) handleRuntimeConfig(w http.ResponseWriter, r *http.Request) {
	b, _ := os.ReadFile(filepath.Join(s.cfg.DataDir, "config.yaml"))
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Write(b) //nolint:errcheck
}

// --- config sections ----------------------------------------------------------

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
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid section key %q", key))
		return
	}
	// The effective value: the active profile's section with the
	// global config override merged over it — what the kernel
	// actually runs and what the Config page should show.
	var base any
	if name := s.activeName(); name != "" {
		if raw, err := os.ReadFile(s.profilePath(name)); err == nil {
			if doc, err := parseDoc(raw); err == nil {
				if node := mapGet(doc.Content[0], key); node != nil {
					node.Decode(&base) //nolint:errcheck
				}
			}
		}
	}
	ov, has := s.loadConfigOverrides()[key]
	if !has {
		writeJSON(w, http.StatusOK, base)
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
		writeJSON(w, http.StatusOK, merged)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

// jsonToYAML converts a decoded JSON value to a YAML node, keeping
// integral numbers as ints (JSON numbers arrive as float64; a port
// must render as 7890, not 7890.0). Map keys are sorted so the stored
// profile is deterministic.
func jsonToYAML(v any) (*yaml.Node, error) {
	switch t := v.(type) {
	case map[string]any:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child, err := jsonToYAML(t[k])
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, strNode(k), child)
		}
		return n, nil
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, e := range t {
			child, err := jsonToYAML(e)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, child)
		}
		return n, nil
	case string:
		return strNode(t), nil
	case bool:
		return boolNode(t), nil
	case int:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(t)}, nil
	case int64:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(t, 10)}, nil
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e15 {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(int64(t), 10)}, nil
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: strconv.FormatFloat(t, 'g', -1, 64)}, nil
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	default:
		return nil, fmt.Errorf("unsupported value type %T", v)
	}
}

func (s *Server) handleSetConfigSection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key     string          `json:"key"`
		Value   json.RawMessage `json:"value"`
		Restart *bool           `json:"restart"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !sectionKeyRe.MatchString(req.Key) {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid section key %q", req.Key))
		return
	}
	var value any
	if len(req.Value) > 0 {
		if err := json.Unmarshal(req.Value, &value); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	// Config-page settings are global: they go to the overrides
	// store and are applied over EVERY profile at render time, so
	// they survive profile switches, refreshes, reloads and kernel
	// restarts. The stored profiles are not modified.
	if err := s.setConfigOverride(req.Key, value); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	name := s.activeName()
	if name == "" {
		// Nothing to apply to yet — the value takes effect when the
		// first profile is activated. Still re-render so the running
		// bootstrap config carries the saved values across a kernel
		// reload.
		if err := s.renderActive(); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("value saved to the global overrides, but the running config could not be updated: %w", err))
			return
		}
		writeJSON(w, http.StatusOK, s.kernelState())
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
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("value saved to the global overrides, but the running config could not be updated: %w", err))
			return
		}
		writeJSON(w, http.StatusOK, s.kernelState())
		return
	}
	// Only a tun section genuinely needs a process restart (the
	// interface must be recreated); every other section hot-reloads
	// in place. A full restart here made plain config saves fail
	// with 422 whenever the kernel was slow to come back, even
	// though the value was already persisted to the profile.
	if err := s.activateRendered(name, req.Key == "tun", false); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusOK, s.kernelState())
}

// handleKernelLogs streams the kernel log file as Server-Sent Events in
// the dashboard's ControlLogEvent shape: one flat 'state' frame first,
// then a 'log' frame per line, following appends until the client goes
// away. The kernel's stdout/stderr both land in mihomo.log.
func (s *Server) handleKernelLogs(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("streaming unsupported"))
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

	logPath := s.kernel.logPath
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

// --- HTTP plumbing ----------------------------------------------------------

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only the control API is authenticated. The static UI is public;
		// it contains no secrets (the user types the backend secret into
		// the dashboard's own connect form).
		if !strings.HasPrefix(r.URL.Path, "/api/control/") || r.URL.Path == "/api/control/health" {
			next.ServeHTTP(w, r)
			return
		}
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		// EventSource cannot send an Authorization header, so the SSE
		// log stream also accepts the token as a query parameter.
		if got == "" && r.URL.Path == "/api/control/kernel/logs" {
			got = r.URL.Query().Get("token")
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.Token)) != 1 {
			writeErr(w, http.StatusUnauthorized, fmt.Errorf("bad or missing control token"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/control/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/control/status", s.handleStatus)
	mux.HandleFunc("GET /api/control/info", s.handleInfo)
	mux.HandleFunc("GET /api/control/profiles", s.handleListProfiles)
	mux.HandleFunc("POST /api/control/profiles", s.handleCreateProfile)
	mux.HandleFunc("GET /api/control/profiles/{name}", s.handleGetProfile)
	mux.HandleFunc("PUT /api/control/profiles/{name}", s.handlePutProfile)
	mux.HandleFunc("DELETE /api/control/profiles/{name}", s.handleDeleteProfile)
	mux.HandleFunc("POST /api/control/profiles/import-url", s.handleImportURL)
	mux.HandleFunc("POST /api/control/profiles/import", s.handleImportUI)
	mux.HandleFunc("POST /api/control/profiles/{name}/activate", s.handleActivate)
	mux.HandleFunc("POST /api/control/profiles/{name}/duplicate", s.handleDuplicateProfile)
	mux.HandleFunc("POST /api/control/profiles/{name}/refresh", s.handleRefresh)
	mux.HandleFunc("POST /api/control/profiles/{name}/refresh-and-activate", s.handleRefreshAndActivate)
	mux.HandleFunc("POST /api/control/profiles/{name}/validate", s.handleValidate)
	mux.HandleFunc("GET /api/control/profiles/{name}/rules", s.handleGetRules)
	mux.HandleFunc("PUT /api/control/profiles/{name}/rules", s.handlePutRules)
	mux.HandleFunc("POST /api/control/profiles/{name}/rules", s.handleAppendRules)
	mux.HandleFunc("GET /api/control/kernel/status", s.handleKernelStatus)
	mux.HandleFunc("POST /api/control/kernel/start", s.handleKernel("start"))
	mux.HandleFunc("POST /api/control/kernel/stop", s.handleKernel("stop"))
	mux.HandleFunc("POST /api/control/kernel/restart", s.handleKernel("restart"))
	mux.HandleFunc("POST /api/control/kernel/rollback", s.handleKernelRollback)
	mux.HandleFunc("POST /api/control/kernel/recover", s.handleKernelRecover)
	mux.HandleFunc("GET /api/control/kernel/versions", s.handleKernelVersions)
	mux.HandleFunc("POST /api/control/kernel/switch", s.handleKernelSwitch)
	mux.HandleFunc("GET /api/control/kernel/root-helper", s.handleGetRootKernel)
	mux.HandleFunc("POST /api/control/kernel/root-helper", s.handleSetRootKernel)
	mux.HandleFunc("GET /api/control/kernel/logs", s.handleKernelLogs)
	mux.HandleFunc("POST /api/control/geo/update", s.handleGeoUpdate)
	mux.HandleFunc("GET /api/control/geosite/search", s.handleGeoSiteSearch)
	mux.HandleFunc("GET /api/control/geosite/names", s.handleGeoSiteNames)
	mux.HandleFunc("GET /api/control/geosite/domains", s.handleGeoSiteDomains)
	mux.HandleFunc("GET /api/control/config/runtime", s.handleRuntimeConfig)
	mux.HandleFunc("GET /api/control/config/section", s.handleGetConfigSection)
	mux.HandleFunc("PUT /api/control/config/section", s.handleSetConfigSection)
	mux.HandleFunc("GET /api/control/tun", s.handleGetTun)
	mux.HandleFunc("POST /api/control/tun", s.handleSetTun)
	mux.HandleFunc("POST /api/control/tun/uninstall", s.handleTunUninstall)
	mux.HandleFunc("GET /api/control/extend", s.handleGetExtend)
	mux.HandleFunc("PUT /api/control/extend", s.handleSetExtend)
	mux.HandleFunc("GET /api/control/autoswitch", s.handleGetAutoSwitch)
	mux.HandleFunc("PUT /api/control/autoswitch", s.handleSetAutoSwitch)

	// config.js is how the dashboard learns the control token: serving
	// it dynamically (instead of the static placeholder in the UI
	// bundle) unlocks the management UI automatically for anyone who
	// can load the dashboard — the all-in-one deployment model the UI
	// was built for. The token still gates the API itself.
	mux.HandleFunc("GET /config.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "window.__METACUBEXD_CONFIG__ = {\"defaultBackendURL\":\"\",\"githubToken\":\"\",\"controlToken\":%q};\n", s.cfg.Token)
	})

	// Static MetaCubeXD UI with SPA fallback.
	fileServer := http.FileServer(http.Dir(s.cfg.UIDir))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if _, err := os.Stat(filepath.Join(s.cfg.UIDir, filepath.Clean(r.URL.Path))); err == nil {
			fileServer.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(s.cfg.UIDir, "index.html"))
	}))
	return mux
}

// resolveUIDir returns the configured UI dir if it holds an index.html,
// otherwise the ui/ directory next to the executable (so the binary can
// be run from any working directory), otherwise the configured dir.
func resolveUIDir(dir string) string {
	if fileExists(filepath.Join(dir, "index.html")) {
		abs, _ := filepath.Abs(dir)
		return abs
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if alt := filepath.Join(filepath.Dir(exe), "ui"); fileExists(filepath.Join(alt, "index.html")) {
			return alt
		}
	}
	abs, _ := filepath.Abs(dir)
	return abs
}

func findMihomo(explicit, dataDir string) string {
	candidates := []string{explicit, filepath.Join(dataDir, "mihomo"), "./mihomo"}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			abs, _ := filepath.Abs(c)
			return abs
		}
	}
	if p, err := exec.LookPath("mihomo"); err == nil {
		return p
	}
	return explicit
}

func main() {
	var cfg Config
	flag.StringVar(&cfg.Addr, "addr", envOr("MX_ADDR", ":8080"), "listen address for UI + control API")
	flag.StringVar(&cfg.DataDir, "data", envOr("MX_DATA", "./data"), "mihomo data dir (active config, logs, caches)")
	flag.StringVar(&cfg.ProfilesDir, "profiles", envOr("MX_PROFILES", "./profiles"), "profile store dir")
	flag.StringVar(&cfg.UIDir, "ui", envOr("MX_UI", "./ui"), "MetaCubeXD static UI dir")
	flag.StringVar(&cfg.MihomoBin, "mihomo", envOr("MIHOMO_BIN", ""), "path to the mihomo binary")
	flag.StringVar(&cfg.APIAddr, "api-addr", envOr("CLASH_API_ADDR", "0.0.0.0:9090"), "external-controller for the active config")
	flag.BoolVar(&cfg.Validate, "validate", true, "run `mihomo -t` before activating a config")
	flag.BoolVar(&cfg.Autostart, "autostart", true, "start the kernel on boot (with the bootstrap config when no profile is active)")
	flag.Parse()

	cfg.Token = os.Getenv("CONTROL_TOKEN")
	if cfg.Token == "" {
		cfg.Token = genToken()
		log.Printf("CONTROL_TOKEN not set; generated for this run: %s", cfg.Token)
	}
	cfg.Secret = os.Getenv("CLASH_SECRET")
	if cfg.Secret == "" {
		cfg.Secret = genToken()
		log.Printf("CLASH_SECRET not set; generated for this run: %s", cfg.Secret)
	}

	for _, d := range []string{cfg.DataDir, cfg.ProfilesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			log.Fatalf("mkdir %s: %v", d, err)
		}
	}
	cfg.UIDir = resolveUIDir(cfg.UIDir)
	if fileExists(filepath.Join(cfg.UIDir, "index.html")) {
		log.Printf("UI dir: %s", cfg.UIDir)
	} else {
		log.Printf("WARNING: no UI found at %s; the dashboard will 404 — run fetch-assets.sh, `make ui`, or pass -ui", cfg.UIDir)
	}

	cfg.MihomoBin = findMihomo(cfg.MihomoBin, cfg.DataDir)
	if cfg.MihomoBin == "" || !fileExists(cfg.MihomoBin) {
		log.Printf("WARNING: mihomo binary not found; kernel control disabled until -mihomo points at one")
		cfg.MihomoBin = ""
		cfg.Validate = false
	} else {
		log.Printf("mihomo binary: %s", cfg.MihomoBin)
	}

	srv := &Server{
		cfg: cfg,
		kernel: &Kernel{
			bin:     cfg.MihomoBin,
			dataDir: cfg.DataDir,
			cfgPath: filepath.Join(cfg.DataDir, "config.yaml"),
			logPath: filepath.Join(cfg.DataDir, "mihomo.log"),
			apiAddr: cfg.APIAddr,
			secret:  cfg.Secret,
		},
	}
	if cfg.MihomoBin != "" {
		srv.kernelVersion = detectKernelVersion(cfg.MihomoBin)
	}
	srv.bundledBin = cfg.MihomoBin
	srv.bundledVersion = srv.kernelVersion
	// Honor a kernel version chosen earlier through the dashboard:
	// the managed binary under <data>/kernels wins over the bundled
	// one until the user switches back.
	if b, err := os.ReadFile(srv.kernelChoicePath()); err == nil {
		if v := strings.TrimSpace(string(b)); stableVersionRe.MatchString(v) && v != srv.bundledVersion {
			if p := srv.managedKernelPath(v); fileExists(p) {
				srv.applyKernelBin(p, v)
				log.Printf("kernel: using managed %s (%s)", v, p)
			}
		}
	}

	srv.loadRootKernelMode()
	srv.reclaimOrphan()
	srv.renderActive()
	if cfg.Autostart && cfg.MihomoBin != "" && fileExists(srv.kernel.cfgPath) {
		if err := srv.kernel.Start(); err != nil {
			log.Printf("autostart: %v", err)
		}
	}

	httpSrv := &http.Server{
		Addr:    cfg.Addr,
		Handler: srv.auth(srv.routes()),
	}
	go func() {
		log.Printf("mxserver listening on %s (UI + /api/control)", cfg.Addr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Printf("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpSrv.Shutdown(ctx) //nolint:errcheck
	srv.kernel.Stop()     //nolint:errcheck
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
