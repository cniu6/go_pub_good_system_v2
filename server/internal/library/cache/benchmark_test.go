package cache

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/drivers/mysql/v2"
	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"
	_ "github.com/gogf/gf/contrib/nosql/redis/v2"
	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/os/gcache"
	"github.com/gogf/gf/v2/util/grand"
	"hotgo/internal/library/cache/file"
	"hotgo/internal/library/cache/sqlcache"
)

const benchmarkPrefix = "bench:cache:"

// BenchmarkAdapterSetGet uses a small fixed local sample; it is not a throughput or concurrency claim.
// Memory/File run by default; Redis/SQL require HOTGO_CACHE_BENCHMARK=1,
// an explicit loopback Redis DB >= 10, and a loopback hotgo_cache_acceptance SQL database.
func BenchmarkAdapterSetGet(b *testing.B) {
	ctx := context.Background()

	b.Run("Memory", func(b *testing.B) {
		benchmarkAdapterSetGet(b, ctx, gcache.NewAdapterMemory(), "memory")
	})
	b.Run("File", func(b *testing.B) {
		benchmarkAdapterSetGet(b, ctx, file.NewAdapterFile(b.TempDir()), "file")
	})
	if os.Getenv("HOTGO_CACHE_BENCHMARK") != "1" {
		return
	}

	redisAdapter, redisClient := benchmarkRedisAdapter(b, ctx)
	b.Cleanup(func() { _ = redisClient.Close(ctx) })
	b.Run("Redis", func(b *testing.B) {
		benchmarkAdapterSetGet(b, ctx, redisAdapter, "redis")
	})

	sqlAdapter := benchmarkSQLAdapter(b, ctx)
	b.Run("SQL", func(b *testing.B) {
		benchmarkAdapterSetGet(b, ctx, sqlAdapter, "sql")
	})
}

func benchmarkAdapterSetGet(b *testing.B, ctx context.Context, adapter gcache.Adapter, name string) {
	value := map[string]any{"marker": "benchmark", "count": 1}
	key := benchmarkPrefix + name + ":" + grand.S(12) + ":" + strconv.FormatInt(time.Now().UnixNano(), 10)
	b.Cleanup(func() {
		if _, err := adapter.Remove(ctx, key); err != nil {
			b.Errorf("cleanup %s: %v", name, err)
		}
	})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := adapter.Set(ctx, key, value, time.Minute); err != nil {
			b.Fatalf("%s Set: %v", name, err)
		}
		got, err := adapter.Get(ctx, key)
		if err != nil {
			b.Fatalf("%s Get: %v", name, err)
		}
		if got == nil || got.IsNil() || got.String() == "" {
			b.Fatalf("%s Get returned no value", name)
		}
	}
	b.StopTimer()
}

func benchmarkRedisAdapter(b *testing.B, ctx context.Context) (gcache.Adapter, *gredis.Redis) {
	address := os.Getenv("HOTGO_CACHE_REDIS_ADDR")
	host, port, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		b.Fatal("benchmark Redis requires an explicit loopback HOTGO_CACHE_REDIS_ADDR")
	}
	if _, err := strconv.Atoi(port); err != nil {
		b.Fatal("benchmark Redis address has an invalid port")
	}
	db, err := strconv.Atoi(os.Getenv("HOTGO_CACHE_REDIS_DB"))
	if err != nil || db < 10 {
		b.Fatal("benchmark Redis requires a dedicated HOTGO_CACHE_REDIS_DB numbered 10 or higher")
	}
	config := &gredis.Config{Address: address, Db: db, Pass: os.Getenv("HOTGO_CACHE_REDIS_PASS")}
	client, err := gredis.New(config)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := client.Do(ctx, "PING"); err != nil {
		_ = client.Close(ctx)
		b.Fatal(err)
	}
	return gcache.NewAdapterRedis(client), client
}

func benchmarkSQLAdapter(b *testing.B, ctx context.Context) gcache.Adapter {
	dialect, dsn := os.Getenv("HOTGO_SQLCACHE_DIALECT"), os.Getenv("HOTGO_SQLCACHE_DSN")
	if !sqlcache.IsSupported(dialect) {
		b.Fatal("benchmark SQL requires HOTGO_SQLCACHE_DIALECT=mysql or pgsql")
	}
	db, err := gdb.New(gdb.ConfigNode{Type: dialect, Link: dsn})
	if err != nil {
		b.Fatal(err)
	}
	config := db.GetConfig()
	ip := net.ParseIP(config.Host)
	if ip == nil || !ip.IsLoopback() || config.Name != "hotgo_cache_acceptance" {
		b.Fatal("benchmark SQL requires loopback hotgo_cache_acceptance")
	}
	adapter := sqlcache.New(db).(*sqlcache.Adapter)
	if err := adapter.EnsureTable(ctx); err != nil {
		b.Fatalf("prepare SQL cache table: %v", err)
	}
	return adapter
}
