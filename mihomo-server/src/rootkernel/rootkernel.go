package rootkernel

import (
	"log"
	"mxserver/src/kernel"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// --- root kernel mode (macOS + Linux user services) -----------------------
//
// When mxserver runs unprivileged — a per-user LaunchAgent on macOS,
// a `systemd --user` service on Linux — it cannot create a TUN
// device. Root kernel mode launches mihomo as root instead — but
// mxserver never holds the user's password and never gets a general
// sudo grant. The privilege is exactly one fixed-path helper
// (mxserver-kernel-helper.sh, installed root-owned) and exactly
// pinned commands in /etc/sudoers.d/mxserver: `<helper> start`,
// `stop`, `status`, `install-kernel v*`, `rollback-kernel`,
// NOPASSWD, nothing else. The helper takes no caller-supplied path;
// its only input beyond the verb is a version string it validates
// against ^v[0-9]+\.[0-9]+\.[0-9]+$ before downloading that exact
// official mihomo release into the fixed kernel path (backing the
// old one up for rollback-kernel). It always runs the same binary
// path with the same config. The Config page's how-to
// dialog collects the live paths, generates this exact
// specification from them, and shows the detection results.

// Service carries the root-kernel state for one server: the data
// dir (the mode file lives there) and the kernel supervisor whose
// helper path the mode controls.
type Service struct {
	DataDir string
	Kernel  *kernel.Kernel
}

// rootKernelSupported: the helper + sudoers mechanism exists on
// macOS and Linux. (On a Linux system service mxserver already runs
// as root and the mode is simply unnecessary; it stays available so
// user-level installs behave the same on both platforms.)
func Supported() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "freebsd"
}

// rootHelperPath is the ONE path the sudoers grant pins — the
// platform's standard home for privileged helpers.
func HelperPath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/PrivilegedHelperTools/mxserver-kernel-helper"
	}
	return "/usr/local/libexec/mxserver-kernel-helper"
}

// SudoersPath: FreeBSD's sudo package reads /usr/local/etc/sudoers.d,
// everyone else /etc/sudoers.d.
func SudoersPath() string {
	if runtime.GOOS == "freebsd" {
		return "/usr/local/etc/sudoers.d/mxserver"
	}
	return SudoersPath()
}

// AlreadyRoot: mxserver itself runs as root (system service), so the
// kernel already runs as root and the sudo helper is unnecessary.
func AlreadyRoot() bool { return alreadyRoot() }

func (svc *Service) SettingPath() string {
	return filepath.Join(svc.DataDir, "kernel-root.txt")
}

// loadRootKernelMode restores a persisted root-mode choice at boot.
func (svc *Service) LoadMode() {
	if !Supported() {
		return
	}
	b, err := os.ReadFile(svc.SettingPath())
	if err != nil || strings.TrimSpace(string(b)) != "enabled" {
		return
	}
	svc.Kernel.SetHelper(HelperPath())
	log.Printf("root kernel mode: enabled (helper %s)", HelperPath())
}

