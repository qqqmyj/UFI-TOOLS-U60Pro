// Package ttyd 把 ttyd 二进制(linux/arm64)和登录脚本嵌入主程序,
// 启动时落到 <DataDir>/ttyd/ 下并赋可执行权限.
//
// 资源由 //go:embed 静态打包:
//   - ttyd.aarch64    (用户提供的 1.37MB ARM64 ELF, 由构建脚本同步进来)
//   - login.sh        (会话入口脚本, 校验密码后 exec /bin/ash)
//
// 解开后路径:
//
//	<DataDir>/ttyd/ttyd                    可执行
//	<DataDir>/ttyd/login.sh                可执行
//	<DataDir>/ttyd/login_token_sha256      纯文本, 由 Manager.SyncAuth 维护
//
// Manager 拿 InstallDir 拼好 ttyd / login.sh 路径后再启子进程.
package ttyd

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed ttyd.aarch64
var ttydBinary []byte

//go:embed login.sh
var loginScript []byte

// postLoginDefault 是 post_login.sh 的内置默认内容; 只在用户没有自定义版本时落盘一次.
// 升级时不覆盖, 让用户编辑可以持续生效 (见 Install 里 writeIfMissing 调用).
//
//go:embed post_login.sh
var postLoginDefault []byte

// Paths 是解压后所有资源的路径集合; 上层只关心绝对路径, 不关心源头是 embed 还是磁盘.
type Paths struct {
	Dir         string // 安装目录 <DataDir>/ttyd
	Ttyd        string // ttyd 可执行
	LoginScript string // login.sh
	TokenFile   string // login_token_sha256, login.sh 读它做校验
	// PidFile 是当前正在跑的 ttyd 子进程的 PID 持久化路径.
	// Manager.spawnLocked 写入, Stop/正常退出时移除;
	// 进程崩溃 / syscall.Exec 导致 defer 不触发的场景下, 下一次启动会用它清理孤儿.
	PidFile string
	// PostLoginScript 是可选的"登录后隐秘执行"脚本路径.
	// login.sh 在 exec 真正 shell 之前 source 它 (输出已被 >/dev/null 2>&1 抑制),
	// export 的环境变量会随 exec 透传给后续会话.
	// 文件不存在 / 不可读 直接跳过, 不报错. 由用户手动维护, 不预生成.
	PostLoginScript string
}

// Install 把 embed 资源写到 dir/ 下.
//
// 行为:
//  1. dir 不存在就 mkdir -p 0700 (含 token 文件, 保守一些)
//  2. ttyd / login.sh 内容与 embed 一致时跳过, 否则覆盖写 0755
//  3. token 文件不创建, 由 Manager.SyncAuth 写
//
// 升级场景: 二进制内容变更时旧文件会被原样覆盖, 不做版本号比较 (embed 字节级一致即可).
func Install(dir string) (*Paths, error) {
	if dir == "" {
		return nil, fmt.Errorf("ttyd: install dir is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ttyd: mkdir %s: %w", dir, err)
	}
	p := &Paths{
		Dir:             dir,
		Ttyd:            filepath.Join(dir, "ttyd"),
		LoginScript:     filepath.Join(dir, "login.sh"),
		TokenFile:       filepath.Join(dir, "login_token_sha256"),
		PidFile:         filepath.Join(dir, "ttyd.pid"),
		PostLoginScript: filepath.Join(dir, "post_login.sh"),
	}
	if err := writeIfDiff(p.Ttyd, ttydBinary, 0o755); err != nil {
		return nil, err
	}
	if err := writeIfDiff(p.LoginScript, loginScript, 0o755); err != nil {
		return nil, err
	}
	// post_login.sh: 只在没有时写默认值; 用户后续在 ttyd 里改的内容 OTA 升级也不会丢.
	if err := writeIfMissing(p.PostLoginScript, postLoginDefault, 0o600); err != nil {
		return nil, err
	}
	return p, nil
}

// writeIfMissing 仅当目标文件不存在时写入默认内容. 已存在的旧文件原样保留,
// 这样用户自定义脚本不会被升级清掉.
func writeIfMissing(path string, def []byte, mode os.FileMode) error {
	if _, err := os.Stat(path); err == nil {
		return nil // 已存在, 跳过
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("ttyd: stat %s: %w", path, err)
	}
	if err := os.WriteFile(path, def, mode); err != nil {
		return fmt.Errorf("ttyd: write default %s: %w", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		return fmt.Errorf("ttyd: chmod %s: %w", path, err)
	}
	return nil
}

// writeIfDiff 在内容不一致时原子写入 (临时文件 + Rename).
// mode 用作目标权限位, 同时也作为新创建时的 OpenFile 权限.
func writeIfDiff(path string, want []byte, mode os.FileMode) error {
	if existing, err := os.ReadFile(path); err == nil && bytesEqual(existing, want) {
		// 即使内容一致也保险修正权限位 (旧版本可能是 0644).
		_ = os.Chmod(path, mode)
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, want, mode); err != nil {
		return fmt.Errorf("ttyd: write %s: %w", path, err)
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("ttyd: chmod %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("ttyd: rename %s: %w", path, err)
	}
	return nil
}

// bytesEqual 是 bytes.Equal 的本地副本, 避免本包额外 import bytes.
func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
