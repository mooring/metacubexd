package server

import (
	"fmt"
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
// with: explicit paths into the per-user install root, so the
// LocalSystem service uses the same ui/data/profiles the installer
// placed in %AppData%\mxserver (and inherits the rights TUN needs).
func serviceArgs(baseDir string) []string {
	return []string{
		"-addr", ":8081",
		"-data", filepath.Join(baseDir, "data"),
		"-profiles", filepath.Join(baseDir, "profiles"),
		"-ui", filepath.Join(baseDir, "ui"),
		"-mihomo", filepath.Join(baseDir, "mihomo.exe"),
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

// loadEnvFile loads mxserver.env into the process environment
// (without overriding variables already set) so the service and
// interactive runs share tokens/address. Search order: $MX_ENV_FILE,
// next to the executable, then the Windows per-user install root.
func loadEnvFile() {
	candidates := []string{os.Getenv("MX_ENV_FILE")}
	if dir := exeDir(); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "mxserver.env"))
	}
	if cfgDir, err := os.UserConfigDir(); err == nil {
		if base := defaultBaseDir(runtime.GOOS, cfgDir); base != "" {
			candidates = append(candidates, filepath.Join(base, "mxserver.env"))
		}
	}
	for _, path := range candidates {
		if path == "" {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for k, v := range parseEnvFile(string(b)) {
			if _, set := os.LookupEnv(k); !set {
				os.Setenv(k, v) //nolint:errcheck
			}
		}
		return
	}
}
