package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/database/gredis"
)

// fakeRedis 内存版 Redis，只实现队列用到的命令与 TTL，用于离线回归。
type fakeRedis struct {
	mu       sync.Mutex
	lists    map[string][]string
	zsets    map[string]map[string]float64
	ttl      map[string]time.Time
	failRPOP map[string]bool
	failZAdd bool
}

func newFakeRedis() *fakeRedis {
	return &fakeRedis{
		lists:    make(map[string][]string),
		zsets:    make(map[string]map[string]float64),
		ttl:      make(map[string]time.Time),
		failRPOP: make(map[string]bool),
	}
}

func (f *fakeRedis) purge(key string) {
	if deadline, ok := f.ttl[key]; ok && time.Now().After(deadline) {
		delete(f.lists, key)
		delete(f.zsets, key)
		delete(f.ttl, key)
	}
}

func (f *fakeRedis) Do(_ context.Context, command string, args ...any) (*gvar.Var, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := strings.ToUpper(command)
	switch cmd {
	case "PING":
		return gvar.New("PONG"), nil
	case "LPUSH", "RPUSH":
		key := fmt.Sprint(args[0])
		f.purge(key)
		values := make([]string, 0, len(args)-1)
		for _, a := range args[1:] {
			buf, ok := a.([]byte)
			if ok {
				values = append(values, string(buf))
			} else {
				values = append(values, fmt.Sprint(a))
			}
		}
		if cmd == "LPUSH" {
			f.lists[key] = append(values, f.lists[key]...)
		} else {
			f.lists[key] = append(f.lists[key], values...)
		}
		return gvar.New(int64(len(f.lists[key]))), nil
	case "RPOP":
		key := fmt.Sprint(args[0])
		if f.failRPOP[key] {
			return nil, fmt.Errorf("simulated RPOP failure")
		}
		f.purge(key)
		list := f.lists[key]
		if len(list) == 0 {
			return gvar.New(nil), nil
		}
		val := list[len(list)-1]
		f.lists[key] = list[:len(list)-1]
		return gvar.New(val), nil
	case "EXPIRE":
		key := fmt.Sprint(args[0])
		sec, _ := strconv.ParseInt(fmt.Sprint(args[1]), 10, 64)
		f.ttl[key] = time.Now().Add(time.Duration(sec) * time.Second)
		return gvar.New(int64(1)), nil
	case "DEL":
		var n int64
		for _, a := range args {
			key := fmt.Sprint(a)
			if _, ok := f.lists[key]; ok {
				n++
			}
			if _, ok := f.zsets[key]; ok {
				n++
			}
			delete(f.lists, key)
			delete(f.zsets, key)
			delete(f.ttl, key)
		}
		return gvar.New(n), nil
	case "ZRANGEBYSCORE":
		key := fmt.Sprint(args[0])
		f.purge(key)
		minScore := parseScore(args[1])
		maxScore := parseScore(args[2])
		type memberScore struct {
			m string
			s float64
		}
		items := make([]memberScore, 0)
		for m, s := range f.zsets[key] {
			if s >= minScore && s <= maxScore {
				items = append(items, memberScore{m, s})
			}
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].s == items[j].s {
				return items[i].m < items[j].m
			}
			return items[i].s < items[j].s
		})
		limit := len(items)
		if len(args) >= 6 {
			limit, _ = strconv.Atoi(fmt.Sprint(args[5]))
		}
		if limit > len(items) {
			limit = len(items)
		}
		out := make([]string, 0, limit)
		for _, item := range items[:limit] {
			out = append(out, item.m)
		}
		return gvar.New(out), nil
	default:
		return nil, fmt.Errorf("unsupported command %s", cmd)
	}
}

func parseScore(v any) float64 {
	s := fmt.Sprint(v)
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func (f *fakeRedis) ZAdd(_ context.Context, key string, _ *gredis.ZAddOption, member gredis.ZAddMember, _ ...gredis.ZAddMember) (*gvar.Var, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failZAdd {
		return nil, fmt.Errorf("simulated ZAdd failure")
	}
	f.purge(key)
	if f.zsets[key] == nil {
		f.zsets[key] = make(map[string]float64)
	}
	f.zsets[key][fmt.Sprint(member.Member)] = member.Score
	return gvar.New(int64(1)), nil
}

func (f *fakeRedis) ZRem(_ context.Context, key string, member any, _ ...any) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.zsets[key], fmt.Sprint(member))
	return 1, nil
}

func (f *fakeRedis) LPop(_ context.Context, key string, _ ...int) (*gvar.Var, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purge(key)
	list := f.lists[key]
	if len(list) == 0 {
		return gvar.New(nil), nil
	}
	val := list[0]
	f.lists[key] = list[1:]
	return gvar.New(val), nil
}

