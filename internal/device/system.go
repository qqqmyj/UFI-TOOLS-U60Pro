// system.go — 来自 /proc 与 /sys 的系统级指标采集。
//
// 全部使用标准库读取文件，避免引入 gopsutil 依赖。
// 非 Linux 环境下函数返回零值/空 map，调用方仍可正常工作。
package device

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/shell"
)

// CPUSample 是 /proc/stat 的一次采样（仅汇总行）。
type CPUSample struct {
	User, Nice, System, Idle, IOWait, IRQ, SoftIRQ, Steal uint64
}

// CPUSamples 是一次完整的 /proc/stat 采样：汇总 + 每核。
//
// PerCore 切片按 cpu0..cpuN 顺序排列；某些核心可能离线/不存在，对应位置仍占位
// 但取不到值（与 sysfs 不同，/proc/stat 的 cpuN 行直接对应所有曾经在线的核心）。
type CPUSamples struct {
	Aggregate CPUSample
	PerCore   []CPUSample
}

const cpuStatScanBufferSize = 4096

var cpuStatScanBufferPool = sync.Pool{
	New: func() any { return new([cpuStatScanBufferSize]byte) },
}

// ReadCPUSample 读取一次 /proc/stat 的 "cpu " 汇总行。
func ReadCPUSample() (CPUSample, error) {
	s, err := ReadCPUSamples()
	return s.Aggregate, err
}

// ReadCPUSamples 一次性读取 /proc/stat 中的汇总行与每核行。
//
// /proc/stat 头部形如：
//
//	cpu  100 0 50 ...
//	cpu0 25  0 10 ...
//	cpu1 25  0 12 ...
//
// "cpu " 是所有核心汇总，"cpuN" 是单核。这里两者一次扫描完成,避免分别调用。
func ReadCPUSamples() (CPUSamples, error) {
	var out CPUSamples
	if runtime.GOOS != "linux" {
		return out, nil
	}
	f, err := os.Open("/proc/stat")
	if err != nil {
		return out, err
	}
	defer f.Close()

	out.PerCore = make([]CPUSample, 0, runtime.NumCPU())
	scan := bufio.NewScanner(f)
	scanBuffer := cpuStatScanBufferPool.Get().(*[cpuStatScanBufferSize]byte)
	defer cpuStatScanBufferPool.Put(scanBuffer)
	scan.Buffer(scanBuffer[:], len(scanBuffer))
	for scan.Scan() {
		sample, kind := parseCPUSampleLine(scan.Bytes())
		switch kind {
		case 1:
			out.Aggregate = sample
		case 2:
			out.PerCore = append(out.PerCore, sample)
		default:
			// /proc/stat 的 CPU 行位于文件开头；遇到 intr/ctxt 后无需继续扫描。
			return out, nil
		}
	}
	return out, scan.Err()
}

func parseCPUSampleLine(line []byte) (CPUSample, int) {
	var sample CPUSample
	if len(line) < 4 || line[0] != 'c' || line[1] != 'p' || line[2] != 'u' {
		return sample, 0
	}

	i := 3
	kind := 1 // cpu 汇总行
	if !isCPUStatSpace(line[i]) {
		kind = 2 // cpuN 单核行
		start := i
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i == start || (i < len(line) && !isCPUStatSpace(line[i])) {
			return sample, 0
		}
	}

	var values [8]uint64
	for field := 0; field < len(values); field++ {
		for i < len(line) && isCPUStatSpace(line[i]) {
			i++
		}
		if i >= len(line) || line[i] < '0' || line[i] > '9' {
			break
		}
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			values[field] = values[field]*10 + uint64(line[i]-'0')
			i++
		}
	}
	sample = CPUSample{
		User: values[0], Nice: values[1], System: values[2], Idle: values[3],
		IOWait: values[4], IRQ: values[5], SoftIRQ: values[6], Steal: values[7],
	}
	return sample, kind
}

func isCPUStatSpace(b byte) bool {
	return b == ' ' || b == '\t'
}

