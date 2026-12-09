// Package file
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package file

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/util/gconv"
)

type (
	// AdapterFile is the gcache adapter implements using file server.
	// 该驱动仅用于单进程开发调试；所有复合操作由进程内互斥锁串行化。
	AdapterFile struct {
		dir      string
		mu       sync.Mutex
		keyLocks sync.Map
	}

	fileContent struct {
		Key           string      `json:"key,omitempty"`           // 原始 key，用于跨驱动迁移时还原
		Duration      int64       `json:"duration"`                // 兼容旧格式：Unix 秒；0 表示永不过期
		ExpireAtMilli int64       `json:"expireAtMilli,omitempty"` // 新格式：Unix 毫秒，支持亚秒有效期
		Data          interface{} `json:"data"`
	}

	// ScanReport 文件缓存扫描报告，迁移时用于检测旧格式和损坏文件。
	ScanReport struct {
		Valid     int `json:"valid"`
		Legacy    int `json:"legacy"`
		Corrupted int `json:"corrupted"`
		Expired   int `json:"expired"`
	}

	// SnapshotEntry 只读快照中的单条缓存记录；ExpireAtMilli 为 0 表示永不过期。
	SnapshotEntry struct {
		Key           string
		Value         any
		ExpireAtMilli int64
	}
)

const (
	filePerm = 0o600
	dirPerm  = 0o755
)

var CacheExpiredErr = errors.New("cache expired")

// NewAdapterFile creates a file cache adapter.
func NewAdapterFile(dir string) gcache.Adapter {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return &AdapterFile{dir: dir}
}

func (c *AdapterFile) keyLock(key string) *sync.Mutex {
	actual, _ := c.keyLocks.LoadOrStore(key, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

func normalizeKey(raw interface{}) (string, error) {
	key := gconv.String(raw)
	if key == "" {
		return "", errors.New("cache key is empty")
	}
	return key, nil
}

func (c *AdapterFile) Set(_ context.Context, key interface{}, value interface{}, lifeTime time.Duration) error {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setLocked(fileKey, value, lifeTime)
}

// SetWithExpire 按绝对到期时间写入缓存；零值 expireAt 表示永不过期。
// 已到期时间按删除处理，语义与 Set 的负 duration 一致。
func (c *AdapterFile) SetWithExpire(_ context.Context, key interface{}, value interface{}, expireAt time.Time) error {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if value == nil || !expireAt.IsZero() && !expireAt.After(time.Now()) {
		return c.deleteLocked(fileKey)
	}
	content := &fileContent{Key: fileKey, Data: gconv.String(value)}
	if !expireAt.IsZero() {
		content.ExpireAtMilli = expireAt.UnixMilli()
	}
	return c.writeContentLocked(content)
}

func (c *AdapterFile) SetMap(_ context.Context, data map[interface{}]interface{}, duration time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, value := range data {
		fileKey, err := normalizeKey(key)
		if err != nil {
			return err
		}
		if err := c.setLocked(fileKey, value, duration); err != nil {
			return err
		}
	}
	return nil
}

func (c *AdapterFile) SetIfNotExist(_ context.Context, key interface{}, value interface{}, duration time.Duration) (bool, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	content, readErr := c.readLocked(fileKey)
	if readErr != nil && !errors.Is(readErr, CacheExpiredErr) {
		return false, readErr
	}
	if content != nil {
		return false, nil
	}
	if err := c.setLocked(fileKey, value, duration); err != nil {
		return false, err
	}
	return true, nil
}

func (c *AdapterFile) SetIfNotExistFunc(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (bool, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return false, err
	}
	current, err := c.Get(ctx, fileKey)
	if err != nil {
		return false, err
	}
	if current != nil && !current.IsNil() {
		return false, nil
	}
	value, err := f(ctx)
	if err != nil {
		return false, err
	}
	if value == nil {
		return false, nil
	}
	// Recheck and write under the adapter mutex so a concurrent writer wins
	// without executing the callback while holding the global file lock.
	return c.SetIfNotExist(ctx, fileKey, value, duration)
}

func (c *AdapterFile) SetIfNotExistFuncLock(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (bool, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return false, err
	}
	lock := c.keyLock(fileKey)
	lock.Lock()
	defer lock.Unlock()

	current, err := c.Get(ctx, fileKey)
	if err != nil {
		return false, err
	}
	if current != nil && !current.IsNil() {
		return false, nil
	}
	value, err := f(ctx)
	if err != nil {
		return false, err
	}
	if value == nil {
		return false, nil
	}
	return c.SetIfNotExist(ctx, fileKey, value, duration)
}

func (c *AdapterFile) Get(ctx context.Context, key interface{}) (*gvar.Var, error) {
	value, _, err := c.GetWithExpire(ctx, key)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return gvar.New(nil), nil
	}
	return value, nil
}

// GetWithExpire 只读返回原始值和绝对到期时间，不删除过期文件，也不补写旧格式文件。
// 零值 ExpiresAt 表示永不过期；未命中或已过期时返回空的 *gvar.Var 和零值 ExpiresAt。
func (c *AdapterFile) GetWithExpire(_ context.Context, key interface{}) (*gvar.Var, time.Time, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return nil, time.Time{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	content, err := c.readLocked(fileKey)
	if err != nil {
		if errors.Is(err, CacheExpiredErr) {
			return gvar.New(nil), time.Time{}, nil
		}
		return nil, time.Time{}, err
	}
	if content == nil {
		return gvar.New(nil), time.Time{}, nil
	}
	expiresAt := time.Time{}
	if content.ExpireAtMilli > 0 {
		expiresAt = time.UnixMilli(content.ExpireAtMilli)
	} else if content.Duration > 0 {
		expiresAt = time.Unix(content.Duration, 0)
	}
	return gvar.New(content.Data), expiresAt, nil
}

func (c *AdapterFile) GetOrSet(_ context.Context, key interface{}, value interface{}, duration time.Duration) (*gvar.Var, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	current, err := c.fetchLocked(fileKey)
	if err != nil && !errors.Is(err, CacheExpiredErr) {
		return nil, err
	}
	if current != nil {
		return gvar.New(current), nil
	}
	if value == nil {
		return gvar.New(nil), nil
	}
	if err = c.setLocked(fileKey, value, duration); err != nil {
		return nil, err
	}
	return gvar.New(value), nil
}

func (c *AdapterFile) GetOrSetFunc(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (*gvar.Var, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return nil, err
	}
	current, err := c.Get(ctx, fileKey)
	if err != nil {
		return nil, err
	}
	if current != nil && !current.IsNil() {
		return current, nil
	}
	value, err := f(ctx)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, nil
	}
	written, err := c.SetIfNotExist(ctx, fileKey, value, duration)
	if err != nil {
		return nil, err
	}
	if written {
		return gvar.New(value), nil
	}
	return c.Get(ctx, fileKey)
}

func (c *AdapterFile) GetOrSetFuncLock(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (*gvar.Var, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return nil, err
	}
	lock := c.keyLock(fileKey)
	lock.Lock()
	defer lock.Unlock()

	current, err := c.Get(ctx, fileKey)
	if err != nil {
		return nil, err
	}
	if current != nil && !current.IsNil() {
		return current, nil
	}
	value, err := f(ctx)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, nil
	}
	written, err := c.SetIfNotExist(ctx, fileKey, value, duration)
	if err != nil {
		return nil, err
	}
	if written {
		return gvar.New(value), nil
	}
	return c.Get(ctx, fileKey)
}

