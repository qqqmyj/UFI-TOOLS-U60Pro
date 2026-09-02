package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/local/ufi-tools-u60pro/internal/cellular"

	_ "modernc.org/sqlite"
)

// DB 是统一的 SQLite 数据存储层，替代原先分散的 JSON 文件。
type DB struct {
	db *sql.DB
	mu sync.RWMutex
}

// Open 打开（或创建）SQLite 数据库，路径为 {data_dir}/data/ufi-tools.db。
// 自动创建目录和所有表。
func Open(dataDir string) (*DB, error) {
	dir := filepath.Join(dataDir, "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", dir, err)
	}
	dbPath := filepath.Join(dir, "ufi-tools.db")

	conn, err := sql.Open("sqlite", dbPath+"?_journal_mode=WAL&_busy_timeout=5000&_synchronous=NORMAL")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite WAL 模式下，可以支持多个并发读和单个写
	// 设置为 2 避免写操作被过度阻塞
	conn.SetMaxOpenConns(2)
	conn.SetMaxIdleConns(2)
	conn.SetConnMaxLifetime(0) // 连接永不过期

	d := &DB{db: conn}
	if err := d.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

func (d *DB) Close() error {
	return d.db.Close()
}

func (d *DB) migrate() error {
	_, err := d.db.Exec(`
CREATE TABLE IF NOT EXISTS config (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS kv (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS scheduler (
	id          TEXT PRIMARY KEY,
	data        TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sms_forward (
	id   INTEGER PRIMARY KEY CHECK (id = 1),
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cellular_recent (
	ts    INTEGER PRIMARY KEY,
	total INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS cellular_daily (
	date  TEXT PRIMARY KEY,
	total INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS uploads (
	name TEXT PRIMARY KEY,
	data BLOB NOT NULL,
	size INTEGER NOT NULL
);
`)
	return err
}

// ============ Config 表操作 ============

func (d *DB) ConfigGet(key string) (string, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var val string
	err := d.db.QueryRow("SELECT value FROM config WHERE key=?", key).Scan(&val)
	if err != nil {
		return "", false
	}
	return val, true
}

func (d *DB) ConfigGetDefault(key, def string) string {
	if v, ok := d.ConfigGet(key); ok {
		return v
	}
	return def
}

func (d *DB) ConfigSet(key, value string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("INSERT OR REPLACE INTO config(key,value) VALUES(?,?)", key, value)
	return err
}

func (d *DB) ConfigSetMany(pairs map[string]string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO config(key,value) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range pairs {
		if _, err := stmt.Exec(k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) ConfigGetAll() (map[string]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.db.Query("SELECT key, value FROM config")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		result[k] = v
	}
	return result, rows.Err()
}

// ============ KV 表操作（兼容原 store.KV 接口） ============

func (d *DB) KVGet(key string) (string, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var val string
	err := d.db.QueryRow("SELECT value FROM kv WHERE key=?", key).Scan(&val)
	if err != nil {
		return "", false
	}
	return val, true
}

func (d *DB) KVGetDefault(key, def string) string {
	if v, ok := d.KVGet(key); ok {
		return v
	}
	return def
}

func (d *DB) KVSet(key, value string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("INSERT OR REPLACE INTO kv(key,value) VALUES(?,?)", key, value)
	return err
}

func (d *DB) KVSetMany(pairs map[string]string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO kv(key,value) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range pairs {
		if _, err := stmt.Exec(k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) KVDelete(key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("DELETE FROM kv WHERE key=?", key)
	return err
}

func (d *DB) KVKeys() []string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.db.Query("SELECT key FROM kv")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			break
		}
		keys = append(keys, k)
	}
	return keys
}

// ============ Scheduler 表操作 ============

func (d *DB) SchedulerLoad() ([]json.RawMessage, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.db.Query("SELECT data FROM scheduler")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []json.RawMessage
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		list = append(list, json.RawMessage(data))
	}
	return list, rows.Err()
}

func (d *DB) SchedulerSave(id string, data any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	buf, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = d.db.Exec("INSERT OR REPLACE INTO scheduler(id,data) VALUES(?,?)", id, string(buf))
	return err
}

func (d *DB) SchedulerDelete(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("DELETE FROM scheduler WHERE id=?", id)
	return err
}

