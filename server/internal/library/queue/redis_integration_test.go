package queue

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/gogf/gf/contrib/nosql/redis/v2"
	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
)

// TestRedisQueueIntegration 是 opt-in 的真实 Redis 回归，只连接新建的隔离回环测试库。
//
//	HOTGO_REDIS_INTEGRATION=1 \
//	HOTGO_CACHE_REDIS_ADDR=127.0.0.1:<isolated-port> \
//	HOTGO_CACHE_REDIS_DB=15 \
//	go test -count=1 -run TestRedisQueueIntegration -v ./internal/library/queue/
//
// 要求：地址为回环、db>=10；不会连接现有业务库，不会使用 KEYS，清理只用 SCAN + 精确前缀。
func TestRedisQueueIntegration(t *testing.T) {
	if os.Getenv("HOTGO_REDIS_INTEGRATION") != "1" {
		t.Skip("set HOTGO_REDIS_INTEGRATION=1 with isolated loopback Redis env")
	}
	addr := os.Getenv("HOTGO_CACHE_REDIS_ADDR")
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("bad HOTGO_CACHE_REDIS_ADDR %q: %v", addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		t.Fatalf("redis integration requires loopback address, got %q", addr)
	}
	db, dbErr := strconv.Atoi(os.Getenv("HOTGO_CACHE_REDIS_DB"))
	if dbErr != nil || db < 10 {
		t.Fatal("redis integration requires HOTGO_CACHE_REDIS_DB >= 10 (isolated test db)")
	}

	// 显式装载配置，避免依赖外部 GF_GCFG_FILE 或 gins 的缓存实例。
	cfgJSON := fmt.Sprintf(`{"queue":{"switch":true,"driver":"redis","groupName":"it"},"redis":{"default":{"address":%q,"db":%d,"pass":%q}}}`, addr, db, os.Getenv("HOTGO_CACHE_REDIS_PASS"))
	adapter, err := gcfg.NewAdapterContent(cfgJSON)
	if err != nil {
		t.Fatal(err)
	}
	cfg := g.Cfg()
	previousCfg := cfg.GetAdapter()
	cfg.SetAdapter(adapter)
	t.Cleanup(func() { cfg.SetAdapter(previousCfg) })

	// 使用独立命名的 Redis 实例，确保 adapter 来自上面的配置，避免全局缓存污染。
	group := "it-" + getRandMsgId()
	gredis.SetConfig(&gredis.Config{Address: addr, Db: db, Pass: os.Getenv("HOTGO_CACHE_REDIS_PASS")}, group)
	conn := gredis.Instance(group)
	restore := SetRedisClientForTest(conn)
	t.Cleanup(restore)

	ctx := context.Background()
	if _, err := conn.Do(ctx, "PING"); err != nil {
		t.Fatalf("isolated redis ping failed: %v", err)
	}

	prefix := "queue:" + group + "_"
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, group)
	defer func() {
		var cursor uint64
		for {
			next, keys, scanErr := conn.Scan(ctx, cursor, gredis.ScanOption{Match: prefix + "*", Count: 100})
			if scanErr != nil {
				t.Logf("scan cleanup failed: %v", scanErr)
				return
			}
			for _, k := range keys {
				if strings.HasPrefix(k, prefix) {
					_, _ = conn.Do(ctx, "DEL", k)
				}
			}
			if next == 0 {
				break
			}
			cursor = next
		}
	}()

	topic := "delay"
	sent, err := mq.SendDelayMsg(topic, "hello", 2)
	if err != nil {
		t.Fatal(err)
	}
	indexKey := mq.genKey(group, "delay:"+topic)
	queueKey := mq.genKey(group, topic)

	// 到期前 zset 存在但即时队列为空，证明没有把 zset 当 list 消费。
	immediate, err := mq.popDueDelay(ctx, indexKey, topic)
	if err != nil {
		t.Fatal(err)
	}
	if immediate != nil {
		t.Fatal("delay message consumed before due")
	}
	if n, _ := conn.Do(ctx, "LLEN", queueKey); n.Int64() != 0 {
		t.Fatalf("instant queue length before due = %d", n.Int64())
	}

	// 到期后可从索引取出并投递到即时队列（分数向上取整，2 秒 + 500ms 避免临界提前消费）。
	time.Sleep(2500 * time.Millisecond)
	msg, err := mq.popDueDelay(ctx, indexKey, topic)
	if err != nil {
		t.Fatal(err)
	}
	if msg == nil || msg.MsgId != sent.MsgId {
		t.Fatalf("delay msg mismatch: %+v", msg)
	}
	if err := mq.pushRaw(ctx, queueKey, *msg); err != nil {
		t.Fatal(err)
	}

	// 重试保留 MsgId，超过上限进死信。
	current := *msg
	for i := 1; i <= redisMaxRetry; i++ {
		current.Retry = i
		mq.handleFailure(ctx, queueKey, current, errRetryForTest)
	}
	deadKey := mq.redisDeadKey(topic)
	dead, err := conn.Do(ctx, "LLEN", deadKey)
	if err != nil {
		t.Fatal(err)
	}
	if dead.Int64() != 1 {
		t.Fatalf("dead letter length = %d, want 1", dead.Int64())
	}
}

func TestRedisTimestampRoundingDoesNotConsumeEarly(t *testing.T) {
	// zset 分数按 Unix 秒存储，测试确认到期时间向上取整，避免不足一秒的延迟被提前消费。
	at := time.Now().Add(1500 * time.Millisecond)
	rounded := unixAtLeast(at)
	if time.Unix(rounded, 0).Before(at) {
		t.Fatalf("rounded time %d earlier than due %v", rounded, at)
	}
}

var errRetryForTest = &testError{"integration retry"}

type testError struct{ msg string }

func (e *testError) Error() string { return e.msg }
