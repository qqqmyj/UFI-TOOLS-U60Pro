// Package scheduler 是一个最小化的、与 UFI-TOOLS 前端 ScheduledTasksModal
// 对齐的定时任务调度器。
//
// 任务字段（与原 TaskSchedulerManager 一致）：
//
//	key                int64   - 任务创建时间戳，用于排序
//	id                 string  - 用户可读 ID（唯一）
//	time               string  - "HH:mm:ss" 或 "yyyy-MM-dd HH:mm:ss"
//	repeatDaily        bool    - 是否每天重复
//	actionMap          map     - 动作参数（goformId / Number / MessageBody / ...）
//	lastRunTimestamp   *int64  - 最近一次成功执行时间
//	hasTriggered       bool    - 一次性任务是否已经执行过
//
// 持久化：通过 SchedulerStore 接口（默认 SQLite）。
// 执行：goroutine + 1s ticker，命中时调用 ActionRunner 把 actionMap 翻译成动作。
package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// Task 一个定时任务。JSON 字段命名与前端一致。
type Task struct {
	Key              int64             `json:"key"`
	ID               string            `json:"id"`
	Time             string            `json:"time"`
	RepeatDaily      bool              `json:"repeatDaily"`
	ActionMap        map[string]string `json:"actionMap"`
	LastRunTimestamp *int64            `json:"lastRunTimestamp,omitempty"`
	HasTriggered     bool              `json:"hasTriggered"`
}

// SchedulerStore 持久化后端接口。
//
// 实现方负责将任务序列化存储（如 SQLite、JSON 文件等）。
type SchedulerStore interface {
	SchedulerLoad() ([]json.RawMessage, error)
	SchedulerSave(id string, data any) error
	SchedulerDelete(id string) error
}

// ActionRunner 把 actionMap 翻译为副作用。
//
// 业务层把 goform-style 的动作（如 REBOOT_DEVICE）映射到 device.Collector 调用。
// 这里只关心契约：执行成功返回 nil，失败返回 error；nil runner 表示空跑。
type ActionRunner interface {
	Run(ctx context.Context, action map[string]string) error
}

// Manager 调度器。线程安全。
type Manager struct {
	mu       sync.Mutex
	tasks    map[string]*Task
	store    SchedulerStore
	runner   ActionRunner
	tickRate time.Duration
}

// New 加载已有任务并构造调度器。
//
// tickRate<=0 时默认 1s。runner 可以为 nil（用于纯持久化测试）。
func New(store SchedulerStore, runner ActionRunner, tickRate time.Duration) (*Manager, error) {
	if tickRate <= 0 {
		tickRate = time.Second
	}
	m := &Manager{
		store:    store,
		tasks:    make(map[string]*Task),
		runner:   runner,
		tickRate: tickRate,
	}
	if err := m.load(); err != nil {
		return nil, fmt.Errorf("scheduler load: %w", err)
	}
	return m, nil
}

// Start 启动后台 ticker。多次调用产生多个 goroutine——调用方自行控制。
func (m *Manager) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(m.tickRate)
		defer t.Stop()
		log.Info("scheduler started", "tick", m.tickRate)
		for {
			select {
			case <-ctx.Done():
				log.Info("scheduler stopped")
				return
			case now := <-t.C:
				m.tick(ctx, now)
			}
		}
	}()
}

// AddTask 添加或覆盖任务。id 重复时更新原任务。
func (m *Manager) AddTask(id, timeSpec string, repeatDaily bool, action map[string]string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("scheduler: empty id")
	}
	if _, err := parseTaskTime(timeSpec, time.Now()); err != nil {
		return fmt.Errorf("scheduler: invalid time %q: %w", timeSpec, err)
	}
	if action == nil {
		action = map[string]string{}
	}

	m.mu.Lock()
	old, exists := m.tasks[id]
	key := time.Now().UnixMilli()
	if exists {
		key = old.Key
	}
	m.tasks[id] = &Task{
		Key:         key,
		ID:          id,
		Time:        strings.TrimSpace(timeSpec),
		RepeatDaily: repeatDaily,
		ActionMap:   action,
	}
	err := m.save()
	m.mu.Unlock()
	return err
}

