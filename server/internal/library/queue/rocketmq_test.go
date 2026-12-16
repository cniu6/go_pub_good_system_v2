package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/apache/rocketmq-client-go/v2/consumer"
	"github.com/apache/rocketmq-client-go/v2/primitive"
	"github.com/gogf/gf/v2/os/grpool"
)

type failPool struct{}

func (failPool) Add(context.Context, grpool.Func) error { return errors.New("pool closed") }

type syncPool struct{}

func (syncPool) Add(ctx context.Context, f grpool.Func) error {
	f(ctx)
	return nil
}

func TestRocketBatchAddFailureDoesNotBlockAndRetries(t *testing.T) {
	msgs := []*primitive.MessageExt{
		{Message: primitive.Message{Topic: "t", Body: []byte("a")}},
		{Message: primitive.Message{Topic: "t", Body: []byte("b")}},
	}
	msgs[0].MsgId = "id-1"
	msgs[1].MsgId = "id-2"

	done := make(chan consumer.ConsumeResult, 1)
	go func() {
		ret, _ := handleRocketBatch(context.Background(), "t", msgs, failPool{}, func(MqMsg) error { return nil })
		done <- ret
	}()
	select {
	case ret := <-done:
		if ret != consumer.ConsumeRetryLater {
			t.Fatalf("Add failure must retry, got %v", ret)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wg.Wait blocked on Add failure")
	}
}

func TestRocketBatchPerMessageResult(t *testing.T) {
	msgs := []*primitive.MessageExt{{Message: primitive.Message{Topic: "t", Body: []byte("a")}}}
	msgs[0].MsgId = "id-1"

	ret, err := handleRocketBatch(context.Background(), "t", msgs, syncPool{}, func(msg MqMsg) error {
		if msg.MsgId != "id-1" {
			t.Fatalf("wrong msgId: %s", msg.MsgId)
		}
		return errors.New("handle failed")
	})
	if err != nil {
		t.Fatal(err)
	}
	if ret != consumer.ConsumeRetryLater {
		t.Fatalf("handler failure must retry, got %v", ret)
	}

	okRet, _ := handleRocketBatch(context.Background(), "t", msgs, syncPool{}, func(MqMsg) error { return nil })
	if okRet != consumer.ConsumeSuccess {
		t.Fatalf("success must ack, got %v", okRet)
	}
}
