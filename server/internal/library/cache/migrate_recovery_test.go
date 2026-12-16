package cache

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/os/gcache"
)

type migrationFault struct {
	gcache.Adapter
	keys                                 []string
	readFault, deleteFault, restoreFault string
	cancel                               context.CancelFunc
}

func (a *migrationFault) KeysByPrefix(_ context.Context, prefix string) ([]string, error) {
	var result []string
	for _, key := range a.keys {
		if strings.HasPrefix(key, prefix) {
			result = append(result, key)
		}
	}
	return result, nil
}
func (a *migrationFault) Get(ctx context.Context, key any) (*gvar.Var, error) {
	if key == a.readFault {
		return nil, fmt.Errorf("read unavailable")
	}
	return a.Adapter.Get(ctx, key)
}
func (a *migrationFault) Remove(ctx context.Context, keys ...any) (*gvar.Var, error) {
	v, err := a.Adapter.Remove(ctx, keys...)
	if keys[0] == a.deleteFault {
		a.cancel()
		return nil, fmt.Errorf("lost delete acknowledgment")
	}
	return v, err
}
func (a *migrationFault) Set(ctx context.Context, key, value any, d time.Duration) error {
	if key == a.restoreFault {
		return fmt.Errorf("source unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.Adapter.Set(ctx, key, value, d)
}

func TestPreflightErrorsAreNotConflicts(t *testing.T) {
	ctx := context.Background()
	key := tokenTestKey("preflight")
	for _, source := range []bool{true, false} {
		src := &migrationFault{Adapter: gcache.NewAdapterMemory(), keys: []string{key}}
		dst := &migrationFault{Adapter: gcache.NewAdapterMemory()}
		if err := src.Set(ctx, key, "source", 0); err != nil {
			t.Fatal(err)
		}
		if source {
			src.readFault = key
		} else {
			dst.readFault = key
		}
		report, err := migrateAdapters(ctx, src, "redis", dst, "memory", MigrateOptions{DryRun: true})
		if err == nil || report.Failed != 1 || report.Conflicts != 0 || strings.Contains(err.Error(), "同名键冲突") || report.Copied != 0 {
			t.Fatalf("bad preflight failure: %v %+v", err, report)
		}
	}
}

func TestSourceDeleteFailureRestoresBothSidesOrKeepsVerifiedCopy(t *testing.T) {
	for _, failRestore := range []bool{false, true} {
		t.Run(fmt.Sprintf("unavailable=%v", failRestore), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			keys := []string{tokenTestKey("delete-a"), tokenTestKey("delete-b"), tokenTestKey("delete-c")}
			src := &migrationFault{Adapter: gcache.NewAdapterMemory(), keys: keys, deleteFault: keys[1], cancel: cancel}
			dst := gcache.NewAdapterMemory()
			for _, k := range keys {
				if err := src.Set(ctx, k, "value-"+k, time.Hour); err != nil {
					t.Fatal(err)
				}
			}
			if failRestore {
				src.restoreFault = keys[0]
			}
			if err := dst.Set(ctx, keys[1], "saved", 3*time.Hour); err != nil {
				t.Fatal(err)
			}
			report, err := migrateAdapters(ctx, src, "redis", dst, "memory", MigrateOptions{Overwrite: true, DeleteSource: true})
			if err == nil || !report.HasBlockingFailures() || report.DeletedSource != 1 {
				t.Fatalf("expected failed deletion: %+v, %v", report, err)
			}
			ctx = context.Background()
			for _, k := range keys {
				d, _ := dst.Get(ctx, k)
				if failRestore {
					if report.RolledBack != 0 || d.String() != "value-"+k {
						t.Fatalf("verified backup lost: %v %+v", d, report)
					}
					continue
				}
				s, _ := src.Get(ctx, k)
				if report.RestoredSource != 2 || report.RolledBack != 3 || s.String() != "value-"+k {
					t.Fatalf("source recovery: %v %+v", s, report)
				}
				if k == keys[1] {
					ttl, _ := dst.GetExpire(ctx, k)
					if d.String() != "saved" || ttl < 3*time.Hour-2*time.Second || ttl > 3*time.Hour {
						t.Fatalf("old target not restored: %v %v", d, ttl)
					}
				} else if d != nil && !d.IsNil() {
					t.Fatalf("new target remained: %v", d)
				}
			}
		})
	}
}

func TestMigrationDoesNotIgnoreTrailingText(t *testing.T) {
	if equivalentValue("123-abc", "123-xyz") {
		t.Fatal("a JSON prefix cannot establish value equality")
	}
}
