#!/bin/sh
# ttyd login script for U60Pro (OpenWrt)
# 由 ttyd 在每个新会话中作为入口程序拉起:
#   ttyd --writable --port 1146 /path/to/login.sh
# 通过 PTY 提示用户输入登录口令, 校验通过后 exec 进真正的 shell.
#
# 校验目标: sha256(input) == 文件 $UFI_LOGIN_TOKEN_FILE 中的 hex (与 cfg.LoginTokenSHA256 同步).
# 该文件由 Go 进程在启动时 + 用户改密码时写入 (见 internal/ttyd/manager.go SyncAuth).

trap '' INT TSTP
umask 077

MAX_RETRIES=3
retry_count=0

# 默认值兜底 (sha256("admin")); 没有 token 文件时也允许首次登录.
DEFAULT_TOKEN_FILE="/var/run/ufi-tools/ttyd/login_token_sha256"
TOKEN_FILE="${UFI_LOGIN_TOKEN_FILE:-$DEFAULT_TOKEN_FILE}"
FALLBACK_HASH="8c6976e5b5410415bde908bd4dee15dfb167a9c873fc4bb8a81f6f2ab448a918"

get_expected_hash() {
    if [ -r "$TOKEN_FILE" ]; then
        # 单行 hex, 去掉空白
        head -n 1 "$TOKEN_FILE" 2>/dev/null | tr -d ' \t\r\n'
    fi
}

sha256_of() {
    # OpenWrt busybox 自带 sha256sum
    printf '%s' "$1" | sha256sum | awk '{print $1}'
}

read_password() {
    prompt="$1"
    printf '%s' "$prompt" 1>&2
    # busybox stty 可用; 失败也不致命, 回退到明文.
    if command -v stty >/dev/null 2>&1; then
        stty -echo 2>/dev/null
        IFS= read -r pw
        stty echo 2>/dev/null
        printf '\n' 1>&2
    else
        IFS= read -r pw
        printf '\n' 1>&2
    fi
    printf '%s' "$pw"
}

while true; do
    expected="$(get_expected_hash)"
    if [ -z "$expected" ]; then
        expected="$FALLBACK_HASH"
        echo "Warning: login token file missing, falling back to default ('admin')." 1>&2
    fi

    input_raw="$(read_password 'Password: ')"
    input_hash="$(sha256_of "$input_raw")"

    if [ "$input_hash" = "$expected" ]; then
        echo "Login successful!"

        # 可选: 登录后隐秘执行用户自定义脚本.
        # 路径由 $UFI_LOGIN_POST_SCRIPT 指定 (Go 进程在 spawn ttyd 时注入,
        # 默认是 <DataDir>/ttyd/post_login.sh).
        # 设计:
        #   - 用 ". " (source) 而非另起子 shell, 让脚本里 export 的环境变量随 exec 透传给后续 shell.
        #   - >/dev/null 2>&1 把脚本本身的输出全部丢掉, 终端不可见 ("隐秘" 含义).
        #   - 必须 -r 可读才执行, 文件不存在 / 权限不足直接跳过, 不报错.
        # 用户可写自己的 post_login.sh 做 PATH 调整 / 设代理 / 启后台服务 / 写访问日志 等.
        if [ -n "$UFI_LOGIN_POST_SCRIPT" ] && [ -r "$UFI_LOGIN_POST_SCRIPT" ]; then
            . "$UFI_LOGIN_POST_SCRIPT" >/dev/null 2>&1
        fi

        # 优先 /bin/ash (OpenWrt), 不存在再退到 /bin/sh
        if [ -x /bin/ash ]; then
            exec /bin/ash
        fi
        exec /bin/sh
    fi

    retry_count=$((retry_count + 1))
    echo "Incorrect password! Attempt ${retry_count}/${MAX_RETRIES}"
    if [ "$retry_count" -ge "$MAX_RETRIES" ]; then
        echo "Too many failed attempts, exiting..."
        exit 1
    fi
    sleep 1
done
