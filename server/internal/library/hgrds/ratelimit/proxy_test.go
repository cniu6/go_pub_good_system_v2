package ratelimit

import "testing"

func TestEffectiveTrustedProxiesSnapshotIsolated(t *testing.T) {
	previous, had := EffectiveTrustedProxies()
	t.Cleanup(func() {
		if had {
			SetEffectiveTrustedProxies(previous)
		}
	})
	// 恢复未初始化状态无法直接通过导出 API 做到，保持当前进程内已发布快照即可。
	values := []string{"192.0.2.10", "198.51.100.0/24"}
	SetEffectiveTrustedProxies(values)
	values[0] = "203.0.113.1"
	got, ok := EffectiveTrustedProxies()
	if !ok || len(got) != 2 || got[0] != "192.0.2.10" {
		t.Fatalf("snapshot was mutated through caller slice: %v %v", got, ok)
	}
	got[0] = "203.0.113.2"
	again, _ := EffectiveTrustedProxies()
	if again[0] != "192.0.2.10" {
		t.Fatalf("snapshot leaked mutable slice: %v", again)
	}
}
