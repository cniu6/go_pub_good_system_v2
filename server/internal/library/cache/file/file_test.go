package file

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
)

func newTestAdapter(t *testing.T) (*AdapterFile, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cache")
	return &AdapterFile{dir: dir}, dir
}

func writeLegacy(t *testing.T, c *AdapterFile, key string, expiresAt time.Time, value string) {
	t.Helper()
	if err := os.MkdirAll(c.dir, dirPerm); err != nil {
		t.Fatal(err)
	}
	content := &fileContent{Key: key, Duration: expiresAt.Unix(), Data: value}
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.createName(key), raw, filePerm); err != nil {
		t.Fatal(err)
	}
}

func TestSetSubSecondExpiryAndNoLifetimeExtension(t *testing.T) {
	c, _ := newTestAdapter(t)
	ctx := context.Background()

	if err := c.Set(ctx, "short", "v1", 800*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	first, _, err := c.GetWithExpire(ctx, "short")
	if err != nil {
		t.Fatal(err)
	}
	if first.IsNil() {
		t.Fatal("expected value before expiry")
	}
	content, err := c.readLocked("short")
	if err != nil {
		t.Fatal(err)
	}

	updated, ok, err := c.Update(ctx, "short", "v2")
	if err != nil || !ok {
		t.Fatalf("Update failed: ok=%v err=%v", ok, err)
	}
	if got := updated.String(); got != "v1" {
		t.Fatalf("Update returned %q, want v1", got)
	}
	after, err := c.readLocked("short")
	if err != nil {
		t.Fatal(err)
	}
	if after.ExpireAtMilli != content.ExpireAtMilli {
		t.Fatalf("Update extended expiry: %d -> %d", content.ExpireAtMilli, after.ExpireAtMilli)
	}

	time.Sleep(900 * time.Millisecond)
	value, err := c.Get(ctx, "short")
	if err != nil {
		t.Fatal(err)
	}
	if !value.IsNil() {
		t.Fatal("expired value should be a miss")
	}
	stale, err := os.ReadFile(c.createName("short"))
	if err != nil {
		t.Fatalf("Get must not delete a stale source file: %v", err)
	}
	if len(stale) == 0 {
		t.Fatal("stale source file was emptied")
	}
}

func TestCorruptedReadPropagatesAndDoesNotOverwrite(t *testing.T) {
	c, dir := newTestAdapter(t)
	ctx := context.Background()
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		t.Fatal(err)
	}
	path := c.createName("broken")
	if err := os.WriteFile(path, []byte("{not-json"), filePerm); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Get(ctx, "broken"); err == nil {
		t.Fatal("Get swallowed a corrupt cache file")
	}
	if _, err := c.GetOrSet(ctx, "broken", "fresh", time.Minute); err == nil {
		t.Fatal("GetOrSet overwrote a corrupt cache file")
	}
	if _, err := os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "{not-json" {
		t.Fatal("corrupt source file was replaced")
	}
}

func TestLockCallbacksDoNotBlockOtherKeys(t *testing.T) {
	c, _ := newTestAdapter(t)
	ctx := context.Background()
	lock := c.keyLock("a")
	lock.Lock()

	done := make(chan error, 1)
	go func() {
		_, err := c.GetOrSetFuncLock(ctx, "b", func(context.Context) (any, error) { return "b-value", nil }, time.Minute)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		lock.Unlock()
		t.Fatal("GetOrSetFuncLock for another key was blocked")
	}
	lock.Unlock()
}

