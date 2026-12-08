// Package file
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package file

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/util/gconv"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type (
	// AdapterFile is the gcache adapter implements using file server.
	AdapterFile struct {
		dir string
		mu  sync.Mutex
	}

	fileContent struct {
		Key      string      `json:"key,omitempty"` // 原始 key，用于跨驱动迁移时还原
		Duration int64       `json:"duration"`
		Data     interface{} `json:"data,omitempty"`
	}
)

const perm = 0o666

var (
	CacheExpiredErr = errors.New("cache expired")
)

// NewAdapterFile creates and returns a new memory cache object.
func NewAdapterFile(dir string) gcache.Adapter {
	// 统一转成绝对路径：调用方可能在不同工作目录下传入相对路径
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return &AdapterFile{
		dir: dir,
	}
}

func (c *AdapterFile) Set(ctx context.Context, key interface{}, value interface{}, lifeTime time.Duration) (err error) {
	fileKey := gconv.String(key)
	if value == nil || lifeTime < 0 {
		return c.Delete(fileKey)
	}
	return c.Save(fileKey, gconv.String(value), lifeTime)
}

func (c *AdapterFile) SetMap(ctx context.Context, data map[interface{}]interface{}, duration time.Duration) (err error) {
	for key, value := range data {
		if err = c.Set(ctx, key, value, duration); err != nil {
			return err
		}
	}
	return nil
}

func (c *AdapterFile) SetIfNotExist(ctx context.Context, key interface{}, value interface{}, duration time.Duration) (ok bool, err error) {
	if c.Has(gconv.String(key)) {
		return false, nil
	}
	if err = c.Set(ctx, key, value, duration); err != nil {
		return false, err
	}
	return true, nil
}

