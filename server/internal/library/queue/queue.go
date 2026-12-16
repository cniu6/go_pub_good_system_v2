// Package queue
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package queue

import (
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gctx"
	"hotgo/internal/library/queue/disk"
	"hotgo/utility/charset"
	"sync"
	"time"
)

type MqProducer interface {
	SendMsg(topic string, body string) (mqMsg MqMsg, err error)
	SendByteMsg(topic string, body []byte) (mqMsg MqMsg, err error)
	SendDelayMsg(topic string, body string, delay int64) (mqMsg MqMsg, err error)
}

type MqConsumer interface {
	ListenReceiveMsgDo(topic string, receiveDo func(mqMsg MqMsg) error) (err error)
}

const (
	_ = iota
	SendMsg
	ReceiveMsg
)

type Config struct {
	// Switch 显式 false 时停用队列的生产与消费；未配置时保持旧行为（视为开启）。
	Switch    bool   `json:"switch"`
	Driver    string `json:"driver"`
	GroupName string `json:"groupName"`
	Redis     RedisConf
	Rocketmq  RocketmqConf
	Kafka     KafkaConf
	Rabbitmq  RabbitmqConf
	Disk      *disk.Config
	Pgsql     *PgsqlConf `json:"pgsql"`
}

// PgsqlConf PostgreSQL 队列。单进程消费，语义与磁盘队列一致。
type PgsqlConf struct {
	Retry         int `json:"retry"`
	RetryInterval int `json:"retryInterval"`
}

type RedisConf struct {
	Timeout int64 `json:"timeout"`
}

type RocketmqConf struct {
	NameSrvAdders []string `json:"nameSrvAdders"`
	AccessKey     string   `json:"accessKey"`
	SecretKey     string   `json:"secretKey"`
	BrokerAddr    string   `json:"brokerAddr"`
	Retry         int      `json:"retry"`
	LogLevel      string   `json:"logLevel"`
}

type KafkaConf struct {
	Address       []string `json:"address"`
	Version       string   `json:"version"`
	RandClient    bool     `json:"randClient"`
	MultiConsumer bool     `json:"multiConsumer"`
}

type RabbitmqConf struct {
	Address  string `json:"address"`
	Exchange string `json:"exchange"`
	Prefetch int    `json:"prefetch"`
}

type MqMsg struct {
	RunType   int       `json:"run_type"`
	Topic     string    `json:"topic"`
	MsgId     string    `json:"msg_id"`
	Offset    int64     `json:"offset"`
	Partition int32     `json:"partition"`
	Timestamp time.Time `json:"timestamp"`
	Body      []byte    `json:"body"`
	Retry     int       `json:"retry,omitempty"`
	ExecuteAt time.Time `json:"execute_at,omitempty"`
}

var (
	ctx                   = gctx.GetInitCtx()
	mqProducerInstanceMap = make(map[string]MqProducer)
	mqConsumerInstanceMap = make(map[string]MqConsumer)
	// producerMu 与 consumerMu 分别保护各自的实例 map；互斥量不再与驱动创建共用，
	// 避免慢连接阻塞另一类实例查询。
	producerMu sync.RWMutex
	consumerMu sync.RWMutex
	configOnce sync.Once
	config     Config
)

// cfg 按需加载队列配置，包初始化不强依赖配置文件，测试等场景可无配置引用本包
func cfg() *Config {
	configOnce.Do(func() {
		if err := g.Cfg().MustGet(ctx, "queue").Scan(&config); err != nil {
			Logger().Warningf(ctx, "queue init err:%+v", err)
		}
	})
	return &config
}

// Enabled 返回队列是否启用：显式 queue.switch=false 停用，未配置时保持兼容默认开启。
// 供日志等调用方在推送前判断，避免依赖模糊的推送失败。
func Enabled() bool {
	return queueEnabled()
}

// queueEnabled 解析开关：显式 queue.switch=false 停用生产/消费，未配置时保持兼容默认开启。
func queueEnabled() bool {
	node := g.Cfg().MustGet(ctx, "queue.switch")
	if node.IsNil() {
		return true // 未配置时兼容旧行为
	}
	return node.Bool()
}

// InstanceConsumer 实例化消费者
func InstanceConsumer() (mqClient MqConsumer, err error) {
	if !queueEnabled() {
		return nil, gerror.New("queue switch is off")
	}
	return NewConsumer(cfg().GroupName)
}

// InstanceProducer 实例化生产者
func InstanceProducer() (mqClient MqProducer, err error) {
	if !queueEnabled() {
		return nil, gerror.New("queue switch is off")
	}
	return NewProducer(cfg().GroupName)
}

