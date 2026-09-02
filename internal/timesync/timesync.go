// Package timesync 用 NTP(SNTPv4) 校正系统时间。
//
// 背景: 中兴固件常把系统时钟拨快 8 小时(把时区当时钟用), 导致底层 UTC epoch 错 8h,
// 进而 HTTPS 证书时间校验失败、passwall/DoH/TLS 出问题。本包从 NTP 服务器取真实 UTC,
// 用 syscall 直接设置系统时钟(见 apply_linux.go), 并把时区设为 Asia/Shanghai(UTC+8),
// 使"显示时间"恢复北京时间而底层时钟保持真实 UTC, 两者不再冲突。
//
// 全程不 fork shell / 不调用外部命令: NTP 走 UDP, 设时钟走 unix.Settimeofday, 时区走文件 I/O。
package timesync

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// clockReady 标记本次开机系统时钟是否已"尽力校准": NTP 校时成功, 或离线/用户关闭校时后放弃。
// 流量采样等按"日期"分桶的逻辑据此判断是否可信地落盘 —— 开机校时前时钟可能是 RTC/固件遗留
// 的错误时间(甚至 +8h), 此时分桶会把数据记到错误日期。就绪前应跳过采样。
var clockReady atomic.Bool

// MarkClockReady 标记时钟已就绪(校时成功, 或离线/关闭校时后放弃, 用当前时钟兜底)。
func MarkClockReady() { clockReady.Store(true) }

// ClockReady 返回本次开机时钟是否已就绪。
func ClockReady() bool { return clockReady.Load() }

// 时钟锚点: 上次可信校准得到的"真实 UTC(纯 wall, 无单调读数) + 当时的单调时刻"。
// guardClock 据此推算"现在应有的 UTC", 与实际系统钟比对, 识别 zte_time_manager 之类把钟拨歪
// 的大跳变(+8h)。单调时刻不受 settimeofday 拨钟影响, 故推算可靠。
var (
	anchorMu   sync.Mutex
	anchorWall time.Time // 真实 UTC, 构造自 NTP 时间, 无单调读数
	anchorMono time.Time // 设锚点时的 time.Now()(含单调读数)
	anchorSet  bool
)

// setClockAnchor 记录一次可信校准锚点(传入真实 UTC)。校时成功后调用。
func setClockAnchor(realUTC time.Time) {
	anchorMu.Lock()
	anchorWall = realUTC.UTC()
	anchorMono = time.Now()
	anchorSet = true
	anchorMu.Unlock()
}

// ExpectedUTC 基于锚点 + 单调流逝推算"现在应有的真实 UTC"; 未设过锚点返回 (zero,false)。
// 返回值为纯 wall 时间(无单调读数), 便于与 time.Now().Round(0) 做 wall 比较。
func ExpectedUTC() (time.Time, bool) {
	anchorMu.Lock()
	defer anchorMu.Unlock()
	if !anchorSet {
		return time.Time{}, false
	}
	return anchorWall.Add(time.Since(anchorMono)), true
}

// DefaultServers 是默认 NTP 服务器(国内优先, QueryFirst 逐个回退)。
// 末尾放一个纯 IPv4 的 IP: 换卡后系统 DNS 可能整个坏掉(残留不可达的 IPv6 DNS),
// 主机名全解析不了时, 用 IP 仍能校时, 无需重启。
var DefaultServers = []string{
	"ntp.aliyun.com",
	"ntp.tencent.com",
	"cn.pool.ntp.org",
	"time.windows.com",
	"pool.ntp.org",
	"203.107.6.88", // ntp.aliyun.com 的稳定 IPv4, DNS 全坏时兜底
}

// ipv4DNSResolver 用固定的可达 IPv4 公共 DNS 解析主机名, 绕开换卡后损坏/指向不可达 IPv6
// 的系统 /etc/resolv.conf(现象: lookup ... on [IPv6]:53 ... network is unreachable, 必须重启)。
// 全程强制 IPv4。
var ipv4DNSResolver = &net.Resolver{
	PreferGo: true,
	Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		var lastErr error
		// 忽略系统给的 DNS 地址, 固定打到可达的 IPv4 DNS。
		for _, dns := range []string{"223.5.5.5:53", "119.29.29.29:53"} {
			if c, err := d.DialContext(ctx, "udp4", dns); err == nil {
				return c, nil
			} else {
				lastErr = err
			}
		}
		return nil, lastErr
	},
}