func (svc *Service) SaveMode(enabled bool) error {
	if !enabled {
		if err := os.Remove(svc.SettingPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(svc.SettingPath(), []byte("enabled\n"), 0o644)
}

// rootKernelRule is the entire sudoers specification: one line, the
// login user, the exact helper path, the exact three commands.
func (svc *Service) Rule() string {
	name := "USER"
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	return name + " ALL=(root) NOPASSWD: " +
		HelperPath() + " start, " +
		HelperPath() + " stop, " +
		HelperPath() + " status, " +
		HelperPath() + " install-kernel v*, " +
		HelperPath() + " rollback-kernel"
}

// rootKernelPaths collects the live paths the how-to dialog shows:
// this mxserver executable, the currently selected kernel binary,
// the data dir, and the fixed helper location. Collected per request
// so the generated specification always matches the running install.
func (svc *Service) Paths() map[string]string {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	} else if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return map[string]string{
		"mxserver": exe,
		"mihomo":   svc.Kernel.Bin(),
		"dataDir":  svc.DataDir,
		"helper":   HelperPath(),
	}
}

// rootKernelInstallCommands is the one-time manual install shown in
// the Config page dialog (`make install-server` performs the same
// steps). The helper source is the copy staged next to the running
// mxserver binary; the write of the sudoers file is a single
// `printf | sudo tee` line carrying the exact generated rule. The
// password is entered in Terminal for these sudo calls — never in
// the dashboard, never stored by mxserver.
func (svc *Service) InstallCommands() string {
	src := filepath.Join(filepath.Dir(svc.Paths()["mxserver"]), "mxserver-kernel-helper")
	install := "sudo install -o root -m 0555 " + src + " " + HelperPath()
	if runtime.GOOS == "linux" {
		// GNU install -D creates the libexec dir on the way.
		install = "sudo install -D -o root -m 0555 " + src + " " + HelperPath()
	}
	return strings.Join([]string{
		install,
		"printf '%s\\n' '" + svc.Rule() + "' | sudo tee " + SudoersPath() + " >/dev/null",
		"sudo chmod 0440 " + SudoersPath(),
		"sudo visudo -cf " + SudoersPath(),
	}, "\n")
}

// rootHelperFileOK: the helper exists at the pinned path, is a
// regular executable file, and is owned by root (a user-writable or
// user-owned helper would void the whole grant).
func (svc *Service) HelperFileOK() bool {
	fi, err := os.Stat(HelperPath())
	if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return false
	}
	if !ownerIsRoot(fi) {
		return false
	}
	return true
}

// rootHelperGrantWorks proves the sudoers grant end to end:
// `sudo -n <helper> status` actually runs the helper without a
// password — status exits 0 (kernel running) or 3 (stopped); a
// missing or password-gated grant makes sudo itself exit 1 before
// the helper ever runs.
func (svc *Service) HelperGrantWorks() bool {
	err := exec.Command("sudo", "-n", HelperPath(), "status").Run()
	if err == nil {
		return true
	}
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 3 {
		return true
	}
	return false
}

func (svc *Service) HelperInstalled() bool {
	return svc.HelperFileOK() && svc.HelperGrantWorks()
}

// rootHelperPID returns the helper-launched kernel's pid, or 0.
func (svc *Service) HelperPID() int {
	out, err := exec.Command("sudo", "-n", HelperPath(), "status").Output()
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return pid
}

func (svc *Service) Status() map[string]any {
	supported := Supported()
	running, _ := svc.Kernel.Status()
	st := map[string]any{
		"supported":   supported,
		"enabled":     svc.Kernel.HelperPath() != "",
		"installed":   false,
		"helperPath":  HelperPath(),
		"sudoersPath": SudoersPath(),
		"sudoers":     "",
		"commands":    "",
		"paths":       svc.Paths(),
		"detections":  map[string]bool{},
	}
	if supported {
		fileOK := svc.HelperFileOK()
		grant := fileOK && svc.HelperGrantWorks()
		if AlreadyRoot() {
			// Kernel already runs as root; no sudo grant needed.
			grant = true
			st["alreadyRoot"] = true
			st["enabled"] = true
		}
		st["installed"] = fileOK && grant
		st["sudoers"] = svc.Rule()
		st["commands"] = svc.InstallCommands()
		st["detections"] = map[string]bool{
			// The running install matches the helper's fixed paths:
			// the system kernel binary and the standard data dir.
			"layout":       svc.Kernel.Bin() == kernel.RootBin && svc.DataDir == kernel.RootDataDir,
			"helperFile":   fileOK,
			"grant":        grant,
			"enabled":      svc.Kernel.HelperPath() != "" || AlreadyRoot(),
			"kernelRoot":   (svc.Kernel.HelperPath() != "" || AlreadyRoot()) && running,
			"helperKernel": svc.HelperPID() > 0,
		}
	}
	return st
}
