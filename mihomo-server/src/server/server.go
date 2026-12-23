package server

import (
	"context"
	"crypto/subtle"
	"flag"
	"fmt"
	"log"
	"mxserver/src/geosite"
	"mxserver/src/kernel"
	"mxserver/src/kernelver"
	"mxserver/src/profiles"
	"mxserver/src/render"
	"mxserver/src/rootkernel"
	"mxserver/src/util"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Config struct {
	Addr        string // UI + control API listen address
	DataDir     string // mihomo home: active config, logs, caches
	ProfilesDir string
	UIDir       string
	MihomoBin   string
	APIAddr     string // external-controller written into the active config
	Token       string // control API bearer token
	Secret      string // mihomo API secret injected at activation
	EnvFile     string // mxserver.env path actually loaded ("" if none found)
	Validate    bool   // run `mihomo -t` before swapping the active config
	Autostart   bool   // start the kernel on boot if a config exists
}

type Server struct {
	cfg           Config
	kernel        *kernel.Kernel
	kernelVersion string

	// Module stores and services, wired in Main.
	profiles *profiles.Store
	kv       *kernelver.Source
	geo      *geosite.Store
	rk       *rootkernel.Service

	// Kernel version management: the binary the server was started
	// with (bundled) versus managed downloads under <data>/kernels.
	bundledBin     string
	bundledVersion string
	switchMu       sync.Mutex

	// Kernel auto-update runtime status (persisted toggle lives in
	// data/kernel-autoupdate.json; see kernelswitch.go).
	autoMu         sync.Mutex
	autoLatest     string
	autoLastCheck  time.Time
	autoLastResult string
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
	startedAt, lastExit, lastErr := s.kernel.Details()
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

// serverVersion is reported to the dashboard in /api/control/info.
const serverVersion = "1.1.0"

var controlFeatures = []string{"profiles", "logs-sse", "kernel-control", "kernel-version", "kernel-proxy", "geo-assets", "geosite-search", "runtime-config", "tun", "config-sections", "config-overrides", "extend", "profile-extend", "autoswitch", "ui-update"}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	kernel := map[string]any{"bundled": s.cfg.MihomoBin != "", "path": s.cfg.MihomoBin}
	if s.kernelVersion != "" {
		kernel["version"] = s.kernelVersion
	}
	features := controlFeatures
	if rootkernel.Supported() {
		features = append(append([]string{}, controlFeatures...), "root-kernel")
	}
	util.WriteJSON(w, http.StatusOK, map[string]any{
		"hasAgent": true,
		"version":  serverVersion,
		"platform": map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH},
		"kernel":   kernel,
		"features": features,
	})
}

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
			util.WriteErr(w, http.StatusUnauthorized, fmt.Errorf("bad or missing control token"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/control/health", func(w http.ResponseWriter, r *http.Request) {
		util.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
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
	mux.HandleFunc("POST /api/control/kernel/auto-update", s.handleKernelAutoUpdate)
	mux.HandleFunc("GET /api/control/kernel/root-helper", s.handleGetRootKernel)
	mux.HandleFunc("POST /api/control/kernel/root-helper", s.handleSetRootKernel)
	mux.HandleFunc("GET /api/control/kernel/logs", s.handleKernelLogs)
	mux.HandleFunc("POST /api/control/geo/update", s.handleGeoUpdate)
	mux.HandleFunc("GET /api/control/ui/update-check", s.handleUIUpdateCheck)
	mux.HandleFunc("POST /api/control/ui/update", s.handleUIUpdate)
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
	mux.HandleFunc("GET /api/control/profiles/{name}/extend", s.handleGetProfileExtend)
	mux.HandleFunc("PUT /api/control/profiles/{name}/extend", s.handleSetProfileExtend)
	mux.HandleFunc("GET /api/control/autoswitch", s.handleGetAutoSwitch)
	mux.HandleFunc("PUT /api/control/autoswitch", s.handleSetAutoSwitch)

	// Same-origin kernel API proxy: the kernel binds loopback by
	// default, so browsers on other machines reach it through here
	// (HTTP + WebSocket) instead of a directly exposed 9090. Not
	// control-token authenticated — the kernel secret gates it,
	// exactly as on a direct connection.
	mux.Handle(kernelProxyPath+"/", s.kernelProxyHandler())

	// config.js tells the dashboard where the same-origin kernel
	// proxy is. It must NEVER carry the control token: serving it
	// unauthenticated handed full control (profiles, root kernel,
	// TUN) to anyone who could reach this port. The user types the
	// token once at the dashboard login; it stays in localStorage.
	mux.HandleFunc("GET /config.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "window.__METACUBEXD_CONFIG__ = {\"defaultBackendURL\":%q,\"githubToken\":\"\",\"controlToken\":\"\"};\n", defaultBackendURL(r))
	})

	// Static MetaCubeXD UI with SPA fallback. index.html and the
	// service worker must never be cached heuristically: after a UI
	// update the browser would keep running the old bundle (old
	// endpoint logic included) from cache/precache indefinitely.
	// Hashed _nuxt assets are immutable and may cache forever.
	fileServer := http.FileServer(http.Dir(s.cfg.UIDir))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/_nuxt/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case r.URL.Path == "/" || strings.HasSuffix(r.URL.Path, ".html") ||
			r.URL.Path == "/sw.js" || r.URL.Path == "/manifest.webmanifest":
			w.Header().Set("Cache-Control", "no-cache")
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
	if util.FileExists(filepath.Join(dir, "index.html")) {
		abs, _ := filepath.Abs(dir)
		return abs
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if alt := filepath.Join(filepath.Dir(exe), "ui"); util.FileExists(filepath.Join(alt, "index.html")) {
			return alt
		}
	}
	abs, _ := filepath.Abs(dir)
	return abs
}