// ntpEpochOffset 是 NTP 纪元(1900-01-01) 到 Unix 纪元(1970-01-01) 的秒差。
const ntpEpochOffset = 2208988800

// QueryNTP 用 SNTPv4 向单个服务器查询真实 UTC 时间。
// server 可带端口(host:port), 不带则默认 123。
func QueryNTP(ctx context.Context, server string, timeout time.Duration) (time.Time, error) {
	host, port := server, "123"
	if h, p, err := net.SplitHostPort(server); err == nil {
		host, port = h, p
	}

	// 解析为 IPv4: 走自带 IPv4 DNS(绕开换卡后损坏的系统 resolv.conf); 本身是 IP 则直接用。
	ip := host
	if net.ParseIP(host) == nil {
		lctx, cancel := context.WithTimeout(ctx, timeout)
		addrs, err := ipv4DNSResolver.LookupIP(lctx, "ip4", host)
		cancel()
		if err != nil {
			return time.Time{}, fmt.Errorf("resolve %s: %w", host, err)
		}
		if len(addrs) == 0 {
			return time.Time{}, fmt.Errorf("resolve %s: no A record", host)
		}
		ip = addrs[0].String()
	}

	d := net.Dialer{Timeout: timeout}
	// 强制 IPv4: 换卡后 IPv6 路由常不可达(network is unreachable)。
	conn, err := d.DialContext(ctx, "udp4", net.JoinHostPort(ip, port))
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	// 48 字节请求: 第 1 字节 = LI(0) VN(4) Mode(3=client) = 0b00_100_011 = 0x23
	req := make([]byte, 48)
	req[0] = 0x23
	if _, err := conn.Write(req); err != nil {
		return time.Time{}, err
	}

	resp := make([]byte, 48)
	n, err := conn.Read(resp)
	if err != nil {
		return time.Time{}, err
	}
	if n < 48 {
		return time.Time{}, errors.New("ntp: short response")
	}

	// Transmit Timestamp 位于字节 40..47: 秒(4 字节) + 小数(4 字节), 均为 NTP 纪元。
	secs := binary.BigEndian.Uint32(resp[40:44])
	frac := binary.BigEndian.Uint32(resp[44:48])
	if secs == 0 {
		return time.Time{}, errors.New("ntp: zero transmit timestamp")
	}
	unixSec := int64(secs) - ntpEpochOffset
	nsec := int64((float64(frac) / (1 << 32)) * 1e9)
	t := time.Unix(unixSec, nsec).UTC()

	// 合理性校验: 必须晚于 2023-11(与设备 epoch 下限一致), 否则视为异常响应。
	if t.Unix() < 1700000000 {
		return time.Time{}, errors.New("ntp: implausible time " + t.Format(time.RFC3339))
	}
	return t, nil
}

// QueryFirst 并发查询所有服务器, 返回最先成功的时间及其来源服务器, 随即取消其余查询。
//
// 并发(而非串行)是为了快: 串行时前面的服务器解析慢/不可达会各等满 timeoutEach, 累加可达
// 数十秒; 并发后总耗时 ≈ 最快服务器的一个 UDP 往返(通常几百毫秒)。即便系统 DNS 全坏, 末尾
// 那个 IP 字面量服务器无需解析, 一个往返即返回, 不被慢服务器拖累。
func QueryFirst(ctx context.Context, servers []string, timeoutEach time.Duration) (time.Time, string, error) {
	type queryResult struct {
		t      time.Time
		server string
		err    error
	}

	// 一旦拿到首个成功结果就 cancel, 让其余 goroutine 尽快退出(QueryNTP 的 dial/解析走 ctx)。
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan queryResult, len(servers))
	pending := 0
	for _, s := range servers {
		if s == "" {
			continue
		}
		pending++
		go func(server string) {
			t, err := QueryNTP(ctx, server, timeoutEach)
			select {
			case ch <- queryResult{t, server, err}:
			case <-ctx.Done(): // 已有赢家, 丢弃本结果
			}
		}(s)
	}
	if pending == 0 {
		return time.Time{}, "", errors.New("ntp: no usable server")
	}

	var lastErr error
	for i := 0; i < pending; i++ {
		r := <-ch
		if r.err == nil {
			return r.t, r.server, nil // 首个成功; defer cancel() 取消其余
		}
		lastErr = r.err
	}
	if lastErr == nil {
		lastErr = errors.New("ntp: no usable server")
	}
	return time.Time{}, "", lastErr
}