func (c *AdapterFile) SetIfNotExistFunc(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (ok bool, err error) {
	if c.Has(gconv.String(key)) {
		return false, nil
	}
	return c.SetIfNotExistFuncLock(ctx, key, f, duration)
}

func (c *AdapterFile) SetIfNotExistFuncLock(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (ok bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Has(gconv.String(key)) {
		return false, nil
	}
	value, err := f(ctx)
	if err != nil {
		return false, err
	}
	if value == nil {
		return false, nil
	}
	if err = c.Set(ctx, key, value, duration); err != nil {
		return false, err
	}
	return true, nil
}

func (c *AdapterFile) Get(ctx context.Context, key interface{}) (*gvar.Var, error) {
	fetch, err := c.Fetch(gconv.String(key))
	if err != nil {
		return nil, err
	}
	return gvar.New(fetch), nil
}

func (c *AdapterFile) GetOrSet(ctx context.Context, key interface{}, value interface{}, duration time.Duration) (result *gvar.Var, err error) {
	result, err = c.Get(ctx, key)
	if err != nil && !errors.Is(err, CacheExpiredErr) {
		return nil, err
	}
	if result.IsNil() {
		return gvar.New(value), c.Set(ctx, key, value, duration)
	}
	return
}

func (c *AdapterFile) GetOrSetFunc(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (result *gvar.Var, err error) {
	v, err := c.Get(ctx, key)
	if err != nil && !errors.Is(err, CacheExpiredErr) {
		return nil, err
	}
	if v.IsNil() {
		value, err := f(ctx)
		if err != nil {
			return nil, err
		}
		if value == nil {
			return nil, nil
		}
		return gvar.New(value), c.Set(ctx, key, value, duration)
	} else {
		return v, nil
	}
}

func (c *AdapterFile) GetOrSetFuncLock(ctx context.Context, key interface{}, f gcache.Func, duration time.Duration) (result *gvar.Var, err error) {
	return c.GetOrSetFunc(ctx, key, f, duration)
}

func (c *AdapterFile) Contains(ctx context.Context, key interface{}) (bool, error) {
	return c.Has(gconv.String(key)), nil
}

func (c *AdapterFile) Size(ctx context.Context) (size int, err error) {
	entries, err := c.entries()
	if err != nil {
		return 0, err
	}
	return len(entries), nil
}

func (c *AdapterFile) Data(ctx context.Context) (data map[interface{}]interface{}, err error) {
	entries, err := c.entries()
	if err != nil {
		return nil, err
	}
	data = make(map[interface{}]interface{}, len(entries))
	for key, entry := range entries {
		data[key] = entry.Data
	}
	return data, nil
}

func (c *AdapterFile) Keys(ctx context.Context) (keys []interface{}, err error) {
	entries, err := c.entries()
	if err != nil {
		return nil, err
	}
	keys = make([]interface{}, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	return keys, nil
}

func (c *AdapterFile) Values(ctx context.Context) (values []interface{}, err error) {
	entries, err := c.entries()
	if err != nil {
		return nil, err
	}
	values = make([]interface{}, 0, len(entries))
	for _, entry := range entries {
		values = append(values, entry.Data)
	}
	return values, nil
}

// entries 扫描缓存目录，返回所有未过期且能还原出原始 key 的记录。
// 旧版本写入的文件没有记录原始 key，只能通过文件名哈希访问，迁移时会被跳过。
func (c *AdapterFile) entries() (map[string]*fileContent, error) {
	dir, err := os.ReadDir(c.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]*fileContent{}, nil
		}
		return nil, err
	}
	now := time.Now().Unix()
	result := make(map[string]*fileContent, len(dir))
	for _, f := range dir {
		if f.IsDir() || filepath.Ext(f.Name()) != ".cache" {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(c.dir, f.Name()))
		if readErr != nil {
			continue
		}
		content := &fileContent{}
		if err = json.Unmarshal(raw, content); err != nil {
			continue
		}
		if content.Key == "" {
			continue
		}
		if content.Duration > 0 && content.Duration <= now {
			_ = os.Remove(filepath.Join(c.dir, f.Name()))
			continue
		}
		result[content.Key] = content
	}
	return result, nil
}

func (c *AdapterFile) Update(ctx context.Context, key interface{}, value interface{}) (oldValue *gvar.Var, exist bool, err error) {
	fileKey := gconv.String(key)
	content, readErr := c.read(fileKey)
	if readErr != nil || content == nil {
		return nil, false, nil
	}
	remain, err := c.GetExpire(ctx, fileKey)
	if err != nil {
		return nil, false, err
	}
	if err = c.Set(ctx, fileKey, value, remain); err != nil {
		return nil, false, err
	}
	return gvar.New(content.Data), true, nil
}

func (c *AdapterFile) UpdateExpire(ctx context.Context, key interface{}, duration time.Duration) (oldDuration time.Duration, err error) {
	var (
		v       *gvar.Var
		oldTTL  int64
		fileKey = gconv.String(key)
	)
	// TTL.
	expire, err := c.GetExpire(ctx, fileKey)
	if err != nil {
		return
	}
	oldTTL = int64(expire)
	if oldTTL == -2 {
		// It does not exist.
		return
	}
	oldDuration = time.Duration(oldTTL) * time.Second
	// DEL.
	if duration < 0 {
		err = c.Delete(fileKey)
		return
	}
	v, err = c.Get(ctx, fileKey)
	if err != nil {
		return
	}
	err = c.Set(ctx, fileKey, v.Val(), duration)
	return
}

func (c *AdapterFile) GetExpire(ctx context.Context, key interface{}) (time.Duration, error) {
	content, err := c.read(gconv.String(key))
	if err != nil || content == nil {
		return -1, nil
	}
	// Duration 为 0 表示永不过期
	if content.Duration == 0 {
		return 0, nil
	}
	// 返回剩余时间，而不是已经过去的时间
	remain := time.Until(time.Unix(content.Duration, 0))
	if remain <= 0 {
		return -1, nil
	}
	return remain, nil
}

func (c *AdapterFile) Remove(ctx context.Context, keys ...interface{}) (lastValue *gvar.Var, err error) {
	if len(keys) == 0 {
		return nil, nil
	}
	// Retrieves the last key value.
	if lastValue, err = c.Get(ctx, gconv.String(keys[len(keys)-1])); err != nil {
		return nil, err
	}
	// Deletes all given keys.
	err = c.DeleteMulti(gconv.Strings(keys)...)
	return
}

func (c *AdapterFile) Clear(ctx context.Context) error {
	return c.Flush()
}

func (c *AdapterFile) Close(ctx context.Context) error {
	return nil
}

func (c *AdapterFile) createName(key string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(key))
	hash := hex.EncodeToString(h.Sum(nil))
	return filepath.Join(c.dir, fmt.Sprintf("%s.cache", hash))
}

func (c *AdapterFile) read(key string) (*fileContent, error) {
	path := c.createName(key)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	value, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	content := &fileContent{}
	if err := json.Unmarshal(value, content); err != nil {
		return nil, err
	}

	if content.Duration == 0 {
		return content, nil
	}

	if content.Duration <= time.Now().Unix() {
		_ = c.Delete(key)
		return nil, CacheExpiredErr
	}
	return content, nil
}

// Has checks if the cached key exists into the File storage
func (c *AdapterFile) Has(key string) bool {
	fc, err := c.read(key)
	return err == nil && fc != nil
}

// Delete the cached key from File storage
func (c *AdapterFile) Delete(key string) error {
	_, err := os.Stat(c.createName(key))
	if err != nil && os.IsNotExist(err) {
		return nil
	}
	return os.Remove(c.createName(key))
}

// DeleteMulti the cached key from File storage
func (c *AdapterFile) DeleteMulti(keys ...string) (err error) {
	for _, key := range keys {
		if err = c.Delete(key); err != nil {
			return
		}
	}
	return
}

// Fetch retrieves the cached value from key of the File storage
func (c *AdapterFile) Fetch(key string) (interface{}, error) {
	content, err := c.read(key)
	if err != nil {
		return nil, err
	}

	if content == nil {
		return nil, nil
	}
	return content.Data, nil
}

// FetchMulti retrieve multiple cached values from keys of the File storage
func (c *AdapterFile) FetchMulti(keys []string) map[string]interface{} {
	result := make(map[string]interface{})
	for _, key := range keys {
		if value, err := c.Fetch(key); err == nil {
			result[key] = value
		}
	}
	return result
}

// Flush removes all cached keys of the File storage
func (c *AdapterFile) Flush() error {
	dir, err := os.Open(c.dir)
	if err != nil {
		return err
	}

	defer func() {
		_ = dir.Close()
	}()

	names, _ := dir.Readdirnames(-1)

	for _, name := range names {
		_ = os.Remove(filepath.Join(c.dir, name))
	}
	return nil
}

// Save a value in File storage by key
func (c *AdapterFile) Save(key string, value string, lifeTime time.Duration) error {
	duration := int64(0)

	if lifeTime > 0 {
		duration = time.Now().Unix() + int64(lifeTime.Seconds())
	}

	content := &fileContent{Key: key, Duration: duration, Data: value}

	data, err := json.Marshal(content)
	if err != nil {
		return err
	}

	// 目录可能尚未创建（迁移工具直接使用适配器时），这里确保存在
	if err = os.MkdirAll(c.dir, perm); err != nil {
		return err
	}

	// 先写临时文件再原子重命名，避免并发写或进程崩溃留下半截 JSON
	target := c.createName(key)
	tmp := target + ".tmp"
	if err = os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}