// RemoveTask 删除任务，不存在时返回 ErrNotFound。
func (m *Manager) RemoveTask(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tasks[id]; !ok {
		return ErrNotFound
	}
	delete(m.tasks, id)
	return m.store.SchedulerDelete(id)
}

// ClearAll 清空所有任务。
func (m *Manager) ClearAll() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks = make(map[string]*Task)
	return m.save()
}

// GetTask 返回任务副本。
func (m *Manager) GetTask(id string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

// ListTasks 返回所有任务的副本，按 Key 升序排列。
func (m *Manager) ListTasks() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// ErrNotFound 找不到任务。
var ErrNotFound = errors.New("scheduler: task not found")

func (m *Manager) load() error {
	raws, err := m.store.SchedulerLoad()
	if err != nil {
		return err
	}
	for _, raw := range raws {
		var t Task
		if err := json.Unmarshal(raw, &t); err != nil {
			return err
		}
		m.tasks[t.ID] = &t
	}
	return nil
}

// save 调用方持锁。
func (m *Manager) save() error {
	for _, t := range m.tasks {
		if err := m.store.SchedulerSave(t.ID, t); err != nil {
			return err
		}
	}
	return nil
}

// tick 在每次 ticker 触发时被调，遍历任务并在到点时执行。
//
// 时间精度：tickRate=1s 下，"分钟级" 任务精度 ≤2s。
// 防漏触发：用 LastRunTimestamp（毫秒）与当前分钟的开始时间比对；
// repeatDaily=false 的任务还要再用 HasTriggered 锁死。
func (m *Manager) tick(ctx context.Context, now time.Time) {
	m.mu.Lock()
	due := make([]*Task, 0)
	for _, t := range m.tasks {
		target, err := parseTaskTime(t.Time, now)
		if err != nil {
			continue
		}
		// 任务已经过了目标时间且 ≤ tickRate 内：触发。
		diff := now.Sub(target)
		if diff < 0 || diff > 5*time.Second {
			continue
		}
		// 一次性任务：跑过就跳过。
		if !t.RepeatDaily && t.HasTriggered {
			continue
		}
		// 防止同一分钟重复触发：检查 lastRun 是否在最近 30s 之内。
		if t.LastRunTimestamp != nil {
			lastRun := time.UnixMilli(*t.LastRunTimestamp)
			if now.Sub(lastRun) < 30*time.Second {
				continue
			}
		}
		due = append(due, t)
	}
	m.mu.Unlock()

	for _, t := range due {
		m.execute(ctx, t)
	}
}

func (m *Manager) execute(ctx context.Context, t *Task) {
	action := t.ActionMap
	log.Info("scheduler run task", "id", t.ID, "action", action)

	if m.runner != nil {
		if err := m.runner.Run(ctx, action); err != nil {
			log.Warn("scheduler run failed", "id", t.ID, "err", err)
		}
	}

	now := time.Now().UnixMilli()
	m.mu.Lock()
	if cur, ok := m.tasks[t.ID]; ok {
		cur.LastRunTimestamp = &now
		if !cur.RepeatDaily {
			cur.HasTriggered = true
		}
		_ = m.save()
	}
	m.mu.Unlock()
}

// parseTaskTime 把 "HH:mm:ss" 或 "yyyy-MM-dd HH:mm:ss" 解析成"今天对应时刻"。
//
//   - "HH:mm:ss" → 当地时区当日 HH:mm:ss；
//   - "yyyy-MM-dd HH:mm:ss" → 字面值（带时区从 base 取）。
func parseTaskTime(s string, base time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("empty time")
	}
	if len(s) <= 8 { // HH:mm:ss 或 HH:mm
		layouts := []string{"15:04:05", "15:04"}
		for _, layout := range layouts {
			t, err := time.ParseInLocation(layout, s, base.Location())
			if err == nil {
				return time.Date(base.Year(), base.Month(), base.Day(),
					t.Hour(), t.Minute(), t.Second(), 0, base.Location()), nil
			}
		}
	}
	// 完整日期时间
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006/01/02 15:04:05"} {
		t, err := time.ParseInLocation(layout, s, base.Location())
		if err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized time format")
}