func (d *DB) SchedulerSaveAll(tasks []any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM scheduler"); err != nil {
		return err
	}
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO scheduler(id,data) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, t := range tasks {
		buf, err := json.Marshal(t)
		if err != nil {
			return err
		}
		id := ""
		if m, ok := t.(map[string]any); ok {
			if v, ok := m["id"].(string); ok {
				id = v
			}
		}
		if id == "" {
			continue
		}
		if _, err := stmt.Exec(id, string(buf)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ============ SMS Forward 操作 ============

func (d *DB) SMSForwardLoad() (json.RawMessage, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var data string
	err := d.db.QueryRow("SELECT data FROM sms_forward WHERE id=1").Scan(&data)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return json.RawMessage(data), nil
}

func (d *DB) SMSForwardSave(data any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	buf, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = d.db.Exec("INSERT OR REPLACE INTO sms_forward(id,data) VALUES(1,?)", string(buf))
	return err
}

// ============ Cellular History 操作 ============

func (d *DB) CellularLoadRecent() ([]cellular.Sample, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.db.Query("SELECT ts, total FROM cellular_recent ORDER BY ts ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []cellular.Sample
	for rows.Next() {
		var s cellular.Sample
		if err := rows.Scan(&s.TS, &s.Total); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

func (d *DB) CellularSaveRecent(samples []CellularSample) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM cellular_recent"); err != nil {
		return err
	}
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO cellular_recent(ts,total) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, s := range samples {
		if _, err := stmt.Exec(s.TS, s.Total); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) CellularAddRecent(ts int64, total int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("INSERT OR REPLACE INTO cellular_recent(ts,total) VALUES(?,?)", ts, total)
	return err
}

func (d *DB) CellularTrimRecent(maxCount int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec(`
		DELETE FROM cellular_recent WHERE ts NOT IN (
			SELECT ts FROM cellular_recent ORDER BY ts DESC LIMIT ?
		)`, maxCount)
	return err
}

func (d *DB) CellularLoadDaily() (map[string]int64, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.db.Query("SELECT date, total FROM cellular_daily")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]int64)
	for rows.Next() {
		var date string
		var total int64
		if err := rows.Scan(&date, &total); err != nil {
			return nil, err
		}
		result[date] = total
	}
	return result, rows.Err()
}

func (d *DB) CellularSaveDaily(date string, total int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	// 只在新值更大时更新（避免计数器重置后覆盖历史最大值）
	_, err := d.db.Exec(`
		INSERT INTO cellular_daily(date,total) VALUES(?,?)
		ON CONFLICT(date) DO UPDATE SET total=excluded.total
		WHERE excluded.total > cellular_daily.total`,
		date, total)
	return err
}

func (d *DB) CellularTrimDaily(maxDays int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec(`
		DELETE FROM cellular_daily WHERE date NOT IN (
			SELECT date FROM cellular_daily ORDER BY date DESC LIMIT ?
		)`, maxDays)
	return err
}

// CellularSample 蜂窝流量采样点。
type CellularSample struct {
	TS    int64 `json:"ts"`
	Total int64 `json:"total"`
}

// ============ Uploads 操作 ============

func (d *DB) UploadSave(name string, data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("INSERT OR REPLACE INTO uploads(name,data,size) VALUES(?,?,?)",
		name, data, len(data))
	return err
}

func (d *DB) UploadLoad(name string) ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var data []byte
	err := d.db.QueryRow("SELECT data FROM uploads WHERE name=?", name).Scan(&data)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (d *DB) UploadDelete(name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec("DELETE FROM uploads WHERE name=?", name)
	return err
}

func (d *DB) UploadList() ([]UploadInfo, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.db.Query("SELECT name, size FROM uploads")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []UploadInfo
	for rows.Next() {
		var info UploadInfo
		if err := rows.Scan(&info.Name, &info.Size); err != nil {
			return nil, err
		}
		list = append(list, info)
	}
	return list, rows.Err()
}

type UploadInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// UploadPath 返回 uploads 目录路径（用于兼容旧的文件路径接口）。
func UploadPath(dataDir string) string {
	return filepath.Join(dataDir, "data", "uploads")
}

// ============ KV 兼容方法（兼容原 store.KV 接口） ============
// 这些方法允许 *store.DB 作为 *store.KV 的替代品直接使用。

func (d *DB) Get(key string) (string, bool)       { return d.KVGet(key) }
func (d *DB) GetDefault(key, def string) string    { return d.KVGetDefault(key, def) }
func (d *DB) Set(key, value string) error           { return d.KVSet(key, value) }
func (d *DB) SetMany(pairs map[string]string) error { return d.KVSetMany(pairs) }
func (d *DB) Delete(key string) error               { return d.KVDelete(key) }
func (d *DB) Keys() []string                        { return d.KVKeys() }
