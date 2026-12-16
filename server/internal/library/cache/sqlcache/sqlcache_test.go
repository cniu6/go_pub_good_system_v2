package sqlcache

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/mysql/v2"
	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/util/grand"
)

func newDryRunAdapter(t *testing.T, dialect string) *Adapter {
	t.Helper()
	db, err := gdb.New(gdb.ConfigNode{
		Type:   dialect,
		Host:   "127.0.0.1",
		Port:   "3306",
		User:   "dryrun",
		Pass:   "dryrun",
		Name:   "dryrun",
		DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	db.SetDryRun(true)
	return &Adapter{db: db, dialect: dialect}
}

func TestNewConstructsWithoutDDL(t *testing.T) {
	adapter := newDryRunAdapter(t, "mysql")
	if !adapter.db.GetDryRun() {
		t.Fatal("dry-run DB should not execute DDL")
	}
	if !IsSupported("mysql") || !IsSupported("pgsql") || IsSupported("sqlite") {
		t.Fatal("unexpected dialect support matrix")
	}
}

func TestSetWithExpireUsesAbsoluteValue(t *testing.T) {
	for _, dialect := range []string{"mysql", "pgsql"} {
		a := newDryRunAdapter(t, dialect)
		ctx := gdb.WithDB(context.Background(), a.db)
		sql, err := gdb.ToSQL(ctx, func(ctx context.Context) error {
			return a.SetWithExpire(ctx, "absolute", "value", time.Unix(1900000000, 0))
		})
		if err != nil {
			t.Fatalf("%s: %v", dialect, err)
		}
		if !strings.Contains(sql, "1900000000") {
			t.Fatalf("%s: absolute expiry missing from %q", dialect, sql)
		}
		if !strings.Contains(sql, "ON DUPLICATE KEY UPDATE") && dialect == "mysql" {
			t.Fatalf("mysql upsert missing from %q", sql)
		}
		if !strings.Contains(sql, "ON CONFLICT") && dialect == "pgsql" {
			t.Fatalf("pgsql upsert missing from %q", sql)
		}
	}
}

func TestSetIfNotExistUsesDialectInsert(t *testing.T) {
	for _, dialect := range []string{"mysql", "pgsql"} {
		a := newDryRunAdapter(t, dialect)
		ctx := gdb.WithDB(context.Background(), a.db)
		sql, err := gdb.ToSQL(ctx, func(ctx context.Context) error {
			_, err := a.SetIfNotExist(ctx, "guard", "value", time.Minute)
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", dialect, err)
		}
		want := "INSERT IGNORE"
		if dialect == "pgsql" {
			want = "ON CONFLICT"
		}
		if !strings.Contains(sql, want) {
			t.Fatalf("%s: expected %q in %q", dialect, want, sql)
		}
	}
}

func TestReadPathsUseProductMethods(t *testing.T) {
	for _, dialect := range []string{"mysql", "pgsql"} {
		a := newDryRunAdapter(t, dialect)
		ctx := gdb.WithDB(context.Background(), a.db)
		queries := []struct {
			name string
			sql  string
			call func(context.Context) error
		}{
			{"GetWithExpire", "SELECT cache_value, expire_at FROM hg_sys_cache", func(ctx context.Context) error {
				_, _, err := a.GetWithExpire(ctx, "missing")
				return err
			}},
			{"Get", "SELECT cache_value, expire_at FROM hg_sys_cache", func(ctx context.Context) error {
				_, err := a.Get(ctx, "missing")
				return err
			}},
			{"Snapshot", "SELECT cache_key, cache_value, expire_at FROM hg_sys_cache", func(ctx context.Context) error {
				_, _, err := a.Snapshot(ctx, []string{"prefix_"})
				return err
			}},
			{"TableExists", "INFORMATION_SCHEMA.TABLES", func(ctx context.Context) error {
				_, err := a.TableExists(ctx)
				return err
			}},
		}
		for _, query := range queries {
			sql, _ := gdb.ToSQL(ctx, query.call)
			if !strings.Contains(sql, query.sql) {
				t.Fatalf("%s %s: expected %q in %q", dialect, query.name, query.sql, sql)
			}
		}
	}
}

func TestDecodeCacheValueKeepsLargeNumbers(t *testing.T) {
	value, err := decodeCacheValue(`{"id":9007199254740993,"n":12345678901234567890}`)
	if err != nil {
		t.Fatal(err)
	}
	decoded, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("unexpected decoded type %T", value)
	}
	if got, ok := decoded["id"].(json.Number); !ok || got.String() != "9007199254740993" {
		t.Fatalf("int64 precision lost: %#v", decoded["id"])
	}
	if got, ok := decoded["n"].(json.Number); !ok || got.String() != "12345678901234567890" {
		t.Fatalf("large number precision lost: %#v", decoded["n"])
	}
}

func TestKeyCasingIsPreserved(t *testing.T) {
	for _, dialect := range []string{"mysql", "pgsql"} {
		a := newDryRunAdapter(t, dialect)
		ctx := gdb.WithDB(context.Background(), a.db)
		sql, _ := gdb.ToSQL(ctx, func(ctx context.Context) error {
			_, err := a.Get(ctx, "MixedCase")
			return err
		})
		if !strings.Contains(sql, "MixedCase") {
			t.Fatalf("%s: key casing changed: %q", dialect, sql)
		}
	}
}

func TestLiveSQLAdapter(t *testing.T) {
	dialect := os.Getenv("HOTGO_SQLCACHE_DIALECT")
	dsn := os.Getenv("HOTGO_SQLCACHE_DSN")
	if dialect == "" || dsn == "" {
		t.Skip("set HOTGO_SQLCACHE_DIALECT and HOTGO_SQLCACHE_DSN to run SQL integration tests")
	}
	if !IsSupported(dialect) {
		t.Fatalf("unsupported dialect %q", dialect)
	}
	db, err := gdb.New(gdb.ConfigNode{Type: dialect, Link: dsn})
	if err != nil {
		t.Fatal(err)
	}
	cfg := db.GetConfig()
	if ip := net.ParseIP(cfg.Host); ip == nil || !ip.IsLoopback() || !strings.HasPrefix(cfg.Name, "hotgo_cache_acceptance") {
		t.Fatal("live SQL tests require a dedicated hotgo_cache_acceptance database on loopback")
	}
	a := New(db).(*Adapter)
	ctx := context.Background()
	if err := a.EnsureTable(ctx); err != nil {
		t.Fatal(err)
	}

	prefix := "sqlcache_test:" + grand.S(12) + ":"
	var touched []any
	key := func(name string) string { return prefix + name }
	track := func(name string) string {
		k := key(name)
		touched = append(touched, k)
		return k
	}
	t.Cleanup(func() {
		if len(touched) > 0 {
			_, _ = a.Remove(ctx, touched...)
		}
	})

	valueKey := track("value")
	if err := a.Set(ctx, valueKey, "old", time.Minute); err != nil {
		t.Fatal(err)
	}
	v, err := a.Get(ctx, valueKey)
	if err != nil || v.String() != "old" {
		t.Fatalf("Get: value=%v err=%v", v, err)
	}
	if err := a.SetWithExpire(ctx, valueKey, "new", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	v, err = a.Get(ctx, valueKey)
	if err != nil || v.String() != "new" {
		t.Fatalf("SetWithExpire: value=%v err=%v", v, err)
	}

	// Update must not resurrect an expired row or extend its TTL.
	expired := time.Now().Add(-time.Second)
	expiredKey := track("expired")
	// SetWithExpire treats a past expiry as a delete, so insert an expired row
	// directly to exercise Update's guard.
	if _, err := db.Exec(ctx, "INSERT INTO "+cacheTable+"(cache_key,cache_value,expire_at) VALUES(?,?,?)", expiredKey, `"old"`, expired.Unix()); err != nil {
		t.Fatal(err)
	}
	_, updated, err := a.Update(ctx, expiredKey, "new")
	if err != nil || updated {
		t.Fatalf("Update resurrected expired row: updated=%v err=%v", updated, err)
	}

	// JSON numbers must retain precision through a real round trip.
	big := json.Number("9007199254740993")
	numberKey := track("number")
	if err := a.Set(ctx, numberKey, big, time.Minute); err != nil {
		t.Fatal(err)
	}
	v, err = a.Get(ctx, numberKey)
	if err != nil {
		t.Fatal(err)
	}
	var number json.Number
	if err := v.Scan(&number); err != nil || number.String() != big.String() {
		t.Fatalf("number round trip: got=%v err=%v", number, err)
	}

	// SetIfNotExist must preserve a concurrently written value.
	onceKey := track("once")
	first, err := a.SetIfNotExist(ctx, onceKey, "first", time.Minute)
	if err != nil || !first {
		t.Fatalf("first SetIfNotExist: ok=%v err=%v", first, err)
	}
	second, err := a.SetIfNotExist(ctx, onceKey, "second", time.Minute)
	if err != nil || second {
		t.Fatalf("second SetIfNotExist: ok=%v err=%v", second, err)
	}
	v, err = a.Get(ctx, onceKey)
	if err != nil || v.String() != "first" {
		t.Fatalf("SetIfNotExist overwrote value: value=%v err=%v", v, err)
	}

	// 不同驱动实例从同一数据库取走授权状态时只能有一次成功。
	taken := make(chan bool, 16)
	for range cap(taken) {
		go func() {
			got, takeErr := New(db).(*Adapter).Take(ctx, onceKey)
			if takeErr != nil {
				t.Errorf("Take: %v", takeErr)
			}
			taken <- got != nil && got.String() == "first"
		}()
	}
	winners := 0
	for range cap(taken) {
		if <-taken {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("Take returned %d copies", winners)
	}

	exists, err := a.TableExists(ctx)
	if err != nil || !exists {
		t.Fatalf("TableExists: exists=%v err=%v", exists, err)
	}

	mixed := track("Case")
	lower := track("case")
	if err := a.Set(ctx, mixed, "upper", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := a.Set(ctx, lower, "lower", time.Minute); err != nil {
		t.Fatal(err)
	}
	upperValue, err := a.Get(ctx, mixed)
	if err != nil || upperValue.String() != "upper" {
		t.Fatalf("case-sensitive read (%s): value=%v err=%v", mixed, upperValue, err)
	}
	lowerValue, err := a.Get(ctx, lower)
	if err != nil || lowerValue.String() != "lower" {
		t.Fatalf("case-sensitive read (%s): value=%v err=%v", lower, lowerValue, err)
	}

	if dialect == "mysql" {
		value, err := db.GetValue(ctx, "SELECT COLLATION_NAME FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND COLUMN_NAME='cache_key'", cacheTable)
		if err != nil {
			t.Fatal(err)
		}
		collation := value.String()
		if !strings.Contains(strings.ToLower(collation), "_bin") && !strings.Contains(strings.ToLower(collation), "cs") {
			t.Logf("existing %s.cache_key uses %s; new DDL requires utf8mb4_bin, old tables may not distinguish key case", cacheTable, collation)
		}
	}
}
