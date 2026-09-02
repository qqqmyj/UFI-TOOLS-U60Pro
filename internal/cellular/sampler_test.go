package cellular

import (
	"testing"
	"time"
)

// mockStore 模拟存储，用于测试
type mockStore struct {
	recentSamples []Sample
	dailyData     map[string]int64
	addRecentErr  error
	saveDailyErr  error
}

func (m *mockStore) CellularLoadRecent() ([]Sample, error) {
	return m.recentSamples, nil
}

func (m *mockStore) CellularAddRecent(ts int64, total int64) error {
	if m.addRecentErr != nil {
		return m.addRecentErr
	}
	m.recentSamples = append(m.recentSamples, Sample{TS: ts, Total: total})
	return nil
}

func (m *mockStore) CellularTrimRecent(maxCount int) error {
	if len(m.recentSamples) > maxCount {
		m.recentSamples = m.recentSamples[len(m.recentSamples)-maxCount:]
	}
	return nil
}

func (m *mockStore) CellularLoadDaily() (map[string]int64, error) {
	return m.dailyData, nil
}

func (m *mockStore) CellularSaveDaily(date string, total int64) error {
	if m.saveDailyErr != nil {
		return m.saveDailyErr
	}
	if m.dailyData == nil {
		m.dailyData = make(map[string]int64)
	}
	// 只在新值更大时更新（模拟修复后的行为）
	if cur, ok := m.dailyData[date]; !ok || total > cur {
		m.dailyData[date] = total
	}
	return nil
}

func (m *mockStore) CellularTrimDaily(maxDays int) error {
	return nil
}

// mockCounter 模拟流量计数器
type mockCounter struct {
	value int64
}

func (m *mockCounter) TotalCellularBytes() int64 {
	return m.value
}

// TestSamplerEmptySliceProtection 测试空切片保护
func TestSamplerEmptySliceProtection(t *testing.T) {
	store := &mockStore{
		recentSamples: []Sample{},
		dailyData:     make(map[string]int64),
	}
	counter := &mockCounter{value: 0}

	sampler, err := New(store, counter, 1*time.Second)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	// 触发 tick，counter 返回 0，不应该 panic
	sampler.tick(time.Now())

	// 验证没有添加任何数据
	if len(store.recentSamples) != 0 {
		t.Errorf("Expected 0 samples, got %d", len(store.recentSamples))
	}
}

// TestSamplerBasicFlow 测试基本流程
func TestSamplerBasicFlow(t *testing.T) {
	store := &mockStore{
		recentSamples: []Sample{},
		dailyData:     make(map[string]int64),
	}
	counter := &mockCounter{value: 1000000} // 1MB

	sampler, err := New(store, counter, 1*time.Second)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	now := time.Now()
	sampler.tick(now)

	// 验证数据已保存
	if len(store.recentSamples) != 1 {
		t.Errorf("Expected 1 sample, got %d", len(store.recentSamples))
	}

	date := now.Format("2006-01-02")
	if total, ok := store.dailyData[date]; !ok {
		t.Errorf("Expected daily data for %s", date)
	} else if total != 1000000 {
		t.Errorf("Expected total 1000000, got %d", total)
	}
}

// TestSamplerCounterReset 测试计数器重置（modem 重启）
func TestSamplerCounterReset(t *testing.T) {
	store := &mockStore{
		recentSamples: []Sample{},
		dailyData:     make(map[string]int64),
	}
	counter := &mockCounter{value: 5000000} // 5MB

	sampler, err := New(store, counter, 1*time.Second)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	now := time.Now()
	sampler.tick(now)

	// 模拟 modem 重启，计数器重置
	counter.value = 1000000 // 降到 1MB
	sampler.tick(now.Add(5 * time.Minute))

	// 验证新值也被记录（不应该被过滤）
	if len(store.recentSamples) != 2 {
		t.Errorf("Expected 2 samples, got %d", len(store.recentSamples))
	}

	date := now.Format("2006-01-02")
	// daily 应该保留较大值（5MB），不被 1MB 覆盖
	if total, ok := store.dailyData[date]; !ok {
		t.Errorf("Expected daily data for %s", date)
	} else if total != 5000000 {
		t.Errorf("Expected total 5000000 (max), got %d", total)
	}
}

// TestDailyUsageCalculation 测试每日用量计算
func TestDailyUsageCalculation(t *testing.T) {
	store := &mockStore{
		recentSamples: []Sample{},
		dailyData: map[string]int64{
			"2026-06-01": 1000000,
			"2026-06-02": 3000000,
			"2026-06-03": 5000000,
		},
	}
	counter := &mockCounter{value: 0}

	sampler, err := New(store, counter, 1*time.Second)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.Local)
	end := time.Date(2026, 6, 3, 23, 59, 59, 0, time.Local)

	usage := sampler.DailyUsage(start, end)

	if len(usage) != 3 {
		t.Fatalf("Expected 3 days, got %d", len(usage))
	}

	// 2026-06-01: 无前一天数据，应该是 0
	if usage[0].Bytes != 0 {
		t.Errorf("Day 1: expected 0, got %d", usage[0].Bytes)
	}

	// 2026-06-02: 3000000 - 1000000 = 2000000
	if usage[1].Bytes != 2000000 {
		t.Errorf("Day 2: expected 2000000, got %d", usage[1].Bytes)
	}

	// 2026-06-03: 5000000 - 3000000 = 2000000
	if usage[2].Bytes != 2000000 {
		t.Errorf("Day 3: expected 2000000, got %d", usage[2].Bytes)
	}
}
