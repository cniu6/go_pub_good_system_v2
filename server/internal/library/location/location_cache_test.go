package location

import (
	"context"
	"testing"
	"time"
)

func TestGetLocationInputValidationAndLocalIP(t *testing.T) {
	ctx := context.Background()
	if _, err := GetLocation(ctx, "not-an-ip"); err == nil {
		t.Fatal("invalid ip must still return an error")
	}
	data, err := GetLocation(ctx, "127.0.0.1")
	if err != nil || data != nil {
		t.Fatalf("local ip expected nil data and nil err, got data=%+v err=%v", data, err)
	}
}

func TestGetLocationCacheHitDoesNotBlockOnGlobalLock(t *testing.T) {
	cachedIP := "203.0.113.10"
	cache.SetIpCache(cachedIP, &IpLocationData{Ip: cachedIP, ProvinceCode: 7})

	cache.Lock()
	defer cache.Unlock()

	done := make(chan error, 1)
	go func() {
		data, err := GetLocation(context.Background(), cachedIP)
		if err == nil && (data == nil || data.ProvinceCode != 7) {
			t.Errorf("unexpected cached data: %+v", data)
		}
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cache hit blocked by global lock")
	}
}
