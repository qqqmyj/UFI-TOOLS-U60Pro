// Package cellular 维护蜂窝流量历史。
//
// 设计:
//   - 后台 goroutine 每 5 分钟从 device.Collector.DataUsage() 取一次"自启动累计字节数"
//     (total_rx_bytes+total_tx_bytes; 这是单调递增计数器, 不会因月度结算清零);
//   - 实时样本存 ring buffer (最近 288 条 = 24h), 用于 mills-range 精细查询;
//   - 按日聚合存 daily map (最长 retentionDays=180 天), 用于 date-range 跨日查询;
//   - 通过 CellularStore 接口持久化到 SQLite 等存储后端, 重启不丢。
//
// 对计数器重置(modem 重启 / SIM 切换)的鲁棒性: 若发现 total 减小, 当前样本视为新起点,
// 不会产生负值;当日差值上限封顶为当前样本本身。
package cellular

import (
	"log"
	"sort"
	"sync"
	"time"
)

const (
	defaultSampleInterval = 5 * time.Minute
	maxRecentSamples      = 288 // 24h * 60min / 5min
	maxDailyRetention     = 180
)

// Sample 单次采样: ts 是 unix 秒, total 是 rx+tx 累计字节。
type Sample struct {
	TS    int64 `json:"ts"`
	Total int64 `json:"total"`
}

// Counter 是采样器对外暴露的"取当前累计字节数"接口, 便于测试 mock。
type Counter interface {
	TotalCellularBytes() int64
}

// CellularStore 蜂窝流量历史存储接口, 支持 SQLite 等持久化后端。
type CellularStore interface {
	CellularLoadRecent() ([]Sample, error)
	CellularAddRecent(ts int64, total int64) error
	CellularTrimRecent(maxCount int) error
	CellularLoadDaily() (map[string]int64, error)
	CellularSaveDaily(date string, total int64) error
	CellularTrimDaily(maxDays int) error
}

// Sampler 蜂窝流量历史采样器, 线程安全。
type Sampler struct {
	store    CellularStore
	mu       sync.RWMutex
	recent   []Sample
	daily    map[string]int64 // date "YYYY-MM-DD" -> max total seen
	counter  Counter
	interval time.Duration
	// clockReady 判定系统时钟是否可信(开机校时已完成)。nil=始终可信(测试/默认)。
	// 未就绪时跳过采样, 避免开机校时前的错误时间把流量记到错误日期。set-once, 在 Run 前设置。
	clockReady func() bool
}

// SetClockReady 注入"系统时钟是否可信"的判定。开机 NTP 校时完成前时钟可能是 RTC/固件遗留
// 的错误时间(甚至 +8h), 此时按日期分桶会破坏当日流量与历史; 未就绪则跳过整次采样。
// 必须在 Run 之前调用一次(set-once, 无需加锁)。
func (s *Sampler) SetClockReady(fn func() bool) { s.clockReady = fn }

