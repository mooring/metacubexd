#!/bin/sh
# mxserver-kernel-helper — the ONLY command the login user may run as
# root via passwordless sudo (see /etc/sudoers.d/mxserver, installed by
# `make install-server`). It starts/stops the mihomo kernel as root so
# the kernel can create a TUN device where mxserver itself runs
# unprivileged — a per-user LaunchAgent on macOS, a `systemd --user`
# service on Linux. Installed at /Library/PrivilegedHelperTools/ on
# macOS, /usr/local/libexec/ on Linux; same script, same contract.
#
# Security contract (do not widen):
#   - verbs: start | stop | status | install-kernel VERSION |
#     rollback-kernel — anything else is refused (exit 64);
#   - every path is a fixed constant below — no caller-supplied path
#     or environment value is ever used; the only caller input is a
#     version string matching ^v[0-9]+\.[0-9]+\.[0-9]+$ exactly;
#   - install-kernel downloads that version ONLY from the official
#     MetaCubeX/mihomo GitHub release URL built from fixed parts,
#     verifies the binary reports the requested version, backs the
#     current kernel up to mihomo.bak, and atomically replaces it
#     (safe while running: the process keeps its inode, so the
#     proxy/TUN stays up during the download); rollback-kernel
#     restores that backup and refuses while the kernel is running;
#   - the kernel is always the same binary path with the same
#     arguments, logging to the same file mxserver tails in user mode;
#   - stop/status only ever act on a pid whose command line is exactly
#     that binary with those arguments.
set -u
PATH=/usr/bin:/bin:/usr/sbin:/sbin
umask 022

MIHOMO=/usr/local/bin/mihomo
DATA_DIR=/var/lib/mihomo-server/data
CONFIG=$DATA_DIR/config.yaml
LOG=$DATA_DIR/mihomo.log
PIDFILE=/var/run/mxserver-kernel.pid

usage() {
	echo "usage: mxserver-kernel-helper start|stop|status|install-kernel [VERSION]|rollback-kernel" >&2
	exit 64
}

# is_ours PID — true when PID is alive and its command line is exactly
# our kernel invocation (guards the pidfile against pointing at an
# unrelated process).
is_ours() {
	[ -n "$1" ] || return 1
	kill -0 "$1" 2>/dev/null || return 1
	cmd=$(ps -p "$1" -o command= 2>/dev/null) || return 1
	case $cmd in
	"$MIHOMO -d $DATA_DIR -f $CONFIG"|"$MIHOMO -d $DATA_DIR -f $CONFIG "*) return 0 ;;
	*) return 1 ;;
	esac
}

read_pid() {
	if [ -f "$PIDFILE" ]; then
		cat "$PIDFILE" 2>/dev/null
	fi
}

do_start() {
	pid=$(read_pid)
	if is_ours "$pid"; then
		echo "$pid"
		return 0
	fi
	rm -f "$PIDFILE"
	if [ ! -x "$MIHOMO" ]; then
		echo "mxserver-kernel-helper: $MIHOMO not found" >&2
		return 1
	fi
	if [ ! -f "$CONFIG" ]; then
		echo "mxserver-kernel-helper: no active config at $CONFIG" >&2
		return 1
	fi
	# All three standard streams are redirected so the detached kernel
	# never holds sudo's pipes open.
	nohup "$MIHOMO" -d "$DATA_DIR" -f "$CONFIG" >>"$LOG" 2>&1 </dev/null &
	pid=$!
	# Fail closed: a kernel we cannot record is a kernel nobody can
	# stop or adopt later — kill it rather than orphan it.
	if ! echo "$pid" >"$PIDFILE"; then
		kill -KILL "$pid" 2>/dev/null
		echo "mxserver-kernel-helper: cannot write pidfile $PIDFILE" >&2
		return 1
	fi
	echo "$pid"
	return 0
}

do_stop() {
	pid=$(read_pid)
	if ! is_ours "$pid"; then
		rm -f "$PIDFILE"
		echo "stopped"
		return 0
	fi
	kill -TERM "$pid" 2>/dev/null
	i=0
	while [ $i -lt 25 ] && kill -0 "$pid" 2>/dev/null; do
		sleep 0.2
		i=$((i + 1))
	done
	if kill -0 "$pid" 2>/dev/null; then
		kill -KILL "$pid" 2>/dev/null
	fi
	rm -f "$PIDFILE"
	# The root kernel creates files inside the user-owned data dir
	# (cache.db, the log). Hand them back to the dir's owner so a
	# later user-mode kernel can still write them. (stat's spelling
	# differs between macOS and Linux.)
	if [ "$(uname -s)" = "Darwin" ] || [ "$(uname -s)" = "FreeBSD" ]; then
		owner=$(stat -f %Su "$DATA_DIR" 2>/dev/null)
	else
		owner=$(stat -c %U "$DATA_DIR" 2>/dev/null)
	fi
	if [ -n "$owner" ]; then
		chown "$owner" "$LOG" "$DATA_DIR/cache.db" 2>/dev/null || true
	fi
	echo "stopped"
	return 0
}

do_status() {
	pid=$(read_pid)
	if is_ours "$pid"; then
		echo "$pid"
		return 0
	fi
	return 3
}

