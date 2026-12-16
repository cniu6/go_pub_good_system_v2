// Package lock
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package lock

import (
	"context"
	"sync"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/util/guid"
)

// Config 锁配置
type Config struct {
	ttl             time.Duration
	tryLockInterval time.Duration
}

// Lock 同一实例只能成功加锁一次。未取得锁时可以继续重试。
type Lock struct {
	Config
	randomValue string
	eval        func(context.Context, string, ...any) (*gvar.Var, error)
	mu          sync.Mutex
	stop        context.CancelFunc
	done        chan struct{}
	released    bool
}

func NewConfig(ttl, tryLockInterval time.Duration) *Config {
	return &Config{ttl: ttl, tryLockInterval: tryLockInterval}
}

func (lc *Config) Mutex(resource string) *Lock {
	return &Lock{
		Config: *lc, randomValue: guid.S(),
		eval: func(ctx context.Context, script string, args ...any) (*gvar.Var, error) {
			return g.Redis().GroupScript().Eval(ctx, script, 1, []string{resource}, args)
		},
	}
}

// Lock 阻塞加锁
func (l *Lock) Lock(ctx context.Context) error {
	if l.tryLockInterval <= 0 {
		return gerror.New("分布式锁重试间隔必须大于零")
	}
	ticker := time.NewTicker(l.tryLockInterval)
	defer ticker.Stop()
	for {
		if err := l.TryLock(ctx); !gerror.Is(err, ErrLockFailed) {
			return err
		}
		select {
		case <-ctx.Done():
			return ErrTimeout
		case <-ticker.C:
		}
	}
}

// TryLock 尝试获取锁，成功后才启动续期。
func (l *Lock) TryLock(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stop != nil {
		return ErrUsed
	}
	if l.ttl < time.Millisecond {
		return gerror.New("分布式锁过期时间不得小于一毫秒")
	}
	result, err := l.eval(ctx, lockScript, l.randomValue, l.ttl.Milliseconds())
	if err != nil {
		return err
	}
	if result.String() != "OK" {
		return ErrLockFailed
	}
	watch, stop := context.WithCancel(context.Background())
	l.stop, l.done = stop, make(chan struct{})
	go l.startWatchDog(watch)
	return nil
}

// Unlock 即使解锁请求超时也要终止续期，让残留锁自然过期。
func (l *Lock) Unlock(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stop == nil || l.released {
		return ErrNotExist
	}
	l.stop()
	<-l.done
	result, err := l.eval(ctx, unlockScript, l.randomValue)
	if err != nil {
		// 释放结果未知，允许使用原所有者标识再次尝试解锁。
		return err
	}
	l.released = true
	switch result.Int() {
	case 1:
		return nil
	case 2:
		return ErrNotCaller
	default:
		return ErrNotExist
	}
}

func (l *Lock) LockFunc(ctx context.Context, f func()) (err error) {
	if err = l.Lock(ctx); err != nil {
		return err
	}
	defer func() { err = l.Unlock(ctx) }()
	f()
	return nil
}

func (l *Lock) TryLockFunc(ctx context.Context, f func()) (err error) {
	if err = l.TryLock(ctx); err != nil {
		return err
	}
	defer func() { err = l.Unlock(ctx) }()
	f()
	return nil
}

func (l *Lock) startWatchDog(ctx context.Context) {
	defer close(l.done)
	interval := l.ttl / 3
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			renewCtx, cancel := context.WithTimeout(ctx, interval)
			result, err := l.eval(renewCtx, renewalScript, l.ttl.Milliseconds(), l.randomValue)
			cancel()
			if err != nil || result.Int() != 1 {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

var defaultMutex = NewConfig(DefaultTTL, DefaultTryLockInterval)

func Mutex(resource string) *Lock {
	return defaultMutex.Mutex(resource)
}