// cpuUsage 计算两次采样间的占用率(0~100)。total-idle 之差除以 total 之差。
func cpuUsage(a, b CPUSample) float64 {
	totalA := a.User + a.Nice + a.System + a.Idle + a.IOWait + a.IRQ + a.SoftIRQ + a.Steal
	totalB := b.User + b.Nice + b.System + b.Idle + b.IOWait + b.IRQ + b.SoftIRQ + b.Steal
	idleA := a.Idle + a.IOWait
	idleB := b.Idle + b.IOWait
	if totalB <= totalA {
		return 0
	}
	dt := totalB - totalA
	di := idleB - idleA
	if di > dt {
		return 0
	}
	return float64(dt-di) * 100.0 / float64(dt)
}

func cpuSampleTotal(s CPUSample) uint64 {
	return s.User + s.Nice + s.System + s.Idle + s.IOWait + s.IRQ + s.SoftIRQ + s.Steal
}

func cpuUsageBetween(a, b CPUSamples) (total float64, perCore []float64) {
	total = cpuUsage(a.Aggregate, b.Aggregate)
	n := len(a.PerCore)
	if len(b.PerCore) < n {
		n = len(b.PerCore)
	}
	perCore = make([]float64, n)
	for i := 0; i < n; i++ {
		perCore[i] = cpuUsage(a.PerCore[i], b.PerCore[i])
	}
	return total, perCore
}

type cpuUsageSampler struct {
	mu       sync.Mutex
	previous CPUSamples
	ready    bool
}

func (s *cpuUsageSampler) sample(current CPUSamples) (total float64, perCore []float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.ready {
		s.previous = current
		s.ready = true
		return 0, make([]float64, len(current.PerCore))
	}

	// 两个并发请求可能落在同一个内核 tick；此时保留旧计数，供下一次有效采样使用。
	if cpuSampleTotal(current.Aggregate) <= cpuSampleTotal(s.previous.Aggregate) {
		return 0, make([]float64, len(current.PerCore))
	}

	previous := s.previous
	s.previous = current
	return cpuUsageBetween(previous, current)
}

var realtimeCPUUsageSampler cpuUsageSampler

// CPUUsageSinceLastSample 读取一次 /proc/stat，并与上一次原始计数计算实时占用率。
// 它不缓存占用率结果，也不等待固定采样窗口，因此不会给 HTTP 请求增加同步 sleep。
func CPUUsageSinceLastSample() (total float64, perCore []float64) {
	current, err := ReadCPUSamples()
	if err != nil {
		return 0, nil
	}
	return realtimeCPUUsageSampler.sample(current)
}

// CPUUsagePercent 两次采样间的 CPU 占用率（百分比，0~100）。
// duration 推荐 200ms~1s。
func CPUUsagePercent(duration time.Duration) float64 {
	total, _ := CPUUsageSnapshot(duration)
	return total
}

// CPUUsageSnapshot 一次 duration 间隔的采样,返回**总**与**每核**占用率。
//
// 复用同一对前后采样,避免 handlers 端为了分别拿总值/每核值各阻塞 200ms。
// perCore 索引对应 cpu0..cpuN;若 /proc/stat 不可读则返回空切片。
func CPUUsageSnapshot(duration time.Duration) (total float64, perCore []float64) {
	a, err := ReadCPUSamples()
	if err != nil {
		return 0, nil
	}
	time.Sleep(duration)
	b, err := ReadCPUSamples()
	if err != nil {
		return 0, nil
	}
	return cpuUsageBetween(a, b)
}

// MemInfo 是 /proc/meminfo 的关键字段（单位：KB）。
type MemInfo struct {
	Total, Free, Available, Buffers, Cached, SwapTotal, SwapFree uint64
}

// ReadMemInfo 解析 /proc/meminfo。
func ReadMemInfo() (MemInfo, error) {
	var m MemInfo
	if runtime.GOOS != "linux" {
		return m, nil
	}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return m, err
	}
	defer f.Close()

	pickers := map[string]*uint64{
		"MemTotal:":     &m.Total,
		"MemFree:":      &m.Free,
		"MemAvailable:": &m.Available,
		"Buffers:":      &m.Buffers,
		"Cached:":       &m.Cached,
		"SwapTotal:":    &m.SwapTotal,
		"SwapFree:":     &m.SwapFree,
	}
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := scan.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if dst, ok := pickers[fields[0]]; ok {
			v, _ := strconv.ParseUint(fields[1], 10, 64)
			*dst = v
		}
	}
	return m, scan.Err()
}

