package queue

import (
	"context"
	"sync"
	"testing"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gcfg"
	"hotgo/internal/library/queue/disk"
)

func useQueueConfig(t *testing.T, content string) {
	t.Helper()
	cfg := g.Cfg()
	previous := cfg.GetAdapter()
	adapter, err := gcfg.NewAdapterContent(content)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAdapter(adapter)
	configOnce = sync.Once{}
	mqProducerInstanceMap = make(map[string]MqProducer)
	mqConsumerInstanceMap = make(map[string]MqConsumer)
	t.Cleanup(func() {
		cfg.SetAdapter(previous)
		configOnce = sync.Once{}
		mqProducerInstanceMap = make(map[string]MqProducer)
		mqConsumerInstanceMap = make(map[string]MqConsumer)
	})
}

func TestQueueSwitchExplicitFalseDisablesProducerConsumer(t *testing.T) {
	useQueueConfig(t, "queue:\n  switch: false\n  driver: disk\n  groupName: test\n")

	if queueEnabled() {
		t.Fatal("explicit switch:false must disable queue")
	}
	if _, err := InstanceProducer(); err == nil {
		t.Fatal("producer must be disabled when queue.switch=false")
	}
	if _, err := InstanceConsumer(); err == nil {
		t.Fatal("consumer must be disabled when queue.switch=false")
	}
}

func TestQueueSwitchMissingKeepsLegacyEnabled(t *testing.T) {
	useQueueConfig(t, "queue:\n  driver: disk\n  groupName: test\n")

	if !queueEnabled() {
		t.Fatal("missing switch must keep legacy enabled behavior")
	}
}

func TestQueueSwitchExplicitTrueEnables(t *testing.T) {
	useQueueConfig(t, "queue:\n  switch: true\n  driver: disk\n  groupName: test\n")

	if !queueEnabled() {
		t.Fatal("explicit switch:true must enable queue")
	}
}

func TestStartConsumersListenerRespectsSwitch(t *testing.T) {
	useQueueConfig(t, "queue:\n  switch: false\n")

	called := false
	RegisterConsumer(&switchTestConsumer{handle: func() { called = true }})
	StartConsumersListener(context.Background())
	if called {
		t.Fatal("consumer must not start when switch is off")
	}
}

type switchTestConsumer struct {
	handle func()
}

func (c *switchTestConsumer) GetTopic() string { return "switch-test-topic" }
func (c *switchTestConsumer) Handle(_ context.Context, _ MqMsg) error {
	c.handle()
	return nil
}

func TestInstanceMapsConcurrentAccess(t *testing.T) {
	dir := t.TempDir()
	useQueueConfig(t, "queue:\n  switch: true\n  driver: disk\n  groupName: race\n  disk:\n    path: "+dir+"\n    batchSize: 1\n    batchTime: 1\n    segmentSize: 1024\n    segmentLimit: 1\n")

	// 并发读/写实例 map，使用 -race 验证无数据竞争。disk 实例只保存配置，
	// 不会在注册阶段创建目录，因此不会触碰真实数据。
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = NewProducer("race-group")
			_, _ = NewConsumer("race-group")
		}(i)
	}
	wg.Wait()
}

func TestCloneDiskConfigAvoidsSharedPointer(t *testing.T) {
	original := &disk.Config{Path: "/tmp/x", GroupName: "a", BatchSize: 1, BatchTime: 1, SegmentSize: 1024, SegmentLimit: 1}
	clone := cloneDiskConfig(original)
	if clone == original {
		t.Fatal("clone must be a distinct pointer")
	}
	clone.GroupName = "b"
	if original.GroupName != "a" {
		t.Fatal("mutating clone changed original config")
	}
	if clone.Path != original.Path || clone.BatchSize != original.BatchSize {
		t.Fatal("clone lost configuration")
	}
	if cloneDiskConfig(nil) != nil {
		t.Fatal("nil config must clone to nil")
	}
}