func (c *AdapterFile) Contains(_ context.Context, key interface{}) (bool, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hasLocked(fileKey), nil
}

func (c *AdapterFile) Size(_ context.Context) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, _, err := c.entriesLocked(true)
	return len(entries), err
}

func (c *AdapterFile) Data(_ context.Context) (map[interface{}]interface{}, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, _, err := c.entriesLocked(true)
	if err != nil {
		return nil, err
	}
	data := make(map[interface{}]interface{}, len(entries))
	for key, entry := range entries {
		data[key] = entry.Data
	}
	return data, nil
}

func (c *AdapterFile) Keys(_ context.Context) ([]interface{}, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, _, err := c.entriesLocked(true)
	if err != nil {
		return nil, err
	}
	keys := make([]interface{}, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	return keys, nil
}

// KeysByPrefix 文件适配器按前缀枚举；仍需扫描目录，但不对外暴露所有键。
func (c *AdapterFile) KeysByPrefix(ctx context.Context, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, _, err := c.entriesLocked(true)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0)
	for key := range entries {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func (c *AdapterFile) Values(_ context.Context) ([]interface{}, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, _, err := c.entriesLocked(true)
	if err != nil {
		return nil, err
	}
	values := make([]interface{}, 0, len(entries))
	for _, entry := range entries {
		values = append(values, entry.Data)
	}
	return values, nil
}

// ScanReport 返回缓存目录扫描报告；迁移工具据此拒绝静默丢弃旧格式或损坏文件。
func (c *AdapterFile) ScanReport() (*ScanReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, report, err := c.entriesLocked(false)
	return report, err
}

// Snapshot 返回只读的未过期缓存快照，供迁移等场景使用。
// 扫描过程不删除过期文件、不补写旧格式文件，也不创建目录或修改源文件；prefixes 为空表示全部。
func (c *AdapterFile) Snapshot(ctx context.Context, prefixes []string) ([]SnapshotEntry, *ScanReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, &ScanReport{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, report, err := c.entriesLocked(false)
	if err != nil {
		return nil, report, err
	}
	snapshot := make([]SnapshotEntry, 0, len(entries))
	for key, content := range entries {
		if len(prefixes) > 0 {
			matched := false
			for _, prefix := range prefixes {
				if strings.HasPrefix(key, prefix) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		entry := SnapshotEntry{Key: key, Value: content.Data}
		if content.ExpireAtMilli > 0 {
			entry.ExpireAtMilli = content.ExpireAtMilli
		} else if content.Duration > 0 {
			entry.ExpireAtMilli = time.Unix(content.Duration, 0).UnixMilli()
		}
		snapshot = append(snapshot, entry)
	}
	sort.Slice(snapshot, func(i, j int) bool { return snapshot[i].Key < snapshot[j].Key })
	return snapshot, report, nil
}

// LegacyCount 保留兼容接口。
func (c *AdapterFile) LegacyCount() (int, error) {
	report, err := c.ScanReport()
	if report == nil {
		return 0, err
	}
	return report.Legacy, err
}

func (c *AdapterFile) Update(_ context.Context, key interface{}, value interface{}) (*gvar.Var, bool, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	content, err := c.readLocked(fileKey)
	if err != nil {
		if errors.Is(err, CacheExpiredErr) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if content == nil {
		return nil, false, nil
	}
	remain := c.expireLocked(content)
	if err = c.setLocked(fileKey, value, remain); err != nil {
		return nil, false, err
	}
	return gvar.New(content.Data), true, nil
}

func (c *AdapterFile) UpdateExpire(_ context.Context, key interface{}, duration time.Duration) (time.Duration, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return -1, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	content, err := c.readLocked(fileKey)
	if err != nil {
		if errors.Is(err, CacheExpiredErr) {
			return -1, nil
		}
		return -1, err
	}
	if content == nil {
		return -1, nil
	}
	old := c.expireLocked(content)
	if duration < 0 {
		return old, c.deleteLocked(fileKey)
	}
	return old, c.setLocked(fileKey, content.Data, duration)
}

func (c *AdapterFile) GetExpire(_ context.Context, key interface{}) (time.Duration, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return -1, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	content, err := c.readLocked(fileKey)
	if err != nil {
		if errors.Is(err, CacheExpiredErr) {
			return -1, nil
		}
		return -1, err
	}
	if content == nil {
		return -1, nil
	}
	return c.expireLocked(content), nil
}

func (c *AdapterFile) Remove(_ context.Context, keys ...interface{}) (*gvar.Var, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	fileKeys := make([]string, len(keys))
	for i, key := range keys {
		fileKey, err := normalizeKey(key)
		if err != nil {
			return nil, err
		}
		fileKeys[i] = fileKey
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	last, err := c.fetchLocked(fileKeys[len(fileKeys)-1])
	if err != nil && !errors.Is(err, CacheExpiredErr) {
		return nil, err
	}
	for _, fileKey := range fileKeys {
		if err = c.deleteLocked(fileKey); err != nil {
			return nil, err
		}
	}
	return gvar.New(last), nil
}

func (c *AdapterFile) Clear(_ context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flushLocked()
}

func (c *AdapterFile) Close(context.Context) error { return nil }

// 兼容旧代码使用的便捷方法。
// 损坏文件按“已占用”处理，避免 SetIfNotExist 把读取异常降级为未命中后覆盖。
func (c *AdapterFile) Has(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	content, err := c.readLocked(key)
	return err != nil || content != nil
}

func (c *AdapterFile) Delete(key string) error {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deleteLocked(fileKey)
}

func (c *AdapterFile) DeleteMulti(keys ...string) error {
	fileKeys := make([]string, len(keys))
	for i, key := range keys {
		fileKey, err := normalizeKey(key)
		if err != nil {
			return err
		}
		fileKeys[i] = fileKey
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, fileKey := range fileKeys {
		if err := c.deleteLocked(fileKey); err != nil {
			return err
		}
	}
	return nil
}

func (c *AdapterFile) Fetch(key string) (interface{}, error) {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	value, err := c.fetchLocked(fileKey)
	if errors.Is(err, CacheExpiredErr) {
		return nil, nil
	}
	return value, err
}

func (c *AdapterFile) FetchMulti(keys []string) map[string]interface{} {
	result := make(map[string]interface{}, len(keys))
	for _, key := range keys {
		if value, err := c.Fetch(key); err == nil && value != nil {
			result[key] = value
		}
	}
	return result
}

func (c *AdapterFile) Flush() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flushLocked()
}

func (c *AdapterFile) Save(key string, value string, lifeTime time.Duration) error {
	fileKey, err := normalizeKey(key)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setLocked(fileKey, value, lifeTime)
}

func (c *AdapterFile) createName(key string) string {
	h := sha256.Sum256([]byte(key))
	return filepath.Join(c.dir, hex.EncodeToString(h[:])+".cache")
}

func (c *AdapterFile) setLocked(key string, value interface{}, lifeTime time.Duration) error {
	if value == nil || lifeTime < 0 {
		return c.deleteLocked(key)
	}
	now := time.Now()
	expireAtMilli := int64(0)
	if lifeTime > 0 {
		expireAtMilli = now.Add(lifeTime).UnixMilli()
		if expireAtMilli <= now.UnixMilli() {
			expireAtMilli = now.UnixMilli() + 1
		}
	}
	// 保持旧适配器行为：统一序列化为字符串，gvar.Scan 可再反序列化为目标结构。
	content := &fileContent{Key: key, ExpireAtMilli: expireAtMilli, Data: gconv.String(value)}
	return c.writeContentLocked(content)
}

func (c *AdapterFile) writeContentLocked(content *fileContent) (err error) {
	if err = os.MkdirAll(c.dir, dirPerm); err != nil {
		return err
	}
	data, err := json.Marshal(content)
	if err != nil {
		return err
	}
	target := c.createName(content.Key)
	tmpFile, err := os.CreateTemp(c.dir, filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	defer func() { _ = os.Remove(tmp) }()
	if err = tmpFile.Chmod(filePerm); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err = tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err = tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err = tmpFile.Close(); err != nil {
		return err
	}
	return replaceFile(tmp, target)
}

func (c *AdapterFile) readLocked(key string) (*fileContent, error) {
	path := c.createName(key)
	value, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	content := &fileContent{}
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.UseNumber()
	if err = decoder.Decode(content); err != nil {
		return nil, fmt.Errorf("cache key %q: %w", key, err)
	}
	if c.isExpired(content, time.Now()) {
		return nil, CacheExpiredErr
	}
	return content, nil
}

func (c *AdapterFile) fetchLocked(key string) (interface{}, error) {
	content, err := c.readLocked(key)
	if err != nil || content == nil {
		return nil, err
	}
	return content.Data, nil
}

func (c *AdapterFile) hasLocked(key string) bool {
	content, err := c.readLocked(key)
	if errors.Is(err, CacheExpiredErr) {
		return false
	}
	// A malformed or unreadable file is occupied rather than a cache miss;
	// callers must not silently overwrite potentially recoverable data.
	return err != nil || content != nil
}

func (c *AdapterFile) expireLocked(content *fileContent) time.Duration {
	if content == nil {
		return -1
	}
	if content.ExpireAtMilli > 0 {
		remain := time.Until(time.UnixMilli(content.ExpireAtMilli))
		if remain <= 0 {
			return -1
		}
		return remain
	}
	if content.Duration == 0 {
		return 0
	}
	remain := time.Until(time.Unix(content.Duration, 0))
	if remain <= 0 {
		return -1
	}
	return remain
}

func (c *AdapterFile) isExpired(content *fileContent, now time.Time) bool {
	if content == nil {
		return true
	}
	if content.ExpireAtMilli > 0 {
		return content.ExpireAtMilli <= now.UnixMilli()
	}
	return content.Duration > 0 && content.Duration <= now.Unix()
}

func (c *AdapterFile) deleteLocked(key string) error {
	err := os.Remove(c.createName(key))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (c *AdapterFile) entriesLocked(cleanup bool) (map[string]*fileContent, *ScanReport, error) {
	report := &ScanReport{}
	dir, err := os.ReadDir(c.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]*fileContent{}, report, nil
		}
		return nil, report, err
	}
	now := time.Now()
	entries := make(map[string]*fileContent, len(dir))
	for _, f := range dir {
		if f.IsDir() || filepath.Ext(f.Name()) != ".cache" {
			continue
		}
		path := filepath.Join(c.dir, f.Name())
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			report.Corrupted++
			continue
		}
		content := &fileContent{}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if unmarshalErr := decoder.Decode(content); unmarshalErr != nil {
			report.Corrupted++
			continue
		}
		if c.isExpired(content, now) {
			report.Expired++
			if cleanup {
				_ = os.Remove(path)
			}
			continue
		}
		if content.Key == "" {
			// 旧格式没有 key 字段；用文件名（原始 key 的 SHA-256）作为占位 key，
			// 避免多条记录折叠到空 key 并互相误判为重复损坏。
			content.Key = strings.TrimSuffix(f.Name(), ".cache")
			report.Legacy++
		}
		if _, exists := entries[content.Key]; exists {
			report.Corrupted++
			continue
		}
		entries[content.Key] = content
		report.Valid++
	}
	return entries, report, nil
}

func (c *AdapterFile) flushLocked() error {
	dir, err := os.ReadDir(c.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range dir {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if filepath.Ext(name) == ".cache" || filepath.Ext(name) == ".tmp" {
			if err = os.Remove(filepath.Join(c.dir, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

var _ gcache.Adapter = (*AdapterFile)(nil)
