// Package uci 封装 OpenWrt `uci` 命令调用：get / set / commit / show。
//
// 单次 uci get 命令调用很快（毫秒级），但是大批量串行调用会累计开销。
// 本包提供 BatchGet 接口：一次 `uci show <namespace>` 取回整个命名空间，
// 然后在内存里查询，把 N 次 fork 降到 1 次。
package uci

import (
	"bufio"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/shell"
)

// DefaultTimeout 是单次 uci 命令的默认超时。
const DefaultTimeout = 5 * time.Second

// Client 是 uci 客户端，无内部状态，线程安全。
type Client struct {
	Timeout time.Duration
}

// New 创建客户端。timeout<=0 时使用 DefaultTimeout。
func New(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Client{Timeout: timeout}
}

// Get 执行 `uci get <path>` 并返回字符串值（已 trim）。
// 不存在的 key 或非 Linux 环境返回空字符串 + nil error。
func (c *Client) Get(path string) (string, error) {
	if !shell.IsLinuxHost() {
		return "", nil
	}
	out, err := shell.Run(context.Background(), c.Timeout, "uci", "get", path)
	if err != nil {
		// uci 在 key 不存在时返回 "Entry not found" 到 stderr，错误码非 0。
		s := strings.TrimSpace(err.Error())
		if strings.Contains(s, "Entry not found") || strings.Contains(s, "exit status") {
			return "", nil
		}
		return "", err
	}
	return string(out), nil
}

// Set 执行 `uci set <path>=<value>` 但**不**提交。
// 调用方需要在最后统一调用 Commit() 一次。
func (c *Client) Set(path, value string) error {
	if !shell.IsLinuxHost() {
		return shell.ErrNotLinux
	}
	if err := validateNoShellMeta(value); err != nil {
		return err
	}
	_, err := shell.Run(context.Background(), c.Timeout,
		"uci", "set", fmt.Sprintf("%s=%s", path, value))
	return err
}

// Commit 执行 `uci commit`，把所有未提交的修改写回。
// 不带参数会 commit 全部 namespace；可选传入 namespace 限制范围。
func (c *Client) Commit(namespace ...string) error {
	if !shell.IsLinuxHost() {
		return shell.ErrNotLinux
	}
	args := []string{"commit"}
	args = append(args, namespace...)
	_, err := shell.Run(context.Background(), c.Timeout, "uci", args...)
	return err
}

// Delete 执行 `uci delete <path>`，删除指定 section 或 option。
// 不存在时静默成功 (与 OpenWrt uci 行为一致, 它本身也只是返回非零)。
func (c *Client) Delete(path string) error {
	if !shell.IsLinuxHost() {
		return shell.ErrNotLinux
	}
	_, err := shell.Run(context.Background(), c.Timeout, "uci", "delete", path)
	if err != nil {
		s := strings.TrimSpace(err.Error())
		if strings.Contains(s, "Entry not found") || strings.Contains(s, "exit status") {
			return nil
		}
	}
	return err
}

// AddList 执行 `uci add_list <path>=<value>`，向 list 类型 option 追加一项。
// 调用方需要在最后统一 Commit。
func (c *Client) AddList(path, value string) error {
	if !shell.IsLinuxHost() {
		return shell.ErrNotLinux
	}
	if err := validateNoShellMeta(value); err != nil {
		return err
	}
	_, err := shell.Run(context.Background(), c.Timeout,
		"uci", "add_list", fmt.Sprintf("%s=%s", path, value))
	return err
}

// Show 执行 `uci show <namespace>`，解析每行 `path=value` 为 map。
//
// 输出格式示例：
//
//	zwrt_zte_mdm.sim_info.sim_iccid='89860491...'
//	zwrt_zte_mdm.sim_info.sim_imsi='460011...'
//
// 解析：键 = path（不带引号），值 = 去掉首尾单引号的 value。
func (c *Client) Show(namespace string) (map[string]string, error) {
	if !shell.IsLinuxHost() {
		return map[string]string{}, nil
	}
	out, err := shell.Run(context.Background(), c.Timeout, "uci", "show", namespace)
	if err != nil {
		// 命名空间不存在时 uci 返回非 0，但我们就当 empty 返回。
		log.Debug("uci show failed", "namespace", namespace, "err", err)
		return map[string]string{}, nil
	}
	return parseShow(string(out)), nil
}

// BatchGet 一次性把 namespace 全量拉出来，对调用方暴露 map 查询接口。
//
// keys 可空；非空时只返回 namespace 下 path == key 的条目。
func (c *Client) BatchGet(namespace string, keys ...string) (map[string]string, error) {
	all, err := c.Show(namespace)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return all, nil
	}
	wanted := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		wanted[k] = struct{}{}
	}
	out := make(map[string]string, len(keys))
	for k, v := range all {
		if _, ok := wanted[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func parseShow(text string) map[string]string {
	out := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) // 容忍大型 namespace
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		// 去掉首尾单引号
		if len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'' {
			val = val[1 : len(val)-1]
		}
		out[key] = val
	}
	return out
}

// validateNoShellMeta 拒绝包含 shell 元字符的值，防止 `uci set` 被注入。
// uci 自己会处理一部分，但保守起见手工挡一层。
func validateNoShellMeta(value string) error {
	for _, ch := range value {
		switch ch {
		case '\'', '"', '`', '$', ';', '|', '&', '<', '>', '\n', '\r':
			return fmt.Errorf("uci: value contains forbidden character %q", ch)
		}
	}
	return nil
}
