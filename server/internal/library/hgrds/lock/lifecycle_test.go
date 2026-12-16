package lock

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
)

func TestUnlockStopsRenewalEvenOnFailure(t *testing.T) {
	l := NewConfig(90*time.Millisecond, time.Millisecond).Mutex("test")
	started := make(chan struct{}, 1)
	var calls atomic.Int32
	failure := errors.New("unconfirmed release")
	l.eval = func(ctx context.Context, script string, args ...any) (*gvar.Var, error) {
		switch script {
		case lockScript:
			if args[1] != int64(90) {
				t.Errorf("TTL in milliseconds: %v", args[1])
			}
			return gvar.New("OK"), nil
		case renewalScript:
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return nil, ctx.Err()
		default:
			select {
			case <-l.done:
			default:
				t.Error("unlocked with active renewal")
			}
			if calls.Add(1) == 1 {
				return nil, failure
			}
			return gvar.New(1), nil
		}
	}
	ctx := context.Background()
	err := l.LockFunc(ctx, func() {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("renewal never started")
		}
	})
	if !errors.Is(err, failure) {
		t.Fatalf("release error not propagated: %v", err)
	}
	if err := l.Unlock(ctx); err != nil {
		t.Fatal(err)
	}
	if l.Unlock(ctx) != ErrNotExist || l.TryLock(ctx) != ErrUsed || calls.Load() != 2 {
		t.Fatal("lock instance reused or double-released")
	}
}

func TestConcurrentUnlockIsSingleUse(t *testing.T) {
	for _, code := range []int{0, 1, 2} {
		l := Mutex("test")
		var calls atomic.Int32
		l.eval = func(_ context.Context, script string, _ ...any) (*gvar.Var, error) {
			if script == lockScript {
				return gvar.New("OK"), nil
			}
			calls.Add(1)
			return gvar.New(code), nil
		}
		ctx := context.Background()
		if err := l.TryLock(ctx); err != nil {
			t.Fatal(err)
		}
		results := make(chan error, 2)
		for range 2 {
			go func() { results <- l.Unlock(ctx) }()
		}
		a, b := <-results, <-results
		if a == ErrNotExist {
			a, b = b, a
		}
		if calls.Load() != 1 || a != []error{ErrNotExist, nil, ErrNotCaller}[code] || b != ErrNotExist {
			t.Fatalf("result %d: %v %v, calls=%d", code, a, b, calls.Load())
		}
	}
}

func TestBadConfigAndContendedLock(t *testing.T) {
	ctx := context.Background()
	if NewConfig(0, time.Second).Mutex("test").TryLock(ctx) == nil || NewConfig(time.Second, 0).Mutex("test").Lock(ctx) == nil {
		t.Fatal("invalid config accepted")
	}
	l := Mutex("test")
	l.eval = func(context.Context, string, ...any) (*gvar.Var, error) { return gvar.New(0), nil }
	if l.TryLockFunc(ctx, func() { t.Fatal("ran without acquiring") }) != ErrLockFailed || l.Unlock(ctx) != ErrNotExist {
		t.Fatal("contended lock started a lease")
	}
}
