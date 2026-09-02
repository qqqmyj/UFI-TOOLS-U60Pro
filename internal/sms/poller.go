package sms

import (
	"context"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/log"
	"github.com/local/ufi-tools-u60pro/internal/smsforward"
)

// Poller 周期性轮询 SMS 列表，对"新短信"调用转发器。
//
// 去重策略：按 (From, Body, Time.Unix()) 为指纹缓存最近 100 条。
// 仅转发 2 分钟内的短信（与原 SmsPoll.kt 行为一致），避免重启后把历史短信全部转发。
type Poller struct {
	client    *Client
	forwarder *smsforward.Manager
	interval  time.Duration
	recent    map[string]struct{}
	recentLst []string
	mu        sync.Mutex
}

// NewPoller 构造一个 SMS 轮询器。interval<=0 时使用 15s。
func NewPoller(client *Client, fwd *smsforward.Manager, interval time.Duration) *Poller {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &Poller{
		client:    client,
		forwarder: fwd,
		interval:  interval,
		recent:    make(map[string]struct{}),
	}
}

// Start 在后台运行直到 ctx 取消。可多次调用，新 goroutine 独立运行。
func (p *Poller) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(p.interval)
		defer t.Stop()
		log.Info("sms poller started", "interval", p.interval)
		for {
			select {
			case <-ctx.Done():
				log.Info("sms poller stopped")
				return
			case <-t.C:
				p.tick(ctx)
			}
		}
	}()
}

func (p *Poller) tick(ctx context.Context) {
	cfg := p.forwarder.Get()
	if cfg.Enabled != "1" {
		return // 总开关关掉，连 AT 都不发，避免无谓占用调制解调器。
	}

	msgs, err := p.client.List(ctx)
	if err != nil {
		log.Debug("sms list failed", "err", err)
		return
	}
	cutoff := time.Now().Add(-2 * time.Minute)
	for _, m := range msgs {
		if m.Time.Before(cutoff) {
			continue
		}
		key := fingerprint(m)
		if !p.markSeen(key) {
			continue // 已转发过
		}
		log.Info("sms forwarding", "from", m.From, "time", m.Time)
		if err := p.forwarder.Forward(smsforward.Message{
			From: m.From,
			Body: m.Body,
			Time: m.Time,
		}); err != nil {
			log.Warn("sms forward failed", "err", err)
		}
	}
}

func fingerprint(m Message) string {
	return m.From + "|" + m.Body + "|" + m.Time.Format(time.RFC3339)
}

// markSeen 把 key 加入"已转发"集合，true=首次见到、false=之前见过。
// 内部限制大小为 100，超出时丢弃最老的。
func (p *Poller) markSeen(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.recent[key]; ok {
		return false
	}
	p.recent[key] = struct{}{}
	p.recentLst = append(p.recentLst, key)
	if len(p.recentLst) > 100 {
		drop := p.recentLst[0]
		p.recentLst = p.recentLst[1:]
		delete(p.recent, drop)
	}
	return true
}
