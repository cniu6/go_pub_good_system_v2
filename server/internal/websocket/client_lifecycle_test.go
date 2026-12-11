package websocket

import (
	"sync"
	"testing"
	"time"

	"hotgo/internal/consts"
	"hotgo/internal/model"
)

func TestWriterClosesWithClosedQueueAndFullUnregister(t *testing.T) {
	setupWSTestEnv(t)
	previous := clientManager
	clientManager = NewClientManager()
	t.Cleanup(func() { clientManager = previous })
	for i := 0; i < cap(clientManager.Unregister); i++ {
		clientManager.Unregister <- &Client{}
	}
	user, header := newTestIdentity(t, 92003)
	writeGate := make(chan struct{})
	pair := newWSClientPairWithWriteStart(t, header, user, writeGate)
	close(pair.client.Send)
	close(writeGate)

	select {
	case <-pair.writeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("writer blocked after queue closure")
	}
	if !pair.client.isClosed() || clientManager.InClient(pair.client) || len(clientManager.GetUserClient(user.Id)) != 0 {
		t.Fatal("writer did not close and unregister the connection")
	}
}

func TestHeartbeatConcurrentReaders(t *testing.T) {
	client := &Client{}
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for n := uint64(1); n <= 100; n++ {
				client.Heartbeat(n)
				_ = client.GetHeartbeatTime()
				_ = client.IsHeartbeatTimeout(n)
				_ = client.Context()
			}
		}()
	}
	workers.Wait()
	client.Heartbeat(100)
	if client.GetHeartbeatTime() != 100 || client.IsHeartbeatTimeout(100) || !client.IsHeartbeatTimeout(100+heartbeatExpirationTime) {
		t.Fatal("heartbeat timestamp or expiry boundary is incorrect")
	}
}

func TestRegisterDoesNotRetainClosedConnection(t *testing.T) {
	manager := NewClientManager()
	client := &Client{
		ID: "already-closed", done: make(chan struct{}),
		User: &model.Identity{Id: 92004, App: consts.AppAdmin},
	}
	client.close()
	manager.EventRegister(client)
	if manager.InClient(client) || len(manager.GetUserClient(client.User.Id)) != 0 {
		t.Fatal("registration retained an already-closed connection")
	}
}
