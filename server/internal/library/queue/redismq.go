// Package queue
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strconv"
	"sync"
	"time"

	"github.com/gogf/gf/v2/container/gvar"
	"github.com/gogf/gf/v2/database/gredis"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"hotgo/utility/encrypt"
)

const (
	redisDelayPollInterval = 300 * time.Millisecond
	redisRetryPollInterval = time.Second
	// 延迟索引的额外保留时间：索引必须比桶内消息活得更久，否则消息会永远留在孤立的桶里。
	redisDelayIndexGrace = 24 * time.Hour
	// Redis 延迟写入失败回落即时队列后的最小等待，防止确定性失败高速空转。
	redisUnavailableBackoff = time.Second
	// redis 重试次数与磁盘队列保持一致。
	redisMaxRetry = defaultDiskRetry
)

// redisClientFn 允许测试注入离线 Redis 客户端；生产默认使用全局 g.Redis()。
var redisClientFn = func() redisClient { return g.Redis() }

// redisClient 是队列用到的 Redis 能力子集。g.Redis() 与 gredis.Redis 都实现此接口。
type redisClient interface {
	Do(ctx context.Context, command string, args ...any) (*gvar.Var, error)
	ZAdd(ctx context.Context, key string, option *gredis.ZAddOption, member gredis.ZAddMember, members ...gredis.ZAddMember) (*gvar.Var, error)
	ZRem(ctx context.Context, key string, member any, members ...any) (int64, error)
	LPop(ctx context.Context, key string, count ...int) (*gvar.Var, error)
	RPop(ctx context.Context, key string, count ...int) (*gvar.Var, error)
	Expire(ctx context.Context, key string, seconds int64, option ...gredis.ExpireOption) (int64, error)
	Del(ctx context.Context, keys ...string) (int64, error)
}

type RedisMq struct {
	poolName  string
	groupName string
	timeout   int64
}

type RedisOption struct {
	Timeout int64
}

// SendMsg 按字符串类型生产数据
func (r *RedisMq) SendMsg(topic string, body string) (mqMsg MqMsg, err error) {
	return r.SendByteMsg(topic, []byte(body))
}

// SendByteMsg 生产数据
func (r *RedisMq) SendByteMsg(topic string, body []byte) (mqMsg MqMsg, err error) {
	if r.poolName == "" {
		return mqMsg, gerror.New("RedisMq producer not register")
	}
	if topic == "" {
		return mqMsg, gerror.New("RedisMq topic is empty")
	}

	mqMsg = MqMsg{
		RunType:   SendMsg,
		Topic:     topic,
		MsgId:     getRandMsgId(),
		Body:      body,
		Timestamp: time.Now(),
	}

	data, err := json.Marshal(mqMsg)
	if err != nil {
		return
	}

	key := r.genKey(r.groupName, topic)
	conn := redisClientFn()
	if _, err = conn.Do(ctx, "LPUSH", key, data); err != nil {
		return
	}
	if r.timeout > 0 {
		if _, err = conn.Expire(ctx, key, r.timeout); err != nil {
			// 消息已经入队，超时设置失败只记录，避免重投造成重复。
			Logger().Warningf(ctx, "redis mq expire err:%+v key:%s", err, key)
			err = nil
		}
	}
	return
}

// SendDelayMsg 原生 redis 延迟队列：zset 只保存到期时间索引，消息体存独立 list，
// 只有到期后消费者才会把消息投到即时队列。zset 不是可消费的 list，不能绕过到期时间读取。
func (r *RedisMq) SendDelayMsg(topic string, body string, delaySecond int64) (mqMsg MqMsg, err error) {
	if delaySecond < 1 {
		return r.SendMsg(topic, body)
	}
	if r.poolName == "" {
		err = gerror.New("SendDelayMsg RedisMq not register")
		return
	}
	if topic == "" {
		err = gerror.New("SendDelayMsg RedisMq topic is empty")
		return
	}

	mqMsg = MqMsg{
		RunType:   SendMsg,
		Topic:     topic,
		MsgId:     getRandMsgId(),
		Body:      []byte(body),
		Timestamp: time.Now(),
	}

	data, err := json.Marshal(mqMsg)
	if err != nil {
		return
	}

	var (
		conn = redisClientFn()
		key  = r.genKey(r.groupName, "delay:"+topic)
		// 向上取整，避免 Unix 秒截断导致不足 delaySecond 就被消费。
		expireSecond = unixAtLeast(time.Now().Add(time.Duration(delaySecond) * time.Second))
		timePiece    = fmt.Sprintf("%s:%d:%s", key, expireSecond, mqMsg.MsgId)
		z            = gredis.ZAddMember{Score: float64(expireSecond), Member: timePiece}
	)

	// 先写消息体再写索引：索引可见时消息必然已经存在。
	if _, err = conn.Do(ctx, "RPUSH", timePiece, data); err != nil {
		return
	}
	if _, err = conn.ZAdd(ctx, key, &gredis.ZAddOption{}, z); err != nil {
		// 索引写失败会留下孤立桶，直接清理，避免泄漏。
		_, _ = conn.Del(ctx, timePiece)
		return
	}

	// 桶与索引的 TTL 不能早于消息到期；超时配置只用于限制空闲残留。
	ttl := r.keyTTL(delaySecond)
	if ttl > 0 {
		if _, e := conn.Expire(ctx, timePiece, ttl); e != nil {
			Logger().Warningf(ctx, "redis delay expire bucket err:%+v key:%s", e, timePiece)
		}
		if _, e := conn.Expire(ctx, key, ttl); e != nil {
			Logger().Warningf(ctx, "redis delay expire index err:%+v key:%s", e, key)
		}
	}
	return
}