// MemUsagePercent 已用内存占总内存比（不含 buffer/cache）。
func MemUsagePercent() float64 {
	m, err := ReadMemInfo()
	if err != nil || m.Total == 0 {
		return 0
	}
	used := m.Total - m.Available
	return float64(used) * 100.0 / float64(m.Total)
}

// CPUFreqs 读取每个 CPU 的当前频率（kHz）。
// 顺序按 cpu0..cpuN，缺失或不可读的位置返回 0。
func CPUFreqs() []uint64 {
	if runtime.GOOS != "linux" {
		return nil
	}
	var out []uint64
	for i := 0; ; i++ {
		path := "/sys/devices/system/cpu/cpu" + strconv.Itoa(i) + "/cpufreq/scaling_cur_freq"
		buf, err := os.ReadFile(path)
		if err != nil {
			break
		}
		v, _ := strconv.ParseUint(strings.TrimSpace(string(buf)), 10, 64)
		out = append(out, v)
	}
	return out
}

// CoreFreq 单核心的当前/最大频率(MHz)。
//
// 与 CPUFreqs 不同:
//   - CPUFreqs 只返回当前频率,单位 kHz;
//   - CoreFreq 同时给出当前 + 最大,单位 MHz —— 与前端 charts.js cpuFreqInfo
//     的 `cpu0.cur` / `cpu0.max` 字段对齐(原 Kotlin DeviceInfo.kt 把 kHz/1000)。
type CoreFreq struct {
	Cur uint64 // 当前频率(MHz)
	Max uint64 // 最大频率(MHz)
}

// CPUFreqInfo 读取每个 CPU 的当前与最大频率,单位 MHz。
// 顺序按 cpu0..cpuN,缺失或不可读时该位置字段为 0。
func CPUFreqInfo() []CoreFreq {
	if runtime.GOOS != "linux" {
		return nil
	}
	var out []CoreFreq
	for i := 0; ; i++ {
		base := "/sys/devices/system/cpu/cpu" + strconv.Itoa(i) + "/cpufreq/"
		curBuf, err := os.ReadFile(base + "scaling_cur_freq")
		if err != nil {
			break
		}
		cur, _ := strconv.ParseUint(strings.TrimSpace(string(curBuf)), 10, 64)
		var max uint64
		if mBuf, err := os.ReadFile(base + "cpuinfo_max_freq"); err == nil {
			max, _ = strconv.ParseUint(strings.TrimSpace(string(mBuf)), 10, 64)
		}
		out = append(out, CoreFreq{Cur: cur / 1000, Max: max / 1000})
	}
	return out
}

// rmnetIfaces 保留命名是为了少改 grep,实际作为**最后兜底**(modem 视角接口)。
// 现实里优先级最高的是 br-lan(路由器视角),原因见 readRmnetBytes 注释。
var rmnetIfaces = []string{"rmnet_data0", "rmnet_ipa0"}

// readRmnetBytes 返回**用户视角**的累计 (rx, tx) 字节。
//
// 接口选择优先级:
//  1. br-lan         路由器 LAN 桥接,所有 wlan/eth 客户端流量必经,IPA 加速也不会
//     绕过它(IPA 卸载只发生在 modem-host 那一段)。br-lan 视角下:
//     TX 字节 = 路由器发给客户端 = 用户**下载**
//     RX 字节 = 客户端发出去的   = 用户**上传**
//     因此用 (br-lan.TX, br-lan.RX) 当 (userRx, userTx)。
//  2. wlan0 + wlan2  br-lan 不存在/读失败时,聚合 WiFi 接口(语义同 br-lan,TX=下行)。
//  3. rmnet_data0 + rmnet_ipa0  最后兜底(modem 视角:RX=下载),
//     实测在 U60Pro 上 IPA fast-path 会让计数器**批量异步**刷新,
//     速率会比真实值低很多 —— 用户曾看到"下载几百 KB/s,页面显示几 B/s"。
//
// 任一接口 read 失败跳过;全部失败返回 (0, 0)。
func readRmnetBytes() (rx, tx uint64) {
	if runtime.GOOS != "linux" {
		return 0, 0
	}
	// (1) br-lan:首选,语义互换(TX→userRx, RX→userTx)。
	if rb, tb, ok := readIfaceBytes("br-lan"); ok {
		return tb, rb
	}
	// (2) wlan0 + wlan2 聚合;语义同 br-lan。
	var rxSum, txSum uint64
	hit := false
	for _, iface := range []string{"wlan0", "wlan2"} {
		if rb, tb, ok := readIfaceBytes(iface); ok {
			rxSum += rb
			txSum += tb
			hit = true
		}
	}
	if hit {
		return txSum, rxSum
	}
	// (3) rmnet 兜底:modem 视角,**不互换**(RX=用户下载)。
	for _, iface := range rmnetIfaces {
		if rb, tb, ok := readIfaceBytes(iface); ok {
			rxSum += rb
			txSum += tb
		}
	}
	return rxSum, txSum
}

