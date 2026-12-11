package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/os/gcache"
	"hotgo/internal/consts"
	"hotgo/internal/library/cache/file"
)

func tokenTestKey(suffix string) string {
	return consts.CacheToken + ":app:" + suffix
}

func newFileAdapter(t *testing.T) (gcache.Adapter, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return file.NewAdapterFile(dir), dir
}

func TestMigrateDryRunIsReadOnly(t *testing.T) {
	ctx := context.Background()
	src, dir := newFileAdapter(t)
	dst := gcache.NewAdapterMemory()

	tokenKey := tokenTestKey("a1")
	epochKey := consts.CacheTokenRevoked + ":app:revoked"
	expireAt := time.Now().Add(30 * time.Minute)
	srcWithExpire, ok := src.(*file.AdapterFile)
	if !ok {
		t.Fatal("file adapter type")
	}
	if err := srcWithExpire.SetWithExpire(ctx, tokenKey, "token-value", expireAt); err != nil {
		t.Fatal(err)
	}
	if err := srcWithExpire.SetWithExpire(ctx, epochKey, 1, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := src.Set(ctx, "config:temporary", "not-migrated", time.Hour); err != nil {
		t.Fatal(err)
	}
	// SetWithExpire 会把已到期时间当删除；直接写入过期文件以覆盖扫描统计。
	if err := os.WriteFile(filepath.Join(dir, "94db4d4fb22cb834b91c42127a6113065b515dde77a0ad145309be5cf7f86169.cache"),
		[]byte(`{"key":"token:app:expired","duration":1,"data":"gone"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run must succeed: %v", err)
	}
	if report.Scanned != 4 || report.Expired != 1 || report.Planned != 2 || report.Copied != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := dst.Get(ctx, tokenKey); err == nil {
		val, _ := dst.Get(ctx, tokenKey)
		if val != nil && !val.IsNil() {
			t.Fatal("dry-run wrote destination")
		}
	}
	after, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) {
		t.Fatalf("dry-run modified source dir: before=%d after=%d", len(before), len(after))
	}
}

func TestMigrateCopiesTokenGroupWithAbsoluteExpiry(t *testing.T) {
	ctx := context.Background()
	src, _ := newFileAdapter(t)
	dst := gcache.NewAdapterMemory()

	tokenKey := tokenTestKey("b1")
	revokedKey := consts.CacheTokenRevoked + ":app:b1"
	globalEpochKey := consts.CacheTokenGlobalEpoch + ":app"
	expireAt := time.Now().Add(45 * time.Minute).Truncate(time.Second)
	srcFile := src.(*file.AdapterFile)
	if err := srcFile.SetWithExpire(ctx, tokenKey, `{"exp":123}`, expireAt); err != nil {
		t.Fatal(err)
	}
	if err := srcFile.SetWithExpire(ctx, revokedKey, 1, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := srcFile.SetWithExpire(ctx, globalEpochKey, "epoch-1", time.Time{}); err != nil {
		t.Fatal(err)
	}

	report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{})
	if err != nil {
		t.Fatalf("migrate: %v; report=%+v", err, report)
	}
	if report.Copied != 3 || report.Failed != 0 || report.Conflicts != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	val, err := dst.Get(ctx, tokenKey)
	if err != nil || val == nil || val.IsNil() {
		t.Fatalf("token not migrated: err=%v", err)
	}
	remain, err := dst.GetExpire(ctx, tokenKey)
	if err != nil || remain <= 0 {
		t.Fatalf("token ttl not migrated: remain=%v err=%v", remain, err)
	}
	for _, key := range []string{revokedKey, globalEpochKey} {
		_, expireAt, err := readWithAbsoluteExpiry(ctx, dst, key)
		if err != nil || !expireAt.IsZero() {
			t.Fatalf("%s must stay permanent: expireAt=%v err=%v", key, expireAt, err)
		}
	}

	// 源数据默认保留。
	if _, err := src.Get(ctx, tokenKey); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateConflictFailsAndNeverDeletesSource(t *testing.T) {
	ctx := context.Background()
	src, _ := newFileAdapter(t)
	dst := gcache.NewAdapterMemory()

	key := tokenTestKey("c1")
	srcFile := src.(*file.AdapterFile)
	if err := srcFile.SetWithExpire(ctx, key, "source-value", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := dst.Set(ctx, key, "target-value", time.Hour); err != nil {
		t.Fatal(err)
	}

	report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{DeleteSource: true})
	if err == nil {
		t.Fatal("conflict must fail")
	}
	if report.Conflicts != 1 || report.Copied != 0 || report.DeletedSource != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := src.Get(ctx, key); err != nil {
		t.Fatal(err)
	}
	val, _ := dst.Get(ctx, key)
	if val.String() != "target-value" {
		t.Fatalf("target overwritten: %v", val.String())
	}
}

func TestMigrateRejectsUnknownLegacyAndCorruptFile(t *testing.T) {
	ctx := context.Background()

	t.Run("legacy", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "cache")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dir, "legacy.cache")
		content := `{"duration":0,"data":"old"}`
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		src := file.NewAdapterFile(dir)
		dst := gcache.NewAdapterMemory()
		report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{DryRun: true})
		if err == nil || !strings.Contains(err.Error(), "旧格式") {
			t.Fatalf("legacy file must be rejected: err=%v", err)
		}
		if report.Scanned != 1 || report.LegacyFiles != 1 || report.Planned != 0 || report.Copied != 0 {
			t.Fatalf("unexpected legacy report: %+v", report)
		}
	})

	t.Run("corrupt", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "cache")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bad.cache"), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		src := file.NewAdapterFile(dir)
		dst := gcache.NewAdapterMemory()
		report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{DryRun: true})
		if err == nil || !strings.Contains(err.Error(), "损坏") {
			t.Fatalf("corrupt file must be rejected: err=%v", err)
		}
		if report.Scanned != 1 || report.Corrupted != 1 || report.Planned != 0 || report.Copied != 0 {
			t.Fatalf("unexpected corrupt report: %+v", report)
		}
	})
}

func TestNormalizeAdapterNames(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{" FILE ", "file", false},
		{"PGSQL", "sql", false},
		{" sql ", "sql", false},
		{"memory", "", true},
		{"auto", "", true},
		{"", "", true},
		{"bad", "", true},
	}
	for _, c := range cases {
		got, err := normalizeAdapterName(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("%q should fail", c.in)
			}
		} else if err != nil || got != c.want {
			t.Errorf("%q: got %q err=%v", c.in, got, err)
		}
	}
}

// Ensure the memory adapter used as destination does not offer snapshot APIs;
// the migration core must handle plain gcache.Adapter destinations.
func TestMigrateToPlainMemoryAdapter(t *testing.T) {
	ctx := context.Background()
	src, _ := newFileAdapter(t)
	dst := gcache.NewAdapterMemory()
	key := tokenTestKey("d1")
	srcFile := src.(*file.AdapterFile)
	if err := srcFile.SetWithExpire(ctx, key, "v", time.Time{}); err != nil {
		t.Fatal(err)
	}
	report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{})
	if err != nil || report.Copied != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	_, expireAt, err := readWithAbsoluteExpiry(ctx, dst, key)
	if err != nil || !expireAt.IsZero() {
		t.Fatalf("permanent key expiry: %v %v", expireAt, err)
	}
}

// failingAdapter wraps a real adapter and fails writes after N successful ones,
// allowing tests to exercise rollback with actual file/memory adapters.
type failingAdapter struct {
	gcache.Adapter
	failKey string
	failed  bool
}

func (a *failingAdapter) Set(ctx context.Context, key any, value any, ttl time.Duration) error {
	if fmt.Sprint(key) == a.failKey && !a.failed {
		a.failed = true
		return os.ErrPermission
	}
	return a.Adapter.Set(ctx, key, value, ttl)
}

func TestMigrateOverwriteRollbackPreservesAbsoluteExpiry(t *testing.T) {
	ctx := context.Background()
	src, _ := newFileAdapter(t)
	base := gcache.NewAdapterMemory()
	key1 := tokenTestKey("e1")
	key2 := tokenTestKey("e2")
	srcFile := src.(*file.AdapterFile)

	if err := srcFile.SetWithExpire(ctx, key1, "source1", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := srcFile.SetWithExpire(ctx, key2, "source2", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	oldExpiry := time.Now().Add(3 * time.Hour).Truncate(time.Second)
	for _, key := range []string{key1, key2} {
		if err := setWithAbsoluteExpiry(ctx, base, key, "original", oldExpiry); err != nil {
			t.Fatal(err)
		}
	}

	// Fail the second write: first key is overwritten, then must be rolled back.
	dst := &failingAdapter{Adapter: base, failKey: key2}
	report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{Overwrite: true})
	if err == nil {
		t.Fatal("must fail on second write")
	}
	if report.RolledBack != 2 {
		t.Fatalf("expected two rollbacks (including attempted failed key), got %+v", report)
	}
	for _, key := range []string{key1, key2} {
		val, _ := base.Get(ctx, key)
		if val.String() != "original" {
			t.Fatalf("%s not rolled back: %v", key, val.String())
		}
		_, actualExpiry, err := readWithAbsoluteExpiry(ctx, base, key)
		if err != nil {
			t.Fatal(err)
		}
		delta := actualExpiry.Sub(oldExpiry)
		if delta < -2*time.Second || delta > 2*time.Second {
			t.Fatalf("%s expiry not preserved: delta=%v", key, delta)
		}
	}
}

func TestMigrateOverwriteSucceedsDespiteConflicts(t *testing.T) {
	ctx := context.Background()
	src, _ := newFileAdapter(t)
	dst := gcache.NewAdapterMemory()
	key := tokenTestKey("overwrite-ok")
	srcFile := src.(*file.AdapterFile)
	if err := srcFile.SetWithExpire(ctx, key, "source", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := dst.Set(ctx, key, "old", time.Hour); err != nil {
		t.Fatal(err)
	}

	report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{Overwrite: true})
	if err != nil {
		t.Fatalf("explicit overwrite must succeed: %v; report=%+v", err, report)
	}
	if report.Conflicts != 1 || report.Overwritten != 1 || report.Existing != 0 {
		t.Fatalf("unexpected conflict stats: %+v", report)
	}
	if report.HasBlockingFailures() {
		t.Fatalf("overwrite must not be a blocking failure: %+v", report)
	}
	if !strings.Contains(report.Describe(), "已覆盖 1") || strings.Contains(report.Describe(), "不可切换驱动") {
		t.Fatalf("Describe misleading: %s", report.Describe())
	}
	val, _ := dst.Get(ctx, key)
	if val.String() != "source" {
		t.Fatalf("overwrite did not apply: %v", val.String())
	}
}

func TestEquivalentValueLargeIntegerPrecision(t *testing.T) {
	left := `{"id":9007199254740993}`
	right := `{"id":9007199254740992}`
	if equivalentValue(left, right) {
		t.Fatal("large integers differing by 1 must not be equal")
	}
	// Same value via a non-string representation must still match.
	if !equivalentValue(`{"id":9007199254740993}`, map[string]any{"id": json.Number("9007199254740993")}) {
		t.Fatal("same large integer must be equal when normalized")
	}
}

// partialWriteAdapter simulates a backend that writes a value before returning
// an error, verifying that rollback includes attempted-but-failed keys.
type partialWriteAdapter struct {
	gcache.Adapter
	failKey string
	failed  bool
}

func (a *partialWriteAdapter) Set(ctx context.Context, key any, value any, ttl time.Duration) error {
	if fmt.Sprint(key) == a.failKey && !a.failed {
		// Write a value as a partial side effect before returning an error.
		_ = a.Adapter.Set(ctx, key, "partial-write", ttl)
		a.failed = true
		return fmt.Errorf("simulated partial write failure")
	}
	return a.Adapter.Set(ctx, key, value, ttl)
}

func TestMigrateRollbackIncludesAttemptedFailedKey(t *testing.T) {
	ctx := context.Background()
	src, _ := newFileAdapter(t)
	base := gcache.NewAdapterMemory()
	key := tokenTestKey("partial-write")
	srcFile := src.(*file.AdapterFile)
	if err := srcFile.SetWithExpire(ctx, key, "source", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	oldExpiry := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	if err := setWithAbsoluteExpiry(ctx, base, key, "original", oldExpiry); err != nil {
		t.Fatal(err)
	}

	dst := &partialWriteAdapter{Adapter: base, failKey: key}
	report, err := migrateAdapters(ctx, src, "file", dst, "memory", MigrateOptions{Overwrite: true})
	if err == nil {
		t.Fatal("partial write failure must fail migration")
	}
	if report.RolledBack != 1 {
		t.Fatalf("attempted failed key must be rolled back: %+v", report)
	}
	val, _ := base.Get(ctx, key)
	if val.String() != "original" {
		t.Fatalf("partial write not rolled back: %v", val.String())
	}
	_, actualExpiry, err := readWithAbsoluteExpiry(ctx, base, key)
	if err != nil {
		t.Fatal(err)
	}
	if delta := actualExpiry.Sub(oldExpiry); delta < -2*time.Second || delta > 2*time.Second {
		t.Fatalf("rollback lost absolute expiry: delta=%v", delta)
	}
}

func TestRedisExpiryUsesMillisecondsAndPerKeyTimestamp(t *testing.T) {
	// Redis GetExpire (PTTL) returns milliseconds; 0 means permanent, -1 expired.
	// Verify ttlToExpireAt preserves sub-second TTLs and treats 0 as permanent,
	// without truncating via time.Second or an arbitrary 100-year sentinel.
	now := time.Now()
	got, alive := ttlToExpireAt(now, 1500*time.Millisecond)
	if !alive {
		t.Fatal("1500ms TTL must be alive")
	}
	if delta := got.Sub(now.Add(1500 * time.Millisecond)); delta != 0 {
		t.Fatalf("millisecond TTL lost: delta=%v", delta)
	}
	got, alive = ttlToExpireAt(now, 0)
	if !alive || !got.IsZero() {
		t.Fatalf("Redis remain=0 must map to permanent, got alive=%v expireAt=%v", alive, got)
	}
	if _, alive = ttlToExpireAt(now, -1); alive {
		t.Fatal("remain=-1 must be expired")
	}
}
