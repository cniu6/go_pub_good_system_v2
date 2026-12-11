// 进程内令牌桶限速，用于没有 Redis 的开发/单机环境。
// 只有在单实例部署时语义才正确，多实例请使用 Redis 限速。
package ratelimit

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

var errInvalidBucket = errors.New("invalid rate limit bucket")

// Memory 进程内令牌桶集合
type Memory struct {
	mu      sync.Mutex
	buckets map[string]*memoryBucket
}

type memoryBucket struct {
	tokens  float64
	updated time.Time
}

// NewMemory 创建进程内限速器
func NewMemory() *Memory {
	return &Memory{buckets: make(map[string]*memoryBucket)}
}

// Allow 消耗一个令牌，语义与 Redis 版 Allow 一致
func (l *Memory) Allow(_ context.Context, key string, rate float64, burst int64) (Result, error) {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) || burst <= 0 {
		return Result{}, errInvalidBucket
	}
	// 与 Redis 版保持同样的下限，避免除零和极端配置
	if rate < 0.001 {
		return Result{}, errInvalidBucket
	}

	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		b = &memoryBucket{tokens: float64(burst), updated: now}
		l.buckets[key] = b
	} else {
		elapsed := now.Sub(b.updated).Seconds()
		if elapsed > 0 {
			b.tokens = math.Min(float64(burst), b.tokens+elapsed*rate)
			b.updated = now
		}
	}

	if b.tokens < 1 {
		waitMS := int64(math.Ceil((1 - b.tokens) / rate * 1000))
		return Result{Allowed: false, RetryAfterMS: waitMS}, nil
	}
	b.tokens -= 1
	return Result{Allowed: true}, nil
}

// Cleanup 清理长时间未使用的桶，避免开发环境长期运行时内存持续增长
func (l *Memory) Cleanup(idle time.Duration) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, b := range l.buckets {
		if now.Sub(b.updated) > idle {
			delete(l.buckets, key)
		}
	}
}
