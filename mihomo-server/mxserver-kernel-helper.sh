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
#   - exactly one argument: start | stop | status — anything else is
#     refused (exit 64);
#   - every path is a fixed constant below — no caller-supplied path,
#     argument or environment value is ever used;
#   - the kernel is always the same binary with the same arguments,
#     logging to the same file mxserver tails in user mode;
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
	echo "usage: mxserver-kernel-helper start|stop|status" >&2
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
	if [ "$(uname -s)" = "Darwin" ]; then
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

[ $# -eq 1 ] || usage
case $1 in
start) do_start ;;
stop) do_stop ;;
status) do_status ;;
*) usage ;;
esac