func findMihomo(explicit, dataDir string) string {
	for _, c := range mihomoCandidates(explicit, dataDir, exeDir(), runtime.GOOS) {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			abs, _ := filepath.Abs(c)
			return abs
		}
	}
	name := "mihomo"
	if runtime.GOOS == "windows" {
		name = "mihomo.exe"
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return explicit
}

// Main is the entry point. Subcommands:
//
//	mxserver service install|uninstall|start|stop|status   (Windows)
//	mxserver init-env [path]   write mxserver.env once (random tokens)
//
// With no subcommand it serves in the foreground — or as a Windows
// service when the SCM launched it.
func Main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "service":
			os.Exit(handleServiceCommand(os.Args[2:]))
		case "init-env":
			os.Exit(handleInitEnv(os.Args[2:]))
		}
	}
	if isWindowsService() {
		runService()
		return
	}
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		close(stop)
	}()
	run(stop)
}

// handleInitEnv writes mxserver.env with fresh random tokens if it
// does not exist yet (installer step; existing tokens are kept).
func handleInitEnv(args []string) int {
	path := ""
	if len(args) > 0 {
		path = args[0]
	}
	if path == "" {
		if cfgDir, err := os.UserConfigDir(); err == nil {
			if base := defaultBaseDir(runtime.GOOS, cfgDir); base != "" {
				path = filepath.Join(base, "mxserver.env")
			}
		}
	}
	if path == "" {
		path = filepath.Join(exeDir(), "mxserver.env")
	}
	if util.FileExists(path) {
		fmt.Printf("mxserver.env already exists, keeping it: %s\n", path)
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "init-env: %v\n", err)
		return 1
	}
	if err := os.WriteFile(path, []byte(initEnvContent(":8081")), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "init-env: %v\n", err)
		return 1
	}
	fmt.Printf("wrote %s\n", path)
	return 0
}

