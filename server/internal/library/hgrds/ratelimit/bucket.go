package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/gogf/gf/v2/frame/g"
)

const bucketScript = `
local now = redis.call('TIME')
local now_ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
local rate_milli = tonumber(ARGV[1])
local burst_milli = tonumber(ARGV[2])
local ttl_ms = tonumber(ARGV[3])
local state = redis.call('HMGET', KEYS[1], 'tokens', 'updated')
local tokens = tonumber(state[1])
local updated = tonumber(state[2])
if tokens == nil or updated == nil then
  tokens = burst_milli
  updated = now_ms
else
  if now_ms < updated then now_ms = updated end
  local elapsed = now_ms - updated
  tokens = math.min(burst_milli, tokens + elapsed * rate_milli / 1000)
end
if tokens < 1000 then
  local wait_ms = math.ceil((1000 - tokens) * 1000 / rate_milli)
  redis.call('HSET', KEYS[1], 'tokens', tokens, 'updated', now_ms)
  redis.call('PEXPIRE', KEYS[1], ttl_ms)
  return {0, wait_ms}
end
tokens = tokens - 1000
redis.call('HSET', KEYS[1], 'tokens', tokens, 'updated', now_ms)
redis.call('PEXPIRE', KEYS[1], ttl_ms)
return {1, 0}
`

// Result describes an atomic token bucket decision.
type Result struct {
	Allowed      bool
	RetryAfterMS int64
}

// Allow consumes one token from a Redis-shared bucket. Redis server time keeps
// nodes from disagreeing about refill time, while millitokens retain fractions.
func Allow(ctx context.Context, key string, rate float64, burst int64) (Result, error) {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) || burst <= 0 {
		return Result{}, errors.New("invalid rate limit bucket")
	}
	const maxRate = 1_000_000.0
	const maxBurst = int64(1_000_000_000)
	if rate > maxRate || burst > maxBurst {
		return Result{}, errors.New("rate limit bucket exceeds supported range")
	}

	if rate < 0.001 {
		return Result{}, errors.New("rate limit must be at least 0.001 requests per second")
	}
	// 保留小数部分，让 Redis 的补充速度与计算过期时间时使用的速率一致。
	rateMilli := rate * 1000
	burstMilli := burst * 1000
	ttlMillis := bucketTTLMillis(rate, burst)

	digest := sha256.Sum256([]byte(key))
	redisKey := fmt.Sprintf("hotgo:rate:%s", hex.EncodeToString(digest[:]))
	value, err := g.Redis().GroupScript().Eval(ctx, bucketScript, 1, []string{redisKey}, []interface{}{rateMilli, burstMilli, ttlMillis})
	if err != nil {
		return Result{}, err
	}
	values := value.Interfaces()
	if len(values) != 2 {
		return Result{}, errors.New("unexpected rate limit script result")
	}
	allowed := strings.TrimSpace(fmt.Sprint(values[0])) == "1"
	waitMillis, err := parseInteger(values[1])
	if err != nil {
		return Result{}, err
	}
	return Result{Allowed: allowed, RetryAfterMS: waitMillis}, nil
}

func bucketTTLMillis(rate float64, burst int64) int64 {
	return int64(math.Ceil((float64(burst)/rate + 60) * 1000))
}

func parseInteger(value interface{}) (int64, error) {
	var result int64
	if _, err := fmt.Sscan(fmt.Sprint(value), &result); err != nil {
		return 0, err
	}
	return result, nil
}