func (f *fakeRedis) RPop(ctx context.Context, key string, count ...int) (*gvar.Var, error) {
	return f.Do(ctx, "RPOP", key)
}

func (f *fakeRedis) Expire(ctx context.Context, key string, seconds int64, _ ...gredis.ExpireOption) (int64, error) {
	v, err := f.Do(ctx, "EXPIRE", key, seconds)
	if err != nil {
		return 0, err
	}
	return v.Int64(), nil
}

func (f *fakeRedis) Del(ctx context.Context, keys ...string) (int64, error) {
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	v, err := f.Do(ctx, "DEL", args...)
	if err != nil {
		return 0, err
	}
	return v.Int64(), nil
}

func (f *fakeRedis) ttlOf(key string) (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.ttl[key]
	return t, ok
}

func (f *fakeRedis) listLen(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.lists[key])
}

func injectFakeRedis(t *testing.T) *fakeRedis {
	t.Helper()
	f := newFakeRedis()
	restore := SetRedisClientForTest(f)
	t.Cleanup(restore)
	return f
}

func TestRedisDelayIndexTTLNotEarlierThanMessage(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 10}, "ttl-group")
	_, err := mq.SendDelayMsg("topic-a", "hello", 300)
	if err != nil {
		t.Fatal(err)
	}
	indexKey := mq.genKey("ttl-group", "delay:topic-a")
	indexTTL, ok := f.ttlOf(indexKey)
	if !ok {
		t.Fatal("delay index must have TTL")
	}
	// 索引至少要比消息到期时间晚，不能被 timeout 提前清掉。
	minDeadline := time.Now().Add(300 * time.Second)
	if indexTTL.Before(minDeadline) {
		t.Fatalf("index TTL %v earlier than message due %v", indexTTL, minDeadline)
	}
}

func TestRedisDelayNotConsumedBeforeDue(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "delay-group")
	_, err := mq.SendDelayMsg("topic-b", "payload", 60)
	if err != nil {
		t.Fatal(err)
	}
	indexKey := mq.genKey("delay-group", "delay:topic-b")
	queueKey := mq.genKey("delay-group", "topic-b")
	msg, err := mq.popDueDelay(context.Background(), indexKey, "topic-b")
	if err != nil {
		t.Fatal(err)
	}
	if msg != nil {
		t.Fatal("delay message must not be consumed before due")
	}
	if f.listLen(queueKey) != 0 {
		t.Fatal("delay message must not enter instant queue before due")
	}
}

func TestRedisDelayConsumedAfterDue(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "due-group")
	sent, err := mq.SendDelayMsg("topic-c", "body", 1)
	if err != nil {
		t.Fatal(err)
	}
	// 手动把 zset 分数改到过去，模拟到期；不依赖真实 sleep。
	f.mu.Lock()
	indexKey := mq.genKey("due-group", "delay:topic-c")
	for member := range f.zsets[indexKey] {
		f.zsets[indexKey][member] = float64(time.Now().Unix() - 1)
	}
	f.mu.Unlock()

	msg, err := mq.popDueDelay(context.Background(), indexKey, "topic-c")
	if err != nil {
		t.Fatal(err)
	}
	if msg == nil || msg.MsgId != sent.MsgId {
		t.Fatalf("expected msg %s, got %+v", sent.MsgId, msg)
	}
}