func TestTypeRoundTripAndSnapshot(t *testing.T) {
	c, _ := newTestAdapter(t)
	ctx := context.Background()
	input := map[string]any{
		"string": "hello",
		"bool":   true,
		"int64":  int64(9007199254740993),
		"number": json.Number("12345678901234567890"),
	}
	if err := c.Set(ctx, "type:map", input, 0); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	value, err := c.Get(ctx, "type:map")
	if err != nil {
		t.Fatal(err)
	}
	if err := value.Scan(&decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["string"] != "hello" || decoded["bool"] != true {
		t.Fatalf("unexpected decoded value: %#v", decoded)
	}
	if got, ok := decoded["number"].(json.Number); !ok || got.String() != "12345678901234567890" {
		t.Fatalf("large number lost precision: %#v", decoded["number"])
	}

	writeLegacy(t, c, "legacy:key", time.Now().Add(time.Hour), "old")
	writeLegacy(t, c, "legacy:expired", time.Now().Add(-time.Hour), "old")
	expiresAt := time.Now().Add(10 * time.Millisecond)
	if err := c.SetWithExpire(ctx, "short:expired", "gone", expiresAt); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	entries, report, err := c.Snapshot(ctx, []string{"legacy:", "short:"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Valid != 2 || report.Legacy != 0 || report.Expired != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	byKey := make(map[string]SnapshotEntry, len(entries))
	for _, entry := range entries {
		byKey[entry.Key] = entry
	}
	if _, ok := byKey["legacy:expired"]; ok {
		t.Fatal("expired entry leaked into snapshot")
	}
	if _, ok := byKey["short:expired"]; ok {
		t.Fatal("expired entry leaked into snapshot")
	}
	if entry, ok := byKey["legacy:key"]; !ok || entry.ExpireAtMilli == 0 {
		t.Fatalf("legacy expiry missing: %+v", entry)
	}
	if entry, ok := byKey["type:map"]; ok {
		t.Fatalf("prefix filter failed: %+v", entry)
	}
	if _, err := os.Stat(c.createName("legacy:expired")); err != nil {
		t.Fatal("snapshot removed an expired file")
	}
	raw, err := os.ReadFile(c.createName("legacy:key"))
	if err != nil {
		t.Fatal(err)
	}
	var stored fileContent
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Key != "legacy:key" {
		t.Fatal("snapshot upgraded a legacy key")
	}
}

func TestSnapshotKeepsEmptyKeyLegacyEntriesDistinct(t *testing.T) {
	c, dir := newTestAdapter(t)
	ctx := context.Background()
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		t.Fatal(err)
	}
	// 旧格式没有 key 字段：快照必须逐文件保留记录并标记为 legacy，
	// 不能把多条记录折叠到空 key 并互相误判为重复损坏。
	for _, entry := range []struct {
		key   string
		value string
	}{
		{key: "legacy:a", value: "value-a"},
		{key: "legacy:b", value: "value-b"},
	} {
		raw := []byte(`{"duration":0,"data":"` + entry.value + `"}`)
		if err := os.WriteFile(c.createName(entry.key), raw, filePerm); err != nil {
			t.Fatal(err)
		}
	}

	all, report, err := c.Snapshot(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Valid != 2 || report.Legacy != 2 || report.Corrupted != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 distinct entries, got %d: %+v", len(all), all)
	}
	byValue := make(map[string]string, len(all))
	for _, entry := range all {
		if entry.Key == "" {
			t.Fatal("legacy snapshot entry lost its filename-derived key")
		}
		byValue[entry.Value.(string)] = entry.Key
	}
	if byValue["value-a"] == "" || byValue["value-b"] == "" || byValue["value-a"] == byValue["value-b"] {
		t.Fatalf("legacy entries collapsed: %+v", byValue)
	}
	if strings.HasPrefix(byValue["value-a"], "legacy:") {
		t.Fatalf("hashed filename must not be presented as original key: %+v", byValue)
	}

	// 按前缀过滤时旧格式无法仅凭哈希文件名匹配原始 key，因此不应误判为命中。
	entries, _, err := c.Snapshot(ctx, []string{"legacy:"})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("legacy entries must not be presented as migrated keys: %+v", entries)
	}
}

func TestSetWithExpireAbsolute(t *testing.T) {
	c, _ := newTestAdapter(t)
	ctx := context.Background()
	expiresAt := time.Now().Add(5 * time.Minute).Truncate(time.Millisecond)
	if err := c.SetWithExpire(ctx, "absolute", "value", expiresAt); err != nil {
		t.Fatal(err)
	}
	_, got, err := c.GetWithExpire(ctx, "absolute")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(expiresAt) {
		t.Fatalf("expiry %v, want %v", got, expiresAt)
	}
	if err := c.SetWithExpire(ctx, "absolute", "value", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	contains, err := c.Contains(ctx, "absolute")
	if err != nil || contains {
		t.Fatalf("past expiry should remove key: contains=%v err=%v", contains, err)
	}
}

func TestConcurrentWritersUseDistinctTempFiles(t *testing.T) {
	c, _ := newTestAdapter(t)
	ctx := context.Background()
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func(i int) {
			errs <- c.Set(ctx, "shared", gvar.New(i).String(), time.Minute)
		}(i)
	}
	for i := 0; i < 8; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".tmp" {
			t.Fatalf("temporary file left behind: %s", entry.Name())
		}
	}
	if _, err := c.Get(ctx, "shared"); err != nil {
		t.Fatal(err)
	}
}

func TestHasDistinguishesCorruptionFromMiss(t *testing.T) {
	c, dir := newTestAdapter(t)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		t.Fatal(err)
	}
	path := c.createName("bad")
	if err := os.WriteFile(path, []byte("{"), filePerm); err != nil {
		t.Fatal(err)
	}
	if !c.Has("bad") {
		t.Fatal("Has must not silently treat a corrupt file as a miss before write")
	}
	if _, err := c.Fetch("bad"); err == nil {
		t.Fatal("expected corruption error")
	}
	if c.Has("missing") {
		t.Fatal("missing file should not count as a valid entry")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
