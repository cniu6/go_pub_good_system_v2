package payment

import (
	"context"
	"strings"
	"testing"

	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/payin"
)

func TestNotifyCallRecoversPanic(t *testing.T) {
	ncLock.Lock()
	old, had := notifyCall["panic-group-test"]
	notifyCall["panic-group-test"] = func(context.Context, *payin.NotifyCallFuncInp) error {
		panic("boom")
	}
	ncLock.Unlock()
	t.Cleanup(func() {
		ncLock.Lock()
		defer ncLock.Unlock()
		if had {
			notifyCall["panic-group-test"] = old
		} else {
			delete(notifyCall, "panic-group-test")
		}
	})

	err := NotifyCall(context.Background(), &payin.NotifyCallFuncInp{Pay: &entity.PayLog{OrderGroup: "panic-group-test"}})
	if err == nil {
		t.Fatal("panic in business callback must return an error")
	}
	if strings.Contains(err.Error(), "boom") {
		t.Fatalf("panic payload must not be echoed to caller: %v", err)
	}
}

func TestNotifyCallReturnsBusinessError(t *testing.T) {
	const group = "error-group-test"
	ncLock.Lock()
	old, had := notifyCall[group]
	notifyCall[group] = func(context.Context, *payin.NotifyCallFuncInp) error {
		return context.DeadlineExceeded
	}
	ncLock.Unlock()
	t.Cleanup(func() {
		ncLock.Lock()
		defer ncLock.Unlock()
		if had {
			notifyCall[group] = old
		} else {
			delete(notifyCall, group)
		}
	})

	err := NotifyCall(context.Background(), &payin.NotifyCallFuncInp{Pay: &entity.PayLog{OrderGroup: group}})
	if err == nil || err != context.DeadlineExceeded {
		t.Fatalf("business callback error must be returned unchanged, got %v", err)
	}
}