func TestRedisRetryKeepsOriginalMsgIdAndDeadLetters(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "retry-group")
	original := MqMsg{RunType: ReceiveMsg, Topic: "topic-d", MsgId: "original-id", Body: []byte("x")}

	// 前几次失败进入延迟桶，MsgId 不变；每次重新读取时带上递增的 Retry。
	current := original
	for i := 1; i < redisMaxRetry; i++ {
		next := current
		next.Retry = i
		mq.handleFailure(context.Background(), mq.genKey("retry-group", "topic-d"), next, fmt.Errorf("boom"))
		current = next
	}
	delayed := 0
	f.mu.Lock()
	for key := range f.zsets {
		if strings.HasPrefix(key, mq.genKey("retry-group", "delay:")) {
			delayed++
		}
	}
	f.mu.Unlock()
	if delayed == 0 {
		t.Fatal("failed messages must enter delay buckets for retry")
	}

	// 超过上限进入死信，死信里保留原 MsgId。
	current.Retry = redisMaxRetry
	mq.handleFailure(context.Background(), mq.genKey("retry-group", "topic-d"), current, fmt.Errorf("boom"))
	deadKey := mq.redisDeadKey("topic-d")
	if f.listLen(deadKey) != 1 {
		t.Fatalf("dead letter list length = %d, want 1", f.listLen(deadKey))
	}
	data, err := f.Do(context.Background(), "RPOP", deadKey)
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Msg    MqMsg  `json:"msg"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(data.String()), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Msg.MsgId != original.MsgId {
		t.Fatalf("dead letter msgId = %s, want %s", entry.Msg.MsgId, original.MsgId)
	}
	if entry.Reason != "boom" {
		t.Fatalf("dead letter reason = %s", entry.Reason)
	}
}

func TestRedisBadPacketGoesToDeadLetter(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "bad-group")
	key := mq.genKey("bad-group", "topic-e")
	_, _ = f.Do(context.Background(), "LPUSH", key, []byte("not-json"))

	list, err := mq.loopReadQueue(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatal("bad packet must not be returned for consumption")
	}
	if f.listLen(mq.redisDeadKey("bad")) != 1 {
		t.Fatal("bad packet must be written to dead letter")
	}
}

func TestRedisLoopReadQueueSurvivesTransientFailure(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "fail-group")
	key := mq.genKey("fail-group", "topic-f")
	f.failRPOP[key] = true
	_, err := mq.loopReadQueue(context.Background(), key)
	if err == nil {
		t.Fatal("expected transient failure error")
	}
	// 下一次调用恢复正常，证明失败不会让消费者永久退出。
	f.failRPOP[key] = false
	_, err = mq.loopReadQueue(context.Background(), key)
	if err != nil {
		t.Fatalf("consumer must recover after transient failure: %v", err)
	}
}

func TestRedisConsumerStopsOnContextCancel(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "cancel-group")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		mq.loopInstant(ctx, mq.genKey("cancel-group", "topic-g"), "topic-g", func(MqMsg) error { return nil })
		mq.loopDelay(ctx, mq.genKey("cancel-group", "delay:topic-g"), mq.genKey("cancel-group", "topic-g"), "topic-g", func(MqMsg) error { return nil })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("consumer loops must exit on context cancel")
	}
	_ = f
}

func TestRedisRetryBackoffCapped(t *testing.T) {
	// 退避时间不应无限增长，上限 5 分钟。
	got := backoff(defaultDiskRetryBase, 100)
	if got > 5*time.Minute {
		t.Fatalf("backoff %v exceeds cap", got)
	}
}

// TestRedisFallbackDelayedMessageIsNotConsumedBeforeDue 延迟写入失败回落到即时队列的消息，
// 在退避到期前不能被立即处理，且应被重新放回延迟索引。
func TestRedisFallbackDelayedMessageIsNotConsumedBeforeDue(t *testing.T) {
	f := injectFakeRedis(t)
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "fallback-group")
	queueKey := mq.genKey("fallback-group", "topic-h")
	indexKey := mq.genKey("fallback-group", "delay:topic-h")

	// 回落消息带未来 ExecuteAt，直接进入即时队列尾部。
	msg := MqMsg{Topic: "topic-h", MsgId: "fallback-id", Body: []byte("x"), Retry: 1, ExecuteAt: time.Now().Add(time.Minute)}
	if err := mq.pushRaw(context.Background(), queueKey, msg); err != nil {
		t.Fatal(err)
	}

	consumed := make(chan MqMsg, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go mq.loopInstant(ctx, queueKey, "topic-h", func(m MqMsg) error {
		consumed <- m
		return nil
	})

	// 等待循环处理一次后，即时队列应为空，消息应回到延迟索引而不是被消费。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if f.listLen(queueKey) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case m := <-consumed:
		t.Fatalf("future retry message consumed before due: %+v", m)
	case <-time.After(200 * time.Millisecond):
	}
	f.mu.Lock()
	zsetSize := len(f.zsets[indexKey])
	f.mu.Unlock()
	if zsetSize != 1 {
		t.Fatalf("fallback message not restored to delay index: zsets=%d", zsetSize)
	}
}

// TestRedisFallbackStaysBoundedWhenDelayWriteFails 延迟索引仍不可写时，回落消息不会高速空转，
// 且消息不会丢失。
func TestRedisFallbackStaysBoundedWhenDelayWriteFails(t *testing.T) {
	f := injectFakeRedis(t)
	f.failZAdd = true
	mq := RegisterRedisMq(RedisOption{Timeout: 0}, "fallback-bounded")
	queueKey := mq.genKey("fallback-bounded", "topic-i")
	msg := MqMsg{Topic: "topic-i", MsgId: "bounded-id", Body: []byte("x"), ExecuteAt: time.Now().Add(time.Hour)}
	if err := mq.pushRaw(context.Background(), queueKey, msg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1300*time.Millisecond)
	defer cancel()
	calls := 0
	go mq.loopInstant(ctx, queueKey, "topic-i", func(m MqMsg) error {
		calls++
		return nil
	})
	<-ctx.Done()
	if calls != 0 {
		t.Fatalf("future message consumed %d times while delay write failing", calls)
	}
	if f.listLen(queueKey) != 1 {
		t.Fatalf("message lost during delay failure: queue len=%d", f.listLen(queueKey))
	}
}
