package queue

import (
	"context"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

func TestRabbitQueueNamesAreGroupScoped(t *testing.T) {
	// 同主题不同组必须使用不同队列名，避免共享 exchange 时跨组投递。
	a := rabbitQueueName("group-a", "order")
	b := rabbitQueueName("group-b", "order")
	if a == b {
		t.Fatalf("queue names must differ across groups: %s", a)
	}
	if v, ok := rabbitPublishHeaders(MqMsg{MsgId: "id-1", Retry: 2})["x-msg-id"]; !ok || v != "id-1" {
		t.Fatal("publish headers must carry original message id")
	}
}

func TestRabbitRetryHeadersRestoreOriginalMsgId(t *testing.T) {
	msg := MqMsg{MsgId: "generated-id", Topic: "topic", Retry: 0}
	headers := amqp.Table{"x-msg-id": "original-id", "x-retry": int32(3)}
	if err := (&RabbitMq{}).retryFromHeaders(headers, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.MsgId != "original-id" {
		t.Fatalf("msgId = %s, want original-id", msg.MsgId)
	}
	if msg.Retry != 3 {
		t.Fatalf("retry = %d, want 3", msg.Retry)
	}
}

func TestRabbitRetryQueueNames(t *testing.T) {
	if got := rabbitRetryQueueName("g", "t", 5); got != "g.t.retry.5s" {
		t.Fatalf("retry queue name = %s", got)
	}
	if got := rabbitDeadQueueName("g", "t"); got != "g.t.dead" {
		t.Fatalf("dead queue name = %s", got)
	}
}

func TestRabbitMaxRetryBounded(t *testing.T) {
	if rabbitMaxRetry <= 0 || rabbitMaxRetry > 20 {
		t.Fatalf("rabbitMaxRetry = %d, expected a bounded retry count", rabbitMaxRetry)
	}
	// 退避不超过 5 分钟，避免无限即时重投。
	if d := backoff(defaultDiskRetryBase, rabbitMaxRetry); d > 5*time.Minute {
		t.Fatalf("backoff = %v exceeds cap", d)
	}
}

type rabbitFakeNacker struct {
	multiple bool
	requeue  bool
	calls    int
}

func (f *rabbitFakeNacker) Nack(multiple, requeue bool) error {
	f.multiple, f.requeue = multiple, requeue
	f.calls++
	return nil
}

func TestRabbitPublishFailureRequeuesOriginalAfterBackoff(t *testing.T) {
	delivery := &rabbitFakeNacker{}
	delay := 15 * time.Millisecond
	started := time.Now()
	if err := requeueRabbitAfterPublishFailure(context.Background(), delivery, delay); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < delay {
		t.Fatalf("requeued after %v, want at least %v of global message backoff", elapsed, delay)
	}
	if delivery.calls != 1 || delivery.multiple || !delivery.requeue {
		t.Fatalf("Nack calls=%d multiple=%v requeue=%v, want one single-message requeue", delivery.calls, delivery.multiple, delivery.requeue)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	stoppedDelivery := &rabbitFakeNacker{}
	if err := requeueRabbitAfterPublishFailure(canceled, stoppedDelivery, time.Second); err == nil {
		t.Fatal("shutdown context should stop delayed requeue")
	}
	if stoppedDelivery.calls != 0 {
		t.Fatal("shutdown should leave the original unacked for channel-close redelivery")
	}
}
