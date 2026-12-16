package queue

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hotgo/internal/library/queue/disk"
)

func tempDiskConfig(t *testing.T) *disk.Config {
	t.Helper()
	return &disk.Config{
		Path:          filepath.Join(t.TempDir(), "diskqueue"),
		GroupName:     "test-group",
		BatchSize:     1,
		BatchTime:     time.Second,
		SegmentSize:   1024 * 1024,
		SegmentLimit:  10,
		Retry:         2,
		RetryInterval: 1,
	}
}

func TestDiskDelayPathUsesConfiguredGroupAndTopic(t *testing.T) {
	cfg := tempDiskConfig(t)
	delayPath := delayFilePath(cfg, "order")
	if want := filepath.Join(cfg.Path, cfg.GroupName, "_delay", "order.json"); delayPath != want {
		t.Fatalf("delay path = %s, want %s", delayPath, want)
	}
	deadPath := deadFilePath(cfg, "order")
	if want := filepath.Join(cfg.Path, cfg.GroupName, "_dead", "order.jsonl"); deadPath != want {
		t.Fatalf("dead path = %s, want %s", deadPath, want)
	}
}

func TestDiskDelayAndDeadLetter(t *testing.T) {
	cfg := tempDiskConfig(t)
	msg := MqMsg{Topic: "order", MsgId: "id-1", Body: []byte("payload"), ExecuteAt: time.Now().Add(time.Hour)}
	if err := delayAdd(cfg, "order", msg); err != nil {
		t.Fatal(err)
	}
	// 未到期不能取出。
	popped, ok, err := delayPop(cfg, "order", time.Now())
	if err != nil || ok {
		t.Fatalf("future message must stay in delay file: ok=%v err=%v", ok, err)
	}
	popped, ok, err = delayPop(cfg, "order", time.Now().Add(2*time.Hour))
	if err != nil || !ok || popped.MsgId != "id-1" {
		t.Fatalf("due message not popped: %+v ok=%v err=%v", popped, ok, err)
	}

	if err := appendDeadLetter(cfg, "order", []byte(`{"msg_id":"bad"}`), "bad message"); err != nil {
		t.Fatal(err)
	}
	buf, err := os.ReadFile(deadFilePath(cfg, "order"))
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Reason  string `json:"reason"`
		Payload string `json:"payload"`
	}
	if err := json.Unmarshal(buf[:len(buf)-1], &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Reason != "bad message" {
		t.Fatalf("dead letter reason = %s", entry.Reason)
	}
}

func TestDiskConsumerRetryAndDeadLetter(t *testing.T) {
	cfg := tempDiskConfig(t)
	consumer, err := RegisterDiskMqConsumer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	d := consumer.(*DiskConsumerMq)
	original := MqMsg{Topic: "order", MsgId: "keep-id", Body: []byte("x")}

	for i := 1; i <= d.maxRetry; i++ {
		next := original
		next.Retry = i
		// finish 会把失败消息写入延迟文件；commit 为空表示已从日志读取。
		d.finish("order", next, errors.New("boom"), nil)
	}
	// 超过上限后进入死信，MsgId 保留。
	over := original
	over.Retry = d.maxRetry
	d.finish("order", over, errors.New("boom"), nil)

	buf, err := os.ReadFile(deadFilePath(cfg, "order"))
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Reason  string `json:"reason"`
		Payload string `json:"payload"`
	}
	// 取最后一行。
	lines := splitLines(string(buf))
	if len(lines) == 0 {
		t.Fatal("dead letter empty")
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &entry); err != nil {
		t.Fatal(err)
	}
	var msg MqMsg
	if err := json.Unmarshal([]byte(entry.Payload), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.MsgId != "keep-id" {
		t.Fatalf("dead letter msgId = %s, want keep-id", msg.MsgId)
	}
	if msg.Retry != d.maxRetry+1 {
		t.Fatalf("dead letter retry = %d, want %d", msg.Retry, d.maxRetry+1)
	}
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

func TestDiskQueueDefaultsAvoidTickerPanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	q, err := disk.New(&disk.Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	q.Close()
}