// keyTTL 返回队列键的安全过期秒数。0 表示不设置过期。
func (r *RedisMq) keyTTL(delaySecond int64) int64 {
	if r.timeout <= 0 {
		return 0
	}
	return r.timeout + delaySecond + int64(redisDelayIndexGrace/time.Second)
}

// ListenReceiveMsgDo 消费数据。两个 goroutine 随消费上下文退出，故障退避重试不退出进程。
func (r *RedisMq) ListenReceiveMsgDo(topic string, receiveDo func(mqMsg MqMsg) error) (err error) {
	if r.poolName == "" {
		return gerror.New("RedisMq consumer not register")
	}
	if topic == "" {
		return gerror.New("RedisMq topic is empty")
	}

	ctx, release := beginConsumer()
	defer release()

	var (
		key  = r.genKey(r.groupName, topic)
		key2 = r.genKey(r.groupName, "delay:"+topic)
		wg   sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		r.loopInstant(ctx, key, topic, receiveDo)
	}()
	go func() {
		defer wg.Done()
		r.loopDelay(ctx, key2, key, topic, receiveDo)
	}()
	wg.Wait()
	return nil
}

// loopInstant 轮询即时队列；短暂故障下一轮再试，不再因为一次 RPOP 失败就永久退出。
func (r *RedisMq) loopInstant(ctx context.Context, key, topic string, receiveDo func(MqMsg) error) {
	ticker := time.NewTicker(redisDelayPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		list, err := r.loopReadQueue(ctx, key)
		if err != nil {
			Logger().Warningf(ctx, "redis mq read instant queue err:%+v topic:%v", err, topic)
		}
		for _, mqMsg := range list {
			if ctx.Err() != nil {
				return
			}
			// 退避未到期的消息（例如延迟写入失败后回落到即时队列的重试消息）不能立即处理，
			// 放回延迟索引；延迟写入仍失败时短暂等待后再投，避免空转。
			if !mqMsg.ExecuteAt.IsZero() && mqMsg.ExecuteAt.After(time.Now()) {
				if err := r.sendDelayRaw(ctx, mqMsg, time.Until(mqMsg.ExecuteAt)); err != nil {
					Logger().Warningf(ctx, "redis mq re-delay message err:%+v msgId:%v", err, mqMsg.MsgId)
					// 先把消息放回队列再等待，消息始终留在 Redis 中，进程退出也不会丢失。
					if pushErr := r.pushRaw(context.Background(), key, mqMsg); pushErr != nil {
						Logger().Warningf(ctx, "redis mq requeue delayed message err:%+v msgId:%v", pushErr, mqMsg.MsgId)
					}
					if !sleepQueue(ctx, redisUnavailableBackoff) {
						return
					}
				}
				continue
			}
			if err := safeReceiveDo(receiveDo, mqMsg); err != nil {
				Logger().Warningf(ctx, "redis mq consumer message fail topic:%v, msgId:%v, err:%+v", mqMsg.Topic, mqMsg.MsgId, err)
				r.handleFailure(ctx, key, mqMsg, err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// loopDelay 轮询 zset 索引；到期后从桶中取消息，再投递到即时队列。
func (r *RedisMq) loopDelay(ctx context.Context, indexKey, queueKey, topic string, receiveDo func(MqMsg) error) {
	ticker := time.NewTicker(redisDelayPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		mqMsg, err := r.popDueDelay(ctx, indexKey, topic)
		if err != nil {
			Logger().Warningf(ctx, "redis mq read delay queue err:%+v topic:%v", err, topic)
		}
		if mqMsg != nil {
			// 到期消息进入即时队列，由即时循环统一消费和重试。
			if err := r.pushRaw(ctx, queueKey, *mqMsg); err != nil {
				Logger().Warningf(ctx, "redis mq delay deliver err:%+v msgId:%v", err, mqMsg.MsgId)
				// 投递失败时放回延迟索引，下一轮再试，绝不静默丢消息。
				// 用独立上下文，避免退出信号取消 ctx 时把已取出的消息丢失。
				r.restoreDelay(context.Background(), indexKey, *mqMsg)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// 生成队列key
func (r *RedisMq) genKey(groupName string, topic string) string {
	return fmt.Sprintf("queue:%s_%s", groupName, topic)
}

// redisDeadKey 死信队列键，可用 LRANGE 查看。
func (r *RedisMq) redisDeadKey(topic string) string {
	return r.genKey(r.groupName, "dead:"+topic)
}

// pushRaw 序列化并 LPUSH；失败时返回错误，由调用方决定恢复策略。
func (r *RedisMq) pushRaw(ctx context.Context, key string, mqMsg MqMsg) error {
	data, err := json.Marshal(mqMsg)
	if err != nil {
		return gerror.Wrap(err, "redis mq marshal message fail")
	}
	if _, err = redisClientFn().Do(ctx, "LPUSH", key, data); err != nil {
		return gerror.Wrap(err, "redis mq LPUSH fail")
	}
	return nil
}

// handleFailure 失败消息保留原 MsgId；达到上限后进可查询的死信队列，否则按退避时间重新延迟。
func (r *RedisMq) handleFailure(ctx context.Context, queueKey string, mqMsg MqMsg, handleErr error) {
	// 失败后的写入不能因消费退出信号被取消，否则消息既没消费成功也没写回队列。
	writeCtx := context.Background()
	mqMsg.Retry++
	if mqMsg.Retry > redisMaxRetry {
		entry := map[string]any{
			"msg":    mqMsg,
			"reason": handleErr.Error(),
			"at":     time.Now().Format(time.RFC3339),
		}
		if data, err := json.Marshal(entry); err == nil {
			if _, err := redisClientFn().Do(writeCtx, "RPUSH", r.redisDeadKey(mqMsg.Topic), data); err != nil {
				Logger().Warningf(ctx, "redis mq dead letter err:%+v msgId:%v", err, mqMsg.MsgId)
			}
		}
		return
	}
	backoff := backoff(defaultDiskRetryBase, mqMsg.Retry)
	mqMsg.ExecuteAt = time.Now().Add(backoff)
	// 用原 MsgId 生成新的延迟桶，保证重试链路可追溯。
	if err := r.sendDelayRaw(writeCtx, mqMsg, backoff); err != nil {
		Logger().Warningf(ctx, "redis mq retry delay err:%+v msgId:%v", err, mqMsg.MsgId)
		// 延迟写入失败时直接放回即时队列尾部；消费循环看到未来的 ExecuteAt 会再次尝试延迟，
		// 不在退避期内立即消费。
		if pushErr := r.pushRaw(writeCtx, queueKey, mqMsg); pushErr != nil {
			Logger().Warningf(ctx, "redis mq retry fallback err:%+v msgId:%v", pushErr, mqMsg.MsgId)
		}
	}
}

// sendDelayRaw 用已有 MsgId 写入延迟桶，供失败重试使用。
func (r *RedisMq) sendDelayRaw(ctx context.Context, mqMsg MqMsg, delay time.Duration) error {
	delaySecond := int64(delay / time.Second)
	if delaySecond < 1 {
		delaySecond = 1
	}
	data, err := json.Marshal(mqMsg)
	if err != nil {
		return err
	}
	conn := redisClientFn()
	key := r.genKey(r.groupName, "delay:"+mqMsg.Topic)
	at := unixAtLeast(time.Now().Add(delay))
	timePiece := fmt.Sprintf("%s:%d:%s", key, at, mqMsg.MsgId)
	if _, err = conn.Do(ctx, "RPUSH", timePiece, data); err != nil {
		return err
	}
	if _, err = conn.ZAdd(ctx, key, &gredis.ZAddOption{}, gredis.ZAddMember{Score: float64(at), Member: timePiece}); err != nil {
		_, _ = conn.Del(ctx, timePiece)
		return err
	}
	if ttl := r.keyTTL(delaySecond); ttl > 0 {
		_, _ = conn.Expire(ctx, timePiece, ttl)
		_, _ = conn.Expire(ctx, key, ttl)
	}
	return nil
}

// restoreDelay 延迟投递失败时按原 MsgId 放回延迟索引。
func (r *RedisMq) restoreDelay(ctx context.Context, indexKey string, mqMsg MqMsg) {
	delay := time.Second
	if !mqMsg.ExecuteAt.IsZero() && mqMsg.ExecuteAt.After(time.Now()) {
		delay = time.Until(mqMsg.ExecuteAt)
	}
	if err := r.sendDelayRaw(ctx, mqMsg, delay); err != nil {
		Logger().Warningf(ctx, "redis mq restore delay err:%+v msgId:%v", err, mqMsg.MsgId)
	}
}

// loopReadQueue 清空即时队列；扫描到坏包时写入死信，避免静默丢弃或阻塞后续消息。
func (r *RedisMq) loopReadQueue(ctx context.Context, key string) (mqMsgList []MqMsg, err error) {
	conn := redisClientFn()
	for {
		select {
		case <-ctx.Done():
			return mqMsgList, nil
		default:
		}
		data, e := conn.RPop(ctx, key)
		if e != nil {
			return mqMsgList, e
		}
		if data.IsNil() || data.String() == "" {
			return mqMsgList, nil
		}
		var mqMsg MqMsg
		if e = data.Scan(&mqMsg); e != nil || mqMsg.MsgId == "" {
			r.appendBadPacket(ctx, data, e)
			continue
		}
		mqMsgList = append(mqMsgList, mqMsg)
	}
}

// appendBadPacket 记录无法解析的消息体，便于人工排查。
func (r *RedisMq) appendBadPacket(ctx context.Context, data *gvar.Var, reason error) {
	reasonText := "bad message"
	if reason != nil {
		reasonText = reason.Error()
	}
	entry := map[string]any{
		"payload": data.String(),
		"reason":  reasonText,
		"at":      time.Now().Format(time.RFC3339),
	}
	if buf, err := json.Marshal(entry); err == nil {
		if _, err := redisClientFn().Do(ctx, "RPUSH", r.redisDeadKey("bad"), buf); err != nil {
			Logger().Warningf(ctx, "redis mq bad packet dead letter err:%+v", err)
		}
	}
}

// popDueDelay 原子取出一条到期的消息。索引与桶分离后，只有到期索引才会被读取。
func (r *RedisMq) popDueDelay(ctx context.Context, key, topic string) (*MqMsg, error) {
	conn := redisClientFn()
	now := time.Now().Unix()
	vals, err := conn.Do(ctx, "ZRANGEBYSCORE", key, "0", strconv.FormatInt(now, 10), "LIMIT", 0, 1)
	if err != nil {
		return nil, err
	}
	members := vals.Strings()
	if len(members) == 0 {
		return nil, nil
	}
	bucket := members[0]
	data, err := conn.LPop(ctx, bucket)
	if err != nil {
		return nil, err
	}
	if data.IsNil() || data.String() == "" {
		// 桶空说明消息已被取走或异常；只移除索引，不消费空数据。
		_, _ = conn.ZRem(ctx, key, bucket)
		_, _ = conn.Del(ctx, bucket)
		return nil, nil
	}
	var mqMsg MqMsg
	if err = data.Scan(&mqMsg); err != nil || mqMsg.MsgId == "" {
		entry := map[string]any{"payload": data.String(), "reason": "bad delayed message", "at": time.Now().Format(time.RFC3339)}
		if buf, e := json.Marshal(entry); e == nil {
			_, _ = conn.Do(ctx, "RPUSH", r.redisDeadKey("bad"), buf)
		}
		_, _ = conn.ZRem(ctx, key, bucket)
		_, _ = conn.Del(ctx, bucket)
		return nil, nil
	}
	if _, err = conn.ZRem(ctx, key, bucket); err != nil {
		return nil, err
	}
	_, _ = conn.Del(ctx, bucket)
	return &mqMsg, nil
}

func RegisterRedisMqProducer(connOpt RedisOption, groupName string) (client MqProducer) {
	return RegisterRedisMq(connOpt, groupName)
}

// RegisterRedisMqConsumer 注册消费者
func RegisterRedisMqConsumer(connOpt RedisOption, groupName string) (client MqConsumer) {
	return RegisterRedisMq(connOpt, groupName)
}

// RegisterRedisMq 注册redis实例
func RegisterRedisMq(connOpt RedisOption, groupName string) *RedisMq {
	return &RedisMq{
		poolName:  encrypt.Md5ToString(fmt.Sprintf("%s-%d", groupName, time.Now().UnixNano())),
		groupName: groupName,
		timeout:   connOpt.Timeout,
	}
}

func getRandMsgId() string {
	radium := rand.Intn(999) + 1
	timeCode := time.Now().UnixNano()
	return fmt.Sprintf("%d%.4d", timeCode, radium)
}

// SetRedisClientForTest 仅供测试注入 Redis 客户端。
func SetRedisClientForTest(client redisClient) func() {
	previous := redisClientFn
	if client == nil {
		redisClientFn = func() redisClient { return g.Redis() }
	} else {
		redisClientFn = func() redisClient { return client }
	}
	return func() { redisClientFn = previous }
}

// sleepQueue 等待指定时间或消费退出；返回 false 表示收到退出信号。
func sleepQueue(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