// run serves until stop closes (console signal or SCM stop).
func run(stop <-chan struct{}) {
	envFile := loadEnvFile(envFlagValue(os.Args[1:]))
	if envFile != "" {
		log.Printf("env file: %s", envFile)
	} else {
		log.Printf("WARNING: no mxserver.env found; tokens will be generated for this run and will not match any env file")
	}
	userConfigDir, _ := os.UserConfigDir()
	defData, defProfiles, defUI := defaultDirs(runtime.GOOS, userConfigDir)
	var cfg Config
	flag.StringVar(&cfg.Addr, "addr", util.EnvOr("MX_ADDR", ":8080"), "listen address for UI + control API")
	flag.StringVar(&cfg.DataDir, "data", util.EnvOr("MX_DATA", defData), "mihomo data dir (active config, logs, caches)")
	flag.StringVar(&cfg.ProfilesDir, "profiles", util.EnvOr("MX_PROFILES", defProfiles), "profile store dir")
	flag.StringVar(&cfg.UIDir, "ui", util.EnvOr("MX_UI", defUI), "MetaCubeXD static UI dir")
	flag.StringVar(&cfg.MihomoBin, "mihomo", util.EnvOr("MIHOMO_BIN", ""), "path to the mihomo binary")
	flag.StringVar(&cfg.APIAddr, "api-addr", util.EnvOr("CLASH_API_ADDR", "127.0.0.1:9090"), "external-controller for the active config")
	flag.BoolVar(&cfg.Validate, "validate", true, "run `mihomo -t` before activating a config")
	flag.BoolVar(&cfg.Autostart, "autostart", true, "start the kernel on boot (with the bootstrap config when no profile is active)")
	flag.StringVar(&cfg.EnvFile, "env", envFile, "mxserver.env path (loaded before flag defaults; re-read on kernel restart)")
	flag.Parse()

	cfg.Token = os.Getenv("CONTROL_TOKEN")
	if cfg.Token == "" {
		cfg.Token = util.GenToken()
		log.Printf("CONTROL_TOKEN not set; generated for this run: %s", cfg.Token)
	}
	cfg.Secret = os.Getenv("CLASH_SECRET")
	if cfg.Secret == "" {
		cfg.Secret = util.GenToken()
		log.Printf("CLASH_SECRET not set; generated for this run: %s", cfg.Secret)
	}

	for _, d := range []string{cfg.DataDir, cfg.ProfilesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			log.Fatalf("mkdir %s: %v", d, err)
		}
	}
	cfg.UIDir = resolveUIDir(cfg.UIDir)
	if util.FileExists(filepath.Join(cfg.UIDir, "index.html")) {
		log.Printf("UI dir: %s", cfg.UIDir)
	} else {
		log.Printf("WARNING: no UI found at %s; the dashboard will 404 — run fetch-assets.sh, `make ui`, or pass -ui", cfg.UIDir)
	}

	cfg.MihomoBin = findMihomo(cfg.MihomoBin, cfg.DataDir)
	if cfg.MihomoBin == "" || !util.FileExists(cfg.MihomoBin) {
		log.Printf("WARNING: mihomo binary not found; kernel control disabled until -mihomo points at one")
		cfg.MihomoBin = ""
		cfg.Validate = false
	} else {
		log.Printf("mihomo binary: %s", cfg.MihomoBin)
	}

	kern := kernel.New(cfg.MihomoBin, cfg.DataDir,
		filepath.Join(cfg.DataDir, "config.yaml"),
		filepath.Join(cfg.DataDir, "mihomo.log"),
		cfg.APIAddr, cfg.Secret)
	srv := &Server{
		cfg:      cfg,
		kernel:   kern,
		profiles: &profiles.Store{ProfilesDir: cfg.ProfilesDir, DataDir: cfg.DataDir},
		kv:       &kernelver.Source{},
		geo: &geosite.Store{DataDir: cfg.DataDir, Ensure: func() {
			render.EnsureGeodata(cfg.DataDir, false)
		}},
		rk: &rootkernel.Service{DataDir: cfg.DataDir, Kernel: kern},
	}
	if cfg.MihomoBin != "" {
		srv.kernelVersion = kernelver.DetectVersion(cfg.MihomoBin)
	}
	srv.bundledBin = cfg.MihomoBin
	srv.bundledVersion = srv.kernelVersion
	// Honor a kernel version chosen earlier through the dashboard:
	// the managed binary under <data>/kernels wins over the bundled
	// one until the user switches back.
	if b, err := os.ReadFile(kernelver.ChoicePath(cfg.DataDir)); err == nil {
		if v := strings.TrimSpace(string(b)); kernelver.StableVersionRe.MatchString(v) && v != srv.bundledVersion {
			if p := kernelver.ManagedPath(cfg.DataDir, v); util.FileExists(p) {
				if got := kernelver.DetectVersion(p); got == v {
					srv.applyKernelBin(p, v)
					log.Printf("kernel: using managed %s (%s)", v, p)
				} else {
					log.Printf("kernel: managed %s reports %q — ignoring it, using bundled %s", v, got, srv.bundledVersion)
				}
			}
		}
	}

	srv.rk.LoadMode()
	// Root mode always runs RootBin; a managed-kernel choice recorded
	// before root mode was enabled must not point the supervisor at a
	// binary the helper will refuse.
	if srv.kernel.HelperPath() != "" && srv.kernel.Bin() != kernel.RootBin {
		log.Printf("kernel: root mode on, ignoring managed choice %s in favour of %s", srv.kernelVersion, kernel.RootBin)
		srv.applyKernelBin(kernel.RootBin, kernelver.DetectVersion(kernel.RootBin))
		srv.bundledVersion = srv.kernelVersion
	}
	srv.repairDefaultKernel()
	srv.reclaimOrphan()
	srv.renderActive()
	if cfg.Autostart && cfg.MihomoBin != "" && util.FileExists(srv.kernel.ConfigPath()) {
		if err := srv.kernel.Start(); err != nil {
			log.Printf("autostart: %v", err)
			// A managed kernel that cannot start must not leave the
			// service proxy-less: fall back to the bundled kernel,
			// clear the persisted choice, and retry once.
			if srv.kernelVersion != srv.bundledVersion && srv.bundledBin != "" {
				log.Printf("autostart: falling back to bundled kernel %s", srv.bundledVersion)
				srv.applyKernelBin(srv.bundledBin, srv.bundledVersion)
				os.Remove(kernelver.ChoicePath(cfg.DataDir)) //nolint:errcheck
				if err := srv.kernel.Start(); err != nil {
					log.Printf("autostart: bundled kernel also failed: %v", err)
				}
			}
		}
	}
	srv.startKernelAutoUpdate()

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

	<-stop
	log.Printf("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpSrv.Shutdown(ctx) //nolint:errcheck
	srv.kernel.Stop()     //nolint:errcheck
}
