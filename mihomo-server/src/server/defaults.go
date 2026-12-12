package server

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"mxserver/src/util"
)

// parseEnvFile parses KEY=VALUE lines (the mxserver.env format the
// installers write): comments and blank lines are skipped, an
// optional `export ` prefix and matching single/double quotes around
// the value are stripped.
func parseEnvFile(content string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if key != "" {
			out[key] = value
		}
	}
	return out
}

// defaultBaseDir is the per-user install root on Windows:
// %AppData%\mxserver (os.UserConfigDir returns %AppData% there).
// Other platforms return "" and keep the historical relative
// ./data, ./profiles, ./ui defaults (their installers pass explicit
// paths through the env file / service unit).
func defaultBaseDir(goos, userConfigDir string) string {
	if goos != "windows" || userConfigDir == "" {
		return ""
	}
	return filepath.Join(userConfigDir, "mxserver")
}

// defaultDirs returns the default data/profiles/ui directories:
// under %AppData%\mxserver on Windows, relative elsewhere.
func defaultDirs(goos, userConfigDir string) (data, profiles, ui string) {
	if base := defaultBaseDir(goos, userConfigDir); base != "" {
		return filepath.Join(base, "data"),
			filepath.Join(base, "profiles"),
			filepath.Join(base, "ui")
	}
	return "./data", "./profiles", "./ui"
}

// mihomoCandidates lists where findMihomo looks for the kernel
// binary, best first: the explicit flag/env value, next to the
// mxserver executable (the Windows installer layout), in the data
// dir, and ./mihomo relative to the working directory.
func mihomoCandidates(explicit, dataDir, exeDir, goos string) []string {
	name := "mihomo"
	if goos == "windows" {
		name = "mihomo.exe"
	}
	candidates := []string{explicit}
	if exeDir != "" {
		candidates = append(candidates, filepath.Join(exeDir, name))
	}
	candidates = append(candidates,
		filepath.Join(dataDir, name),
		filepath.Join(".", name))
	return candidates
}

// serviceArgs is the argument list the Windows service is registered
// with. State (data/profiles/mxserver.env) lives in the per-user
// root %AppData%\mxserver; ui/mihomo.exe live next to mxserver.exe.
// They coincide on a default install, but a custom install dir
// (e.g. C:\programs\mxserver) splits them — pointing every path at
// one root then misses the env file (LocalSystem service, secret
// never syncs) or the UI/kernel. Explicit paths for both roots.
func serviceArgs(exeDir, baseDir string) []string {
	return []string{
		"-addr", ":8081",
		"-data", filepath.Join(baseDir, "data"),
		"-profiles", filepath.Join(baseDir, "profiles"),
		"-ui", filepath.Join(exeDir, "ui"),
		"-mihomo", filepath.Join(exeDir, "mihomo.exe"),
		// Explicit env path: as LocalSystem, per-user resolution
		// differs from the installing user; a missed env file
		// silently becomes a per-run generated secret.
		"-env", filepath.Join(baseDir, "mxserver.env"),
	}
}

// initEnvContent renders a fresh mxserver.env: listen address plus
// random control/clash tokens. Written once by the installer (or
// `mxserver init-env`), never overwritten afterwards, so tokens
// survive upgrades — same contract as the Linux/macOS installers.
func initEnvContent(addr string) string {
	return fmt.Sprintf("# mxserver environment — generated once, keep private.\n"+
		"MX_ADDR=%s\nCONTROL_TOKEN=%s\nCLASH_SECRET=%s\n",
		addr, util.GenToken(), util.GenToken())
}

// exeDir returns the directory holding the mxserver executable.
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe)
}

// envFileCandidates lists mxserver.env locations best-first: the
// explicit -env/MX_ENV_FILE path, next to the executable, then the
// Windows per-user install root.
func envFileCandidates(explicit, exeDirectory, userConfigDir string, dataDirs ...string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	add(explicit)
	if exeDirectory != "" {
		add(filepath.Join(exeDirectory, "mxserver.env"))
	}
	if base := defaultBaseDir(runtime.GOOS, userConfigDir); base != "" {
		add(filepath.Join(base, "mxserver.env"))
	}
	// Split install layout: exe elsewhere, data/profiles/env under
	// %AppData%\mxserver, service as LocalSystem — the parent of
	// the -data dir is where mxserver.env lives.
	for _, d := range dataDirs {
		if d != "" {
			add(filepath.Join(filepath.Dir(d), "mxserver.env"))
		}
	}
	return out
}

// envFlagValue pre-scans args for -env (the env file must load
// before flag defaults are computed, so flag.Parse is too late).
func envFlagValue(args []string) string {
	if v := flagValue(args, "env"); v != "" {
		return v
	}
	return os.Getenv("MX_ENV_FILE")
}

// flagValue pre-scans args for -name value / -name=value.
func flagValue(args []string, name string) string {
	for i, a := range args {
		if a == "-"+name || a == "--"+name {
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		}
		if v, ok := strings.CutPrefix(a, "-"+name+"="); ok {
			return v
		}
		if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			return v
		}
	}
	return ""
}

// loadEnvFile loads mxserver.env into the process environment so
// the service and interactive runs share tokens/address. File
// values WIN over inherited environment: a stale CLASH_SECRET in
// the Windows machine/user environment (inherited by the
// LocalSystem service) otherwise shadows the env file forever and
// restarts keep using the old secret. Returns the path loaded, or
// "" when no candidate exists.
func loadEnvFile(explicit string) string {
	userConfigDir, _ := os.UserConfigDir()
	for _, path := range envFileCandidates(explicit, exeDir(), userConfigDir, flagValue(os.Args[1:], "data")) {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for k, v := range parseEnvFile(string(b)) {
			os.Setenv(k, v) //nolint:errcheck
		}
		return path
	}
	return ""
}

// refreshEnvSecrets re-reads the env file and applies CLASH_SECRET /
// CONTROL_TOKEN changes, so editing mxserver.env then restarting the
// core (not the whole service) takes effect. Returns true when a
// value changed. Values are never logged.
func (s *Server) refreshEnvSecrets() bool {
	if s.cfg.EnvFile == "" {
		return false
	}
	b, err := os.ReadFile(s.cfg.EnvFile)
	if err != nil {
		return false
	}
	env := parseEnvFile(string(b))
	changed := false
	if v := env["CLASH_SECRET"]; v != "" && v != s.cfg.Secret {
		s.cfg.Secret = v
		if s.kernel != nil {
			s.kernel.SetSecret(v)
		}
		changed = true
	}
	if v := env["CONTROL_TOKEN"]; v != "" && v != s.cfg.Token {
		s.cfg.Token = v
		changed = true
	}
	if changed {
		log.Printf("env file re-read: secret/token updated from %s", s.cfg.EnvFile)
	}
	return changed
}