// NewProducer 初始化生产者实例
func NewProducer(groupName string) (mqClient MqProducer, err error) {
	if groupName == "" {
		err = gerror.New("mq groupName is empty.")
		return
	}

	producerMu.RLock()
	item, ok := mqProducerInstanceMap[groupName]
	producerMu.RUnlock()
	if ok {
		return item, nil
	}

	switch cfg().Driver {
	case "rocketmq":
		if len(cfg().Rocketmq.NameSrvAdders) == 0 {
			err = gerror.New("queue.rocketmq.nameSrvAdders is empty.")
			return
		}
		mqClient, err = RegisterRocketProducer()
	case "kafka":
		if len(cfg().Kafka.Address) == 0 {
			err = gerror.New("queue kafka address is not support")
			return
		}
		mqClient, err = RegisterKafkaProducer(KafkaConfig{
			Brokers: cfg().Kafka.Address,
			GroupID: groupName,
			Version: cfg().Kafka.Version,
		})
	case "rabbitmq":
		if cfg().Rabbitmq.Address == "" {
			err = gerror.New("queue.rabbitmq.address is empty.")
			return
		}
		mqClient, err = RegisterRabbitMqProducer(groupName)
	case "redis":
		if _, err = g.Redis().Do(ctx, "ping"); err == nil {
			mqClient = RegisterRedisMqProducer(RedisOption{
				Timeout: cfg().Redis.Timeout,
			}, groupName)
		}

	case "disk":
		// disk 配置在实例间共享，写 GroupName 会串组；复制一份再注入组名。
		diskConf := cloneDiskConfig(cfg().Disk)
		if diskConf == nil {
			err = gerror.New("queue.disk config is empty")
			return
		}
		diskConf.GroupName = groupName
		mqClient, err = RegisterDiskMqProducer(diskConf)
	case "pgsql":
		mqClient, err = RegisterPgsqlMqProducer(cfg().Pgsql)
	default:
		err = gerror.New("queue driver is not support")
	}

	if err != nil {
		return
	}

	producerMu.Lock()
	defer producerMu.Unlock()
	if item, ok := mqProducerInstanceMap[groupName]; ok {
		return item, nil
	}
	mqProducerInstanceMap[groupName] = mqClient
	return
}

// NewConsumer 初始化消费者实例
func NewConsumer(groupName string) (mqClient MqConsumer, err error) {
	if groupName == "" {
		err = gerror.New("mq groupName is empty.")
		return
	}

	switch cfg().Driver {
	case "rocketmq":
		if len(cfg().Rocketmq.NameSrvAdders) == 0 {
			err = gerror.New("queue.rocketmq.nameSrvAdders is empty.")
			return
		}
		mqClient, err = RegisterRocketConsumer()
	case "kafka":
		if len(cfg().Kafka.Address) == 0 {
			err = gerror.New("queue kafka address is not support")
			return
		}

		randTag := string(charset.RandomCreateBytes(6))
		// 是否支持创建多个消费者
		if !cfg().Kafka.MultiConsumer {
			randTag = "001"
		}

		consumerMu.RLock()
		item, ok := mqConsumerInstanceMap[groupName+"-"+randTag]
		consumerMu.RUnlock()
		if ok {
			return item, nil
		}

		clientId := "hotgo-consumer-" + groupName
		if cfg().Kafka.RandClient {
			clientId += "-" + randTag
		}

		mqClient, err = RegisterKafkaMqConsumer(KafkaConfig{
			Brokers:  cfg().Kafka.Address,
			GroupID:  groupName,
			Version:  cfg().Kafka.Version,
			ClientId: clientId,
		})
	case "rabbitmq":
		if cfg().Rabbitmq.Address == "" {
			err = gerror.New("queue.rabbitmq.address is empty.")
			return
		}
		mqClient, err = RegisterRabbitMqConsumer(groupName)
	case "redis":
		if _, err = g.Redis().Do(ctx, "ping"); err == nil {
			mqClient = RegisterRedisMqConsumer(RedisOption{
				Timeout: cfg().Redis.Timeout,
			}, groupName)
		}
	case "disk":
		diskConf := cloneDiskConfig(cfg().Disk)
		if diskConf == nil {
			err = gerror.New("queue.disk config is empty")
			return
		}
		diskConf.GroupName = groupName
		mqClient, err = RegisterDiskMqConsumer(diskConf)
	case "pgsql":
		mqClient, err = RegisterPgsqlMqConsumer(cfg().Pgsql)
	default:
		err = gerror.New("queue driver is not support")
	}

	if err != nil {
		return
	}

	consumerMu.Lock()
	defer consumerMu.Unlock()
	if item, ok := mqConsumerInstanceMap[groupName]; ok {
		return item, nil
	}
	mqConsumerInstanceMap[groupName] = mqClient
	return
}

// cloneDiskConfig 复制磁盘队列配置，避免多组之间共享指针导致 GroupName 互相覆盖。
func cloneDiskConfig(in *disk.Config) *disk.Config {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

// BodyString 返回消息体
func (m *MqMsg) BodyString() string {
	return string(m.Body)
}