// readIfaceBytes 读 /sys/class/net/<iface>/statistics/{rx,tx}_bytes。
// 返回 ok=false 表示接口不存在或两个文件至少一个读失败。
func readIfaceBytes(iface string) (rx, tx uint64, ok bool) {
	base := "/sys/class/net/" + iface + "/statistics/"
	rb, err1 := os.ReadFile(base + "rx_bytes")
	tb, err2 := os.ReadFile(base + "tx_bytes")
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	rx, _ = strconv.ParseUint(strings.TrimSpace(string(rb)), 10, 64)
	tx, _ = strconv.ParseUint(strings.TrimSpace(string(tb)), 10, 64)
	return rx, tx, true
}

// NetThroughput 返回最近 ~16s 内 rmnet 接口的平均上下行速率(bytes/秒)。
//
// 实现:首次调用启动一个后台 goroutine,每 1 秒采样一次 rmnet 字节计数,
// 维护 16 个样本的 ring buffer;当前速率 = (newest-oldest)/elapsed_seconds。
// duration 参数保留是为了不破坏调用方签名,实际不再阻塞 sleep。
//
// 为什么不能即时采样:U60Pro 是 Qualcomm SDX75,modem-host 之间的 rmnet 走
// IPA(IP Accelerator) 硬件加速,字节计数器是**批量异步刷新**的。<1s 间隔采样
// 在 IPA batch 间隔里会拿到 delta=0,刚好碰上 batch 时又跳出一个大值,
// 计算成 bytes/秒就是用户看到的"下载几百 KB/s 但页面只显示几 B/s"。
// 16 秒滚动窗口跨越多次 batch,得到平滑的真实速率(参考 zte-agent system.rs)。
func NetThroughput(_ time.Duration) (rxBps, txBps float64) {
	speedOnce.Do(func() {
		if runtime.GOOS == "linux" {
			go speedShared.runLoop()
		}
	})
	return speedShared.snapshot()
}

const speedRingSize = 16 // 16 个样本 × 1s 采样 = 16s 平滑窗口

type netSample struct {
	rx, tx uint64
	when   time.Time
}

type speedState struct {
	mu   sync.Mutex
	ring []netSample
}

var (
	speedOnce   sync.Once
	speedShared = &speedState{}
)

func (s *speedState) snapshot() (rxBps, txBps float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.ring)
	if n < 2 {
		return 0, 0
	}
	oldest, newest := s.ring[0], s.ring[n-1]
	elapsed := newest.when.Sub(oldest.when).Seconds()
	if elapsed <= 0 {
		return 0, 0
	}
	if newest.rx >= oldest.rx {
		rxBps = float64(newest.rx-oldest.rx) / elapsed
	}
	if newest.tx >= oldest.tx {
		txBps = float64(newest.tx-oldest.tx) / elapsed
	}
	return rxBps, txBps
}

func (s *speedState) sampleNow() {
	rx, tx := readRmnetBytes()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ring) >= speedRingSize {
		// 丢最老的;为了避免 O(n) 拷贝可以用环形索引,
		// 但 ringSize=16,每秒一次,代价可忽略。
		s.ring = s.ring[1:]
	}
	s.ring = append(s.ring, netSample{rx: rx, tx: tx, when: time.Now()})
}

func (s *speedState) runLoop() {
	s.sampleNow() // 立即采一次,缩短首屏空白
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		s.sampleNow()
	}
}

// ThermalZone 单个热区一次读数。
type ThermalZone struct {
	Type      string `json:"type"`
	TempMilli int64  `json:"temp"`
}

