package websocket

import (
	"testing"

	"hotgo/internal/consts"
	"hotgo/internal/model"
)

func TestUserBroadcastMatchesApplicationAndUser(t *testing.T) {
	admin := &Client{User: &model.Identity{Id: 7, App: consts.AppAdmin}}
	api := &Client{User: &model.Identity{Id: 7, App: consts.AppApi}}
	message := &UserWResponse{App: consts.AppAdmin, UserID: 7}

	if !userBroadcastMatches(admin, message) {
		t.Fatal("admin session did not match its targeted application")
	}
	if userBroadcastMatches(api, message) {
		t.Fatal("same user ID in another application received the message")
	}
	if userBroadcastMatches(nil, message) || userBroadcastMatches(admin, nil) {
		t.Fatal("incomplete user broadcast unexpectedly matched")
	}
}

// TestSendQueueDropIsObservable 慢消费者队列满时丢弃必须可观测，便于后端补偿与监控。
func TestSendQueueDropIsObservable(t *testing.T) {
	c := &Client{
		ID:          "drop-observable",
		Send:        make(chan *WResponse, 1),
		closeSignal: make(chan struct{}, 1),
		done:        make(chan struct{}),
	}
	c.Send <- &WResponse{Event: "first"}
	c.SendMsg(&WResponse{Event: "notice", Data: "secret"})
	c.SendMsg(&WResponse{Event: "second", Data: "secret"})

	count, events := c.DroppedMessages()
	if count != 2 {
		t.Fatalf("dropped=%d, want 2", count)
	}
	if len(events) != 2 || events[0] != "notice" || events[1] != "second" {
		t.Fatalf("dropped events snapshot=%v", events)
	}
	// 快照不可被调用方改写。
	events[0] = "tampered"
	if _, snap := c.DroppedMessages(); snap[0] != "notice" {
		t.Fatal("DroppedMessages returned a mutable internal slice")
	}
}

// TestDroppedEventsRingIsBounded 最近丢弃事件列表有上限，慢消费者不能无限占用内存。
func TestDroppedEventsRingIsBounded(t *testing.T) {
	c := &Client{
		ID:          "drop-bounded",
		Send:        make(chan *WResponse, 1),
		closeSignal: make(chan struct{}, 1),
		done:        make(chan struct{}),
	}
	c.Send <- &WResponse{Event: "first"}
	for i := 0; i < maxDroppedEvents+5; i++ {
		c.SendMsg(&WResponse{Event: "overflow"})
	}
	count, events := c.DroppedMessages()
	if count != uint64(maxDroppedEvents+5) {
		t.Fatalf("dropped=%d", count)
	}
	if len(events) != maxDroppedEvents {
		t.Fatalf("recent events=%d, want %d", len(events), maxDroppedEvents)
	}
}
