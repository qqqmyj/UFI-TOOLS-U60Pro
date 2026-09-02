// Package store 提供项目用的简易 JSON 文件 KV 存储，替代 UFI-TOOLS 原项目的
// SharedPreferences。
//
// 特点：
//   - 单文件、JSON 落地；
//   - 单实例内并发安全（sync.RWMutex）；
//   - 原子写：tmp + rename；
//   - 启动加载失败 / 文件不存在 → 视作空数据。
//
// 适用场景：主题、自定义头部、昵称、定时任务、转发规则、UUID 等中低频读写的小数据。
// 不适合：每秒数十次以上的高频写。
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// KV 是基于 JSON 文件的字符串键值存储。
//
// 写入会立即落地（save-through）；读多写少场景下性能足够。
type KV struct {
	path string

	mu   sync.RWMutex
	data map[string]string
}

// New 创建并加载一个 KV 实例。
// 如果 path 不存在则视作空表，**不会**自动创建文件（首次写入时再落地）。
func New(path string) (*KV, error) {
	kv := &KV{
		path: path,
		data: make(map[string]string),
	}

	buf, err := os.ReadFile(path)
	if err == nil {
		if jsonErr := json.Unmarshal(buf, &kv.data); jsonErr != nil {
			return nil, jsonErr
		}
		return kv, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return kv, nil
	}
	return nil, err
}

// Get 返回 key 对应的字符串值与是否存在标志。
func (kv *KV) Get(key string) (string, bool) {
	kv.mu.RLock()
	defer kv.mu.RUnlock()
	v, ok := kv.data[key]
	return v, ok
}

// GetDefault 返回 key 对应的字符串值，不存在时返回 def。
func (kv *KV) GetDefault(key, def string) string {
	if v, ok := kv.Get(key); ok {
		return v
	}
	return def
}

// Set 写入 key=value 并立即落地。
func (kv *KV) Set(key, value string) error {
	kv.mu.Lock()
	kv.data[key] = value
	err := kv.saveLocked()
	kv.mu.Unlock()
	return err
}

// SetMany 批量写入并一次性落地。
func (kv *KV) SetMany(pairs map[string]string) error {
	kv.mu.Lock()
	for k, v := range pairs {
		kv.data[k] = v
	}
	err := kv.saveLocked()
	kv.mu.Unlock()
	return err
}

// Delete 删除 key（不存在时无副作用），并立即落地。
func (kv *KV) Delete(key string) error {
	kv.mu.Lock()
	if _, ok := kv.data[key]; !ok {
		kv.mu.Unlock()
		return nil
	}
	delete(kv.data, key)
	err := kv.saveLocked()
	kv.mu.Unlock()
	return err
}

// Keys 返回当前全部 key 的拷贝。
func (kv *KV) Keys() []string {
	kv.mu.RLock()
	defer kv.mu.RUnlock()
	keys := make([]string, 0, len(kv.data))
	for k := range kv.data {
		keys = append(keys, k)
	}
	return keys
}

// saveLocked 把当前 data 原子写入磁盘。调用方必须持有写锁。
func (kv *KV) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(kv.path), 0o755); err != nil {
		return err
	}
	buf, err := json.MarshalIndent(kv.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := kv.path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, kv.path)
}
