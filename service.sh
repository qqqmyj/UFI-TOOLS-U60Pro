#!/system/bin/sh

MODULE_DIR="${UFI_TOOLS_MODULE_DIR:-/data/ufi-tools}"
BIN="${UFI_TOOLS_BIN_PATH:-$MODULE_DIR/ufi-tools-u60pro}"
PID_FILE="${UFI_TOOLS_PID_FILE:-/tmp/ufi-tools-u60pro.pid}"
LEGACY_PID_FILE="${UFI_TOOLS_LEGACY_PID_FILE:-$MODULE_DIR/ufi-tools-u60pro.pid}"
LOG_FILE="${UFI_TOOLS_LOG_FILE:-$MODULE_DIR/ufi-tools-u60pro.log}"

binary_real_path() {
    path="$(readlink -f "$BIN" 2>/dev/null)"
    if [ -n "$path" ]; then
        printf '%s\n' "$path"
    else
        printf '%s\n' "$BIN"
    fi
}

process_matches() {
    check_pid="$1"
    case "$check_pid" in
        ''|*[!0-9]*) return 1 ;;
    esac
    [ -d "/proc/$check_pid" ] || return 1

    expected="$(binary_real_path)"
    actual="$(readlink "/proc/$check_pid/exe" 2>/dev/null)"
    actual="${actual% (deleted)}"
    if [ -n "$actual" ] && { [ "$actual" = "$expected" ] || [ "$actual" = "$BIN" ]; }; then
        return 0
    fi

    # Some firmware restricts /proc/<pid>/exe. The first cmdline argument is
    # an exact-path fallback; a substring match would accept unrelated tasks.
    first_arg="$(tr '\000' '\n' < "/proc/$check_pid/cmdline" 2>/dev/null | sed -n '1p')"
    [ "$first_arg" = "$expected" ] || [ "$first_arg" = "$BIN" ]
}

write_pid() {
    new_pid="$1"
    tmp_pid_file="$PID_FILE.$$"
    umask 022
    if printf '%s\n' "$new_pid" > "$tmp_pid_file" && mv -f "$tmp_pid_file" "$PID_FILE"; then
        return 0
    fi
    rm -f "$tmp_pid_file"
    return 1
}

find_running_pid() {
    for proc_dir in /proc/[0-9]*; do
        scan_pid="${proc_dir#/proc/}"
        if process_matches "$scan_pid"; then
            printf '%s\n' "$scan_pid"
            return 0
        fi
    done
    return 1
}

running_pid() {
    saved_pid=""
    if [ -f "$PID_FILE" ]; then
        IFS= read -r saved_pid < "$PID_FILE"
        if process_matches "$saved_pid"; then
            printf '%s\n' "$saved_pid"
            return 0
        fi
        rm -f "$PID_FILE"
    fi

    found_pid="$(find_running_pid)"
    if [ -n "$found_pid" ]; then
        write_pid "$found_pid" >/dev/null 2>&1 || true
        printf '%s\n' "$found_pid"
        return 0
    fi
    return 1
}

start() {
    active_pid="$(running_pid)"
    if [ -n "$active_pid" ]; then
        echo "UFI-TOOLS-U60Pro正在运行中 (PID $active_pid)，不执行启动命令"
        return 0
    fi

    if [ ! -f "$BIN" ]; then
        echo "UFI-TOOLS-U60Pro启动失败：找不到 $BIN" >&2
        return 1
    fi
    chmod 755 "$BIN" 2>/dev/null || true
    if [ ! -x "$BIN" ]; then
        echo "UFI-TOOLS-U60Pro启动失败：$BIN 不可执行" >&2
        return 1
    fi

    mkdir -p "$MODULE_DIR" || return 1
    cd "$MODULE_DIR" || return 1
    nohup "$BIN" >> "$LOG_FILE" 2>&1 &
    launched_pid=$!
    sleep 1

    if process_matches "$launched_pid"; then
        write_pid "$launched_pid" || true
        echo "UFI-TOOLS-U60Pro已启动 (PID $launched_pid)"
        return 0
    fi

    active_pid="$(find_running_pid)"
    if [ -n "$active_pid" ]; then
        write_pid "$active_pid" || true
        echo "UFI-TOOLS-U60Pro已启动 (PID $active_pid)"
        return 0
    fi

    rm -f "$PID_FILE"
    echo "UFI-TOOLS-U60Pro启动失败，请检查 $LOG_FILE" >&2
    return 1
}

stop() {
    active_pid="$(running_pid)"
    if [ -z "$active_pid" ]; then
        rm -f "$PID_FILE"
        echo "UFI-TOOLS-U60Pro未在运行，不执行停止命令"
        return 0
    fi

    kill -TERM "$active_pid" 2>/dev/null || true
    wait_count=0
    while process_matches "$active_pid" && [ "$wait_count" -lt 10 ]; do
        sleep 1
        wait_count=$((wait_count + 1))
    done
    if process_matches "$active_pid"; then
        kill -KILL "$active_pid" 2>/dev/null || true
    fi
    rm -f "$PID_FILE"
    echo "UFI-TOOLS-U60Pro已关闭"
}

status() {
    active_pid="$(running_pid)"
    if [ -n "$active_pid" ]; then
        echo "UFI-TOOLS-U60Pro正在运行 (PID $active_pid)"
        return 0
    fi
    echo "UFI-TOOLS-U60Pro未在运行"
    return 1
}

# Old releases wrote the PID beside the binary. Never trust that persistent
# value after a reboot: Linux may already have assigned it to another process.
rm -f "$LEGACY_PID_FILE"

case "$1" in
    start)
        start
        ;;
    stop)
        stop
        ;;
    restart)
        stop && start
        ;;
    status)
        status
        ;;
    *)
        echo "用法: $0 {start|stop|restart|status}"
        exit 1
        ;;
esac
