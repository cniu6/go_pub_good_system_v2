package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/mysql/v2"
	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	_ "github.com/gogf/gf/contrib/nosql/redis/v2"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/os/gcache"
	"hotgo/internal/library/cache/file"
	"hotgo/internal/library/cache/sqlcache"
)

// TestLiveCacheMigrationCLI 只在显式指定本机一次性数据库与已构建程序时运行。
// 测试真实维护命令，不用 overlay、内存 Redis 替身或业务数据库初始化。
func TestLiveCacheMigrationCLI(t *testing.T) {
	if os.Getenv("HOTGO_CACHE_INTEGRATION") != "1" {
		t.Skip("set HOTGO_CACHE_INTEGRATION=1 with disposable local SQL/Redis and HOTGO_CACHE_BINARY")
	}
	binary := os.Getenv("HOTGO_CACHE_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("HOTGO_CACHE_BINARY must be an absolute path to the built application")
	}
	if info, err := os.Stat(binary); err != nil || info.IsDir() {
		t.Fatal("HOTGO_CACHE_BINARY must name an existing executable")
	}
	address := os.Getenv("HOTGO_CACHE_REDIS_ADDR")
	host, _, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("Redis integration address must be an explicit loopback address")
	}
	redisDB, err := strconv.Atoi(os.Getenv("HOTGO_CACHE_REDIS_DB"))
	if err != nil || redisDB < 10 {
		t.Fatal("use a dedicated Redis DB numbered 10 or higher")
	}
	dialect, dsn := os.Getenv("HOTGO_SQLCACHE_DIALECT"), os.Getenv("HOTGO_SQLCACHE_DSN")
	if !sqlcache.IsSupported(dialect) || dsn == "" {
		t.Fatal("set HOTGO_SQLCACHE_DIALECT and HOTGO_SQLCACHE_DSN")
	}
	db, err := gdb.New(gdb.ConfigNode{Type: dialect, Link: dsn})
	if err != nil {
		t.Fatal(err)
	}
	cfg := db.GetConfig()
	if ip := net.ParseIP(cfg.Host); ip == nil || !ip.IsLoopback() || !strings.HasPrefix(cfg.Name, "hotgo_cache_acceptance") {
		t.Fatal("SQL integration requires a loopback host and a hotgo_cache_acceptance database")
	}
	ctx := context.Background()
	sqlAdapter := sqlcache.New(db).(*sqlcache.Adapter)
	if err := sqlAdapter.EnsureTable(ctx); err != nil {
		t.Fatal(err)
	}
	redisConfig := &gredis.Config{Address: address, Db: redisDB, Pass: os.Getenv("HOTGO_CACHE_REDIS_PASS")}
	redis, err := gredis.New(redisConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = redis.Close(context.Background()) })
	// CLI 会搬运整个命名空间；若端点已有数据，覆盖/删源用例不能开跑。
	redisCount, err := redis.Do(ctx, "DBSIZE")
	if err != nil {
		t.Fatal(err)
	}
	sqlCount, err := db.GetValue(ctx, "SELECT COUNT(*) FROM hg_sys_cache")
	if err != nil {
		t.Fatal(err)
	}
	if redisCount.Int64() != 0 || sqlCount.Int64() != 0 {
		t.Fatal("migration integration requires an empty dedicated Redis DB and SQL cache table")
	}
	redisAdapter := gcache.NewAdapterRedis(redis)

	for _, pair := range [][2]string{{"file", "redis"}, {"redis", "file"}, {"file", "sql"}, {"sql", "file"}, {"sql", "redis"}, {"redis", "sql"}} {
		t.Run(pair[0]+"_to_"+pair[1], func(t *testing.T) {
			fileDir := t.TempDir()
			adapters := map[string]gcache.Adapter{
				"file": file.NewAdapterFile(fileDir), "sql": sqlAdapter, "redis": redisAdapter,
			}
			src, dst := adapters[pair[0]], adapters[pair[1]]
			marker := fmt.Sprintf("cache-acceptance-%d", time.Now().UnixNano())
			expiration := time.Now().Add(2 * time.Minute).Truncate(time.Second)
			tokenKey, epochKey := "token:"+marker+":session", "token_epoch:"+marker+":1"
			fixtures := map[string]any{
				tokenKey:                             map[string]any{"counter": json.Number("9007199254740993"), "marker": marker},
				"token_session:" + marker + ":1:one": map[string]any{"sessionId": "one", "marker": marker},
				epochKey:                             marker,
				"token_revoked:" + marker + ":old":   1,
			}
			var keys []any
			for key := range fixtures {
				keys = append(keys, key)
			}
			t.Cleanup(func() {
				_, _ = src.Remove(ctx, keys...)
				_, _ = dst.Remove(ctx, keys...)
			})
			for key, value := range fixtures {
				ttl := time.Duration(0)
				if strings.HasPrefix(key, "token:") || strings.HasPrefix(key, "token_session:") {
					ttl = time.Until(expiration)
				}
				if err := src.Set(ctx, key, value, ttl); err != nil {
					t.Fatal(err)
				}
			}
			config := map[string]any{
				"system":   map[string]any{"mode": "develop", "isCluster": false},
				"cache":    map[string]any{"adapter": "file", "fileDir": fileDir},
				"redis":    map[string]any{"default": redisConfig},
				"database": map[string]any{"default": map[string]any{"link": dsn}},
			}
			encoded, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			run := func(fail bool, extra ...string) {
				t.Helper()
				commandCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				args := append([]string{"tools", "-m=cache", "-a1=" + pair[0], "-a2=" + pair[1]}, extra...)
				command := exec.CommandContext(commandCtx, binary, args...)
				command.Env = append(os.Environ(), "GF_GCFG_FILE="+configPath)
				output, err := command.CombinedOutput()
				if (err != nil) != fail || commandCtx.Err() != nil {
					t.Fatalf("migration command: expected failure=%v err=%v output=%s", fail, err, output)
				}
			}
			assertAbsent := func(adapter gcache.Adapter) {
				t.Helper()
				for _, key := range keys {
					if exists, err := adapter.Contains(ctx, key); err != nil || exists {
						t.Fatalf("unexpected cache entry %v: exists=%v err=%v", key, exists, err)
					}
				}
			}
			assertCopied := func(adapter gcache.Adapter) {
				t.Helper()
				for key, expected := range fixtures {
					value, err := adapter.Get(ctx, key)
					if err != nil || value == nil || value.IsNil() {
						t.Fatalf("missing copied key %s: %v", key, err)
					}
					normalize := func(raw string) any {
						decoder := json.NewDecoder(strings.NewReader(raw))
						decoder.UseNumber()
						var result any
						if decoder.Decode(&result) != nil {
							return raw
						}
						return result
					}
					want, err := json.Marshal(expected)
					if err != nil || !reflect.DeepEqual(normalize(value.String()), normalize(string(want))) {
						t.Fatalf("copied value differs for %s", key)
					}
					ttl, err := adapter.GetExpire(ctx, key)
					if err != nil {
						t.Fatal(err)
					}
					if strings.HasPrefix(key, "token:") || strings.HasPrefix(key, "token_session:") {
						end := time.Now().Add(ttl)
						if ttl <= 0 || end.After(expiration.Add(time.Second)) || end.Before(expiration.Add(-2*time.Second)) {
							t.Fatalf("expiration changed for %s: ttl=%v", key, ttl)
						}
					} else if ttl != 0 {
						t.Fatalf("permanent epoch/tombstone became expiring: %s ttl=%v", key, ttl)
					}
				}
			}

			run(false, "-a3=dry")
			assertAbsent(dst)
			assertCopied(src)
			run(false)
			assertCopied(dst)
			assertCopied(src)
			if _, err := dst.Remove(ctx, keys...); err != nil {
				t.Fatal(err)
			}
			if err := dst.Set(ctx, epochKey, "target-existing", 0); err != nil {
				t.Fatal(err)
			}
			run(true)
			value, err := dst.Get(ctx, epochKey)
			if err != nil || value.String() != "target-existing" {
				t.Fatal("default migration overwrote a conflicting destination")
			}
			if exists, err := dst.Contains(ctx, tokenKey); err != nil || exists {
				t.Fatal("conflict produced a partial token migration")
			}
			assertCopied(src)
			run(false, "-a3=overwrite", "-a4=delete-source")
			assertCopied(dst)
			assertAbsent(src)
		})
	}
}