// ReadThermalZones 扫描 /sys/class/thermal/thermal_zone*，返回每个区类型与温度（千分之一摄氏度）。
// 同时返回检测到的最大温度（千分之一摄氏度）。
// 过滤无效温度：低于 -40°C 或等于 0°C 的数据视为无效。
func ReadThermalZones() ([]ThermalZone, int64) {
	if runtime.GOOS != "linux" {
		return nil, 0
	}
	entries, err := filepath.Glob("/sys/class/thermal/thermal_zone*")
	if err != nil {
		return nil, 0
	}
	var zones []ThermalZone
	var maxT int64
	for _, dir := range entries {
		t, err1 := os.ReadFile(filepath.Join(dir, "temp"))
		typ, err2 := os.ReadFile(filepath.Join(dir, "type"))
		if err1 != nil || err2 != nil {
			continue
		}
		temp, _ := strconv.ParseInt(strings.TrimSpace(string(t)), 10, 64)

		// 过滤无效温度：低于 -40°C (-40000) 或等于 0°C
		if temp <= -40000 || temp == 0 {
			continue
		}

		zones = append(zones, ThermalZone{
			Type:      strings.TrimSpace(string(typ)),
			TempMilli: temp,
		})
		if temp > maxT {
			maxT = temp
		}
	}
	return zones, maxT
}

// NetConnCount /proc/net/{tcp,tcp6,udp,udp6,unix} 行数（去掉首行）。
type NetConnCount struct {
	TCP       int `json:"tcp"`
	TCPActive int `json:"tcp_active"` // 状态 01 = ESTABLISHED
	TCPOther  int `json:"tcp_other"`
	TCP6      int `json:"tcp6"`
	UDP       int `json:"udp"`
	UDP6      int `json:"udp6"`
	Unix      int `json:"unix"`
}

// ReadNetConnCount 解析 /proc/net 下的连接表，给 /api/connInfo 用。
func ReadNetConnCount() NetConnCount {
	var c NetConnCount
	if runtime.GOOS != "linux" {
		return c
	}
	tcp, tcpActive := countTCPLines("/proc/net/tcp")
	c.TCP = tcp
	c.TCPActive = tcpActive
	c.TCPOther = tcp - tcpActive

	c.TCP6, _ = countTCPLines("/proc/net/tcp6")
	c.UDP = countLines("/proc/net/udp")
	c.UDP6 = countLines("/proc/net/udp6")
	c.Unix = countLines("/proc/net/unix")
	return c
}

func countLines(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	cnt := -1 // 跳过表头
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		cnt++
	}
	if cnt < 0 {
		return 0
	}
	return cnt
}

// countTCPLines 同 countLines，但额外统计 state==01（ESTABLISHED）的连接数。
func countTCPLines(path string) (total int, active int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	first := true
	for scan.Scan() {
		if first {
			first = false
			continue
		}
		total++
		// /proc/net/tcp 列：sl local_address rem_address st ...
		fields := strings.Fields(scan.Text())
		if len(fields) >= 4 && fields[3] == "01" {
			active++
		}
	}
	return
}

// DiskUsage df -h / 输出的 total/used/avail（字符串形式，保留单位）。
// DiskUsage 单位:**字节**。
// 前端 charts.js / main.js 用 formatBytes() 渲染,期望的就是字节整数;
// 直接传 df -h 的人类可读字符串("1.5G") 会让 formatBytes 拿到 NaN。
type DiskUsage struct {
	Total, Used, Available uint64
}

// ReadDiskUsage 返回设备主存储空间(/data 用户数据分区)的 total/used/avail(字节)。
//
// 取 /data: 这是 vendor 划的用户数据分区, 也是本工具/插件/文件实际落盘处, 即用户感知的
// "设备存储"。根目录是只读 squashfs+overlay(几百 MB), 不代表设备存储, 故不取 /。
// 按 /data > /overlay > / 顺序取第一个可用的, 不再用"取 Total 最大"的旧策略(会误选根)。
// 全部失败或非 Linux 时返回零值。
func ReadDiskUsage() DiskUsage {
	if !shell.IsLinuxHost() {
		return DiskUsage{}
	}
	for _, mount := range []string{"/data", "/overlay", "/"} {
		if d, ok := dfAt(mount); ok && d.Total > 0 {
			return d
		}
	}
	return DiskUsage{}
}