# Default kernel version the build ships; must match kernel.DefaultVersion
# in src/kernel/kernel.go (mxserver asks for that version by name, so the
# two only agree if they are kept in step).
DEFAULT_MIHOMO_VERSION=v1.19.35

# do_install_kernel VERSION — replace $MIHOMO with the official
# release binary for VERSION (see security contract above).
do_install_kernel() {
	version=${1:-$DEFAULT_MIHOMO_VERSION}
	case $version in
	v[0-9]*.[0-9]*.[0-9]*) ;;
	*) echo "mxserver-kernel-helper: invalid version $version" >&2; return 64 ;;
	esac
	# Strict shape check: digits and dots only after the v.
	rest=${version#v}
	case $rest in
	*[!0-9.]*|*..*|.*|*.) echo "mxserver-kernel-helper: invalid version $version" >&2; return 64 ;;
	esac
	case $(uname -s) in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	FreeBSD) os=freebsd ;;
	*) echo "mxserver-kernel-helper: unsupported OS" >&2; return 1 ;;
	esac
	case $(uname -m) in
	arm64|aarch64) arch=arm64 ;;
	x86_64|amd64) arch=amd64 ;;
	*) echo "mxserver-kernel-helper: unsupported arch $(uname -m)" >&2; return 1 ;;
	esac
	tmp="$MIHOMO.tmp.$$"
	trap 'rm -f "$tmp" "$tmp.gz"' EXIT INT TERM
	# Asset variants: plain first; on amd64 also -compatible (the
	# plain build needs x86-64-v3/AVX2, older CPUs cannot exec it —
	# the -v check below catches that). Per asset: direct GitHub,
	# then the same public mirrors mxserver's own kernel download
	# falls back to — direct github.com is unreachable from some
	# networks, especially with TUN down.
	assets="mihomo-$os-$arch-$version.gz"
	if [ "$arch" = amd64 ]; then
		assets="$assets mihomo-$os-amd64-compatible-$version.gz"
		# No AVX2 -> plain build cannot exec; go straight to
		# -compatible instead of downloading 22MB to watch it fail.
		if [ "$os" = linux ] && ! grep -qw avx2 /proc/cpuinfo 2>/dev/null; then
			assets="mihomo-$os-amd64-compatible-$version.gz"
		elif [ "$os" = darwin ] && ! sysctl -n machdep.cpu.leaf7_features 2>/dev/null | grep -qiw AVX2; then
			assets="mihomo-$os-amd64-compatible-$version.gz"
		elif [ "$os" = freebsd ] && ! sysctl -n machdep.cpu_feature machdep.cpu_feature2 2>/dev/null | grep -qiw AVX2; then
			assets="mihomo-$os-amd64-compatible-$version.gz"
		fi
	fi
	verified=0
	for asset in $assets; do
		url="https://github.com/MetaCubeX/mihomo/releases/download/$version/$asset"
		downloaded=0
		for u in "$url" "https://gh-proxy.com/$url" "https://ghproxy.net/$url"; do
			if curl -fsSL --connect-timeout 15 --max-time 1800 --speed-limit 1024 --speed-time 60 -o "$tmp.gz" "$u"; then
				downloaded=1
				break
			fi
			echo "mxserver-kernel-helper: download failed: $u" >&2
		done
		[ "$downloaded" -eq 1 ] || continue
		if ! gzip -dc "$tmp.gz" >"$tmp"; then
			echo "mxserver-kernel-helper: decompress failed: $asset" >&2
			continue
		fi
		rm -f "$tmp.gz"
		chmod 0755 "$tmp"
		if "$tmp" -v 2>/dev/null | grep -q " $version "; then
			verified=1
			break
		fi
		echo "mxserver-kernel-helper: $asset does not run/report $version on this CPU" >&2
	done
	if [ "$verified" -ne 1 ]; then
		return 1
	fi
	if [ -x "$MIHOMO" ]; then
		cp -p "$MIHOMO" "$MIHOMO.bak" || return 1
	fi
	mv -f "$tmp" "$MIHOMO" || return 1
	trap - EXIT INT TERM
	echo "installed $version"
	return 0
}

# do_rollback_kernel — restore the mihomo.bak left by install-kernel.
do_rollback_kernel() {
	pid=$(read_pid)
	if is_ours "$pid"; then
		echo "mxserver-kernel-helper: kernel is running; stop it before rollback-kernel" >&2
		return 1
	fi
	if [ ! -x "$MIHOMO.bak" ]; then
		echo "mxserver-kernel-helper: no backup kernel at $MIHOMO.bak" >&2
		return 1
	fi
	mv -f "$MIHOMO.bak" "$MIHOMO" || return 1
	echo "rolled back"
	return 0
}

case ${1:-} in
start) [ $# -eq 1 ] || usage; do_start ;;
stop) [ $# -eq 1 ] || usage; do_stop ;;
status) [ $# -eq 1 ] || usage; do_status ;;
install-kernel) [ $# -le 2 ] || usage; do_install_kernel "${2:-$DEFAULT_MIHOMO_VERSION}" ;;
rollback-kernel) [ $# -eq 1 ] || usage; do_rollback_kernel ;;
*) usage ;;
esac