// Result 是一次校时的结果摘要。
type Result struct {
	Server   string    // 实际使用的 NTP 服务器
	NetTime  time.Time // 从 NTP 取得的真实 UTC
	Before   time.Time // 设置前系统 UTC
	After    time.Time // 设置后系统 UTC
	DriftSec int64     // Before - NetTime, 正=设备原本快
	TZErr    error     // ApplyTimezone 的错误(最佳努力, 不致命)
}

// Sync 完成一次完整校时: NTP 取真实 UTC → 设置系统时钟 → 设置时区。
// 返回的 error 已带中文前缀, 调用方可直接展示。
func Sync(ctx context.Context, servers []string, timeoutEach time.Duration) (Result, error) {
	before := time.Now().UTC()
	netTime, used, err := QueryFirst(ctx, servers, timeoutEach)
	if err != nil {
		return Result{}, fmt.Errorf("NTP 查询失败(检查联网): %w", err)
	}
	if err := SetClock(netTime); err != nil {
		return Result{Server: used, NetTime: netTime}, fmt.Errorf("设置系统时钟失败: %w", err)
	}
	tzErr := ApplyTimezone()
	after := time.Now().UTC()
	setClockAnchor(netTime) // 记锚点供 guardClock 纠偏
	MarkClockReady()        // 时钟已校准, 允许流量采样按正确日期落盘
	SaveRTC()               // 把真 UTC 写回 RTC, 下次开机(含离线)初值即正确, 不再有 +8h 窗口
	return Result{
		Server:   used,
		NetTime:  netTime,
		Before:   before,
		After:    after,
		DriftSec: before.Unix() - netTime.Unix(),
		TZErr:    tzErr,
	}, nil
}

// SyncIfDrifted 只在系统时间与 NTP 真实 UTC 偏差超过 threshold 时才校正时钟; 偏差在阈值内
// 则认为时间已正常, 不动时钟(也不重设时区), 返回 applied=false。
//
// 用于开机后的兜底重校: 固件授时已禁、初校设好后时钟通常已稳, 这里只在"确实偏了"时才出手,
// 避免时间已正常还反复重设、无谓拨动时钟。偏差远大于阈值(如 +8h)时照常校正。
func SyncIfDrifted(ctx context.Context, servers []string, timeoutEach, threshold time.Duration) (Result, bool, error) {
	before := time.Now().UTC()
	netTime, used, err := QueryFirst(ctx, servers, timeoutEach)
	if err != nil {
		return Result{}, false, fmt.Errorf("NTP 查询失败(检查联网): %w", err)
	}
	driftSec := before.Unix() - netTime.Unix()
	abs := driftSec
	if abs < 0 {
		abs = -abs
	}
	res := Result{Server: used, NetTime: netTime, Before: before, After: before, DriftSec: driftSec}
	setClockAnchor(netTime) // 拿到可信 NTP 时间即刷新锚点(无论是否需要拨钟), 供 guardClock 纠偏
	if time.Duration(abs)*time.Second <= threshold {
		return res, false, nil // 时间已正常, 不动时钟
	}
	if err := SetClock(netTime); err != nil {
		return res, false, fmt.Errorf("设置系统时钟失败: %w", err)
	}
	res.TZErr = ApplyTimezone()
	res.After = time.Now().UTC()
	return res, true, nil
}

