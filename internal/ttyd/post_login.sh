#!/bin/sh
# Post-login hook for ttyd sessions (U60Pro).
#
# login.sh 在密码校验通过、exec /bin/ash 之前 source 本文件;
# 整段 source 被 >/dev/null 2>&1 抑制, 所以这里的输出不会出现在终端.
# export 出去的环境变量会随 exec 透传给后续 shell.
#
# 用户可以自由编辑本文件; Install() 只在文件不存在时写默认内容, 不覆盖已有版本,
# 所以 OTA 升级不会丢自定义.

# 默认进根目录, 避免每次登录都停在 ttyd 工作目录里.
cd / 2>/dev/null

# 拉起系统默认 profile (PATH / LD_LIBRARY_PATH / openwrt 自带别名等).
[ -r /etc/profile ] && . /etc/profile