// New 构造 Sampler; store 为蜂窝历史存储后端, 失败仅当 store 读取出错。
// interval=0 时使用 defaultSampleInterval (5min)。
func New(store CellularStore, counter Counter, interval time.Duration) (*Sampler, error) {
	if interval <= 0 {
		interval = defaultSampleInterval
	}
	s := &Sampler{
		store:    store,
		recent:   make([]Sample, 0, maxRecentSamples),
		daily:    make(map[string]int64),
		counter:  counter,
		interval: interval,
	}
	if store != nil {
		if err := s.loadFromStore(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Run 启动采样循环, 直到 stop 关闭。一般在 main 里 go s.Run(stopCh) 起。
//
// 立即先采一次, 之后按 interval 周期。失败采样 (counter 返回 0 或负) 跳过, 不污染历史。
func (s *Sampler) Run(stop <-chan struct{}) {
	s.tick(time.Now())
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			s.tick(now)
		}
	}
}

// tick 内部, 也对外暴露给测试。
func (s *Sampler) tick(now time.Time) {
	if s.counter == nil {
		return
	}
	// 时钟未就绪(开机校时前可能是错误时间)时跳过: 避免把流量记到错误日期, 破坏当日流量与历史。
	if s.clockReady != nil && !s.clockReady() {
		return
	}
	total := s.counter.TotalCellularBytes()
	if total <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recent = append(s.recent, Sample{TS: now.Unix(), Total: total})
	if len(s.recent) > maxRecentSamples {
		s.recent = s.recent[len(s.recent)-maxRecentSamples:]
	}
	date := now.Format("2006-01-02")
	if cur, ok := s.daily[date]; !ok || total > cur {
		s.daily[date] = total
	}
	// 旧日清理 (超过 retention)
	if len(s.daily) > maxDailyRetention {
		keys := make([]string, 0, len(s.daily))
		for k := range s.daily {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i := 0; i < len(keys)-maxDailyRetention; i++ {
			delete(s.daily, keys[i])
		}
	}
	if err := s.saveToStore(); err != nil {
		log.Printf("[cellular] saveToStore failed: %v", err)
	}
}

// loadFromStore 从存储后端加载历史数据。调用方必须持锁。
func (s *Sampler) loadFromStore() error {
	recent, err := s.store.CellularLoadRecent()
	if err != nil {
		return err
	}
	s.recent = recent
	daily, err := s.store.CellularLoadDaily()
	if err != nil {
		return err
	}
	s.daily = daily
	return nil
}

// saveToStore 将当前数据写入存储后端。调用方必须持锁。
func (s *Sampler) saveToStore() error {
	if s.store == nil {
		return nil
	}
	// 防止空切片访问
	if len(s.recent) == 0 {
		return nil
	}
	lastSample := s.recent[len(s.recent)-1]
	if err := s.store.CellularAddRecent(lastSample.TS, lastSample.Total); err != nil {
		return err
	}
	if err := s.store.CellularTrimRecent(maxRecentSamples); err != nil {
		return err
	}
	date := time.Unix(lastSample.TS, 0).Format("2006-01-02")
	if cur, ok := s.daily[date]; ok {
		if err := s.store.CellularSaveDaily(date, cur); err != nil {
			return err
		}
	}
	if err := s.store.CellularTrimDaily(maxDailyRetention); err != nil {
		return err
	}
	return nil
}

// DailyUsage 计算 [start,end] 日历区间每天的用量 (按"次日 total - 当日 total"差分);
// 缺数据的日子返回 0。结果按日期升序。
func (s *Sampler) DailyUsage(start, end time.Time) []DateUsage {
	if end.Before(start) {
		start, end = end, start
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []DateUsage{}
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	endDay := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, end.Location())
	for !day.After(endDay) {
		cur := day.Format("2006-01-02")
		prev := day.AddDate(0, 0, -1).Format("2006-01-02")
		curTotal := s.daily[cur]
		prevTotal := s.daily[prev]
		var bytes int64
		if curTotal > 0 && prevTotal > 0 && curTotal >= prevTotal {
			bytes = curTotal - prevTotal
		} else if curTotal > 0 && prevTotal == 0 {
			// 当日有数据但前一天无 - 这是 cellular_history 起点;不报"全天用量"避免误导。
			bytes = 0
		} else if curTotal > 0 && prevTotal > curTotal {
			// 计数器重置 (modem 重启); 当日只算从 0 起的增量, 即 curTotal 本身。
			bytes = curTotal
		}
		out = append(out, DateUsage{Date: cur, Bytes: bytes})
		day = day.AddDate(0, 0, 1)
		if len(out) > 366 {
			break
		}
	}
	return out
}

// RangeUsage 计算 [startMs,endMs] 区间总用量 (按最近样本差分)。
// 区间内最早样本 first, 最晚样本 last; usage = last.Total - first.Total。
// 计数器重置情况下视为 last.Total (从 0 累)。无样本返回 0。
func (s *Sampler) RangeUsage(start, end time.Time) int64 {
	if end.Before(start) {
		start, end = end, start
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	startU, endU := start.Unix(), end.Unix()
	var first, last *Sample
	for i := range s.recent {
		sp := s.recent[i]
		if sp.TS < startU || sp.TS > endU {
			continue
		}
		if first == nil {
			first = &s.recent[i]
		}
		last = &s.recent[i]
	}
	if first == nil || last == nil {
		return 0
	}
	if last.Total >= first.Total {
		return last.Total - first.Total
	}
	return last.Total
}

// DateUsage 单日用量。
type DateUsage struct {
	Date  string
	Bytes int64
}