// dfAt 执行 df -k <mount> 并解析结果,失败返回 (zero, false)。
func dfAt(mount string) (DiskUsage, bool) {
	var d DiskUsage
	out, err := shell.Run(context.Background(), 5*time.Second, "df", "-k", mount)
	if err != nil {
		return d, false
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) < 2 {
		return d, false
	}
	// busybox df 在设备名较长(如 /dev/block/mmcblk0p68)时会把数据折到下一行, 表头之后
	// 只剩一个设备名字段。把表头之后的所有字段拍平再解析, 兼容折行与不折行两种输出。
	var fields []string
	for _, ln := range lines[1:] {
		fields = append(fields, strings.Fields(ln)...)
	}
	if len(fields) < 4 {
		return d, false
	}
	totalKB, _ := strconv.ParseUint(fields[1], 10, 64)
	usedKB, _ := strconv.ParseUint(fields[2], 10, 64)
	availKB, _ := strconv.ParseUint(fields[3], 10, 64)
	d.Total = totalKB * 1024
	d.Used = usedKB * 1024
	d.Available = availKB * 1024
	return d, true
}

// BatteryReading 来自 /sys/class/power_supply/battery 的常用字段。
type BatteryReading struct {
	Capacity    int `json:"capacity"`
	CurrentUA   int `json:"current_ua"`
	VoltageUV   int `json:"voltage_uv"`
	Temperature int `json:"temperature"`
}

// ReadBattery 优先从 /sys/class/power_supply/battery 读，缺失则尝试 BAT0。
func ReadBattery() BatteryReading {
	var b BatteryReading
	if runtime.GOOS != "linux" {
		return b
	}
	bases := []string{
		"/sys/class/power_supply/battery",
		"/sys/class/power_supply/BAT0",
		"/sys/class/power_supply/bms",
	}
	for _, base := range bases {
		if _, err := os.Stat(base); err != nil {
			continue
		}
		b.Capacity = readIntFile(filepath.Join(base, "capacity"))
		b.CurrentUA = readIntFile(filepath.Join(base, "current_now"))
		b.VoltageUV = readIntFile(filepath.Join(base, "voltage_now"))
		b.Temperature = readIntFile(filepath.Join(base, "temp"))
		return b
	}
	return b
}

func readIntFile(path string) int {
	buf, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	v, _ := strconv.Atoi(strings.TrimSpace(string(buf)))
	return v
}

// 充电状态码。与内核 /sys/class/power_supply/*/status 的语义对应:
//
//	ChargeNA(-1)         读不到任何状态(屏上 N/A)
//	ChargeDischarging(0) Discharging 放电中
//	ChargeCharging(1)    Charging 充电中
//	ChargeFull(2)        Full 已充满
//	ChargeNotCharging(3) Not charging 插着但没在充
//	ChargeUnknown(4)     Unknown
const (
	ChargeNA          = -1
	ChargeDischarging = 0
	ChargeCharging    = 1
	ChargeFull        = 2
	ChargeNotCharging = 3
	ChargeUnknown     = 4
)

// ReadChargeState 返回当前充电状态码(见上面常量)。轮询式: 每次重新读文件, 反映"此刻"的状态。
//
// 第一来源: 电池 status 文本节点(内核给一个词, 只看首字母即可区分 C/D/F/N/U)。
// 兜底来源: status 都读不到时, 退读充电口 online(任一为 1 即当作充电中)。
// 两者都没有 → ChargeNA。
func ReadChargeState() int {
	if runtime.GOOS != "linux" {
		return ChargeNA
	}
	// 第一来源: status 文本节点
	for _, p := range []string{
		"/sys/class/power_supply/battery/status",
		"/sys/class/power_supply/Battery/status",
		"/sys/class/power_supply/bms/status",
	} {
		buf, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(string(buf))
		if s == "" {
			continue
		}
		switch s[0] {
		case 'C', 'c':
			return ChargeCharging
		case 'F', 'f':
			return ChargeFull
		case 'N', 'n':
			return ChargeNotCharging
		case 'D', 'd':
			return ChargeDischarging
		case 'U', 'u':
			return ChargeUnknown
		}
		// 无法识别的词: 继续尝试下一个节点
	}
	// 兜底来源: 充电口 online == 1 即当作充电中
	for _, p := range []string{
		"/sys/class/power_supply/usb/online",
		"/sys/class/power_supply/ac/online",
	} {
		buf, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(buf)) == "1" {
			return ChargeCharging
		}
	}
	return ChargeNA
}
