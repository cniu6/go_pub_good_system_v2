## 消息队列

目录

- 配置文件
- 开关与兼容性
- 实现接口
- 一个例子
- 延迟消息
- 失败重试与死信
- 控制台
- 自定义队列驱动

> 系统默认的队列驱动为disk(磁盘队列)，目前已支持：disk、redis、rabbitmq、pgsql、rocketmq、kafka 等多种驱动。请自行选择适合你的驱动使用。

### 配置文件
- 配置文件：server/config/config.yaml

```yaml
# 消息队列
queue:
  switch: true                                        # 显式 false 停用生产与消费；未配置保持旧行为（默认开启）
  driver: "disk"                                      # 队列驱动，可选：disk|redis|rocketmq|rabbitmq|pgsql|kafka，默认为disk
  groupName: "hotgo"                                  # mq群组名称
  # 磁盘队列
  disk:
    path: "./storage/diskqueue"                       # 数据存放路径
    batchSize: 100                                    # 每100条消息同步一次，batchSize和batchTime满足其一就会同步一次
    batchTime: 1                                      # 每1秒消息同步一次
    segmentSize: 10485760                             # 每个topic分片数据文件最大字节，默认10M
    segmentLimit: 3000                                # 每个topic最大分片数据文件数量，超出部分将会丢弃
    retry: 5                                          # 失败最大重试次数，超过进入 <path>/<groupName>/_dead/<topic>.jsonl
    retryInterval: 1                                  # 首次退避秒数，指数增加，最长5分钟
  # redis，默认使用全局redis运行队列
  redis:
    timeout: 0                                        # 队列超时时间以秒为单位，0表示永不超时。如果队列在设定的超时时间内没有被消费，则会被销毁
  rocketmq:
    nameSrvAdders: ["127.0.0.1:9876"]                  # nameSrvAdder+端口，支持多个
    accessKey: ""                                      # 选填。如果开启了acl控制就必填
    secretKey: ""                                      # 选填。如果开启了acl控制就必填
    brokerAddr: "127.0.0.1:10911"                      # brokerAddr+端口，选填。用于消费者订阅主题前会检查主题是否存在，不存在会自动创建。你也可以在rocketmq控制台手动创建主题
    retry: 0                                           # 重试次数
    logLevel: "info"                                   # 系统日志级别，可选：all|close|debug|info|warn|error|fatal
  kafka:
    address: "127.0.0.1:9092"                         # kafka地址+端口
    version: "2.0.0.0"                                # kafka专属配置，默认2.0.0.0
    randClient: true                                  # 开启随机生成clientID，可以实现启动多实例同时一起消费相同topic，加速消费能力的特性，默认为true
    multiConsumer: true                               # 是否支持创建多个消费者
```

### 开关与兼容性

- `queue.switch: false`：显式停用队列。`Push`/`DelayPush` 返回 "queue switch is off" 错误，消费进程不启动任何消费者；适合在没有队列基础设施的环境临时禁用。
- 未配置 `queue.switch`：保持旧行为，视为开启。已有配置无需修改。
- 需要注意：服务日志与请求日志配置了"走队列"时，队列停用意味着这些日志不会入队；业务侧应在 `Push` 失败时降级为直接写库。

### 实现接口
- 为了提供高度的扩展性，消费队列在设计上采用了接口化的思路。只需要实现以下接口，您就可以在任何地方注册和使用消费队列消费功能，从而实现更大的灵活性和可扩展性。

```go
// Consumer 消费者接口，实现该接口即可加入到消费队列中
type Consumer interface {
    GetTopic() string                                    // 获取消费主题
    Handle(ctx context.Context, mqMsg MqMsg) (err error) // 处理消息的方法
}
```


### 一个例子

每个被发送到队列的消息应该被定义为一个单独的文件结构。

例如，如果您需要异步记录系统日志，内容大致如下：

- 文件路径：server/internal/queues/sys_log.go

```go 
package queues

import (
	"context"
	"encoding/json"
	"hotgo/internal/consts"
	"hotgo/internal/library/queue"
	"hotgo/internal/model/entity"
	"hotgo/internal/service"
)

func init() {
	queue.RegisterConsumer(SysLog)
}

// SysLog 系统日志
var SysLog = &qSysLog{}

type qSysLog struct{}

// GetTopic 主题
func (q *qSysLog) GetTopic() string {
	return consts.QueueLogTopic
}

// Handle 处理消息
func (q *qSysLog) Handle(ctx context.Context, mqMsg queue.MqMsg) (err error) {
	var data entity.SysLog
	if err = json.Unmarshal(mqMsg.Body, &data); err != nil {
		return err
	}
	return service.SysLog().RealWrite(ctx, data)
}

```

下面是将消息添加到队列的方式，大概内容如下:

```go
package main

import (
	"fmt"
	"hotgo/internal/consts"
	"hotgo/internal/library/queue"
	"hotgo/internal/model/entity"
)

func test()  {
	data := &entity.SysLog{
		//...
    }
	if err := queue.Push(consts.QueueLogTopic, data); err != nil {
		fmt.Printf("queue.Push err:%+v", err)
	}
}

```

### 延迟消息

延迟队列支持 disk、redis、rabbitmq、pgsql、rocketmq（kafka 暂不支持）；公共 API 为 `queue.DelayPush`，参数单位随驱动不同:

```go
package main

import (
	"fmt"
	"hotgo/internal/consts"
	"hotgo/internal/library/queue"
	"hotgo/internal/model/entity"
)

func test()  {
	data := &entity.SysLog{
		//...
    }
	
	// redis/rabbitmq/disk/pgsql 传入延迟秒数
	if err := queue.DelayPush(consts.QueueLogTopic, data, 10); err != nil {
		fmt.Printf("queue.Push err:%+v", err)
	}

	// rocketmq 延迟5秒（传入延迟级别）
	// 注意rocketmq这里传入的是延迟级别，而不是秒
	// 消息的延时级别level一共有18级，分别为：
	// 1s 5s 10s 30s 1m 2m 3m 4m 5m 6m 7m 8m 9m 10m 20m 30m 1h 2h
	// 参考：https://github.com/apache/rocketmq-client-go/blob/0e19ee654819bda396a08d950c883f9008b8222b/primitive/message.go#L174
	if err := queue.DelayPush(consts.QueueLogTopic, data, 2); err != nil {
		fmt.Printf("queue.Push err:%+v", err)
	}
}

```

语义说明（以 `DelayPush(topic, data, n)` 为例）：

| 驱动 | `n` 的单位 | 到期行为 |
|------|-----------|---------|
| disk | 秒 | 写入 `<path>/<group>/_delay/<topic>.json`，到期后才进入可消费日志 |
| redis | 秒 | zset 只存到期索引，消息体存独立 list；到期后投递到即时队列。索引 TTL 大于消息到期时间，避免索引先消失 |
| rabbitmq | 秒 | TTL 队列 + 死信交换机；到期后回投到本组队列 |
| pgsql | 秒 | `execute_at` 字段控制，到期后才被消费 |
| rocketmq | 延迟级别（1s/5s/10s/...，见代码注释） | 使用 SDK 延迟级别，不是秒 |

Redis 原生延迟语义：zset 不是可消费的 list，只有 `ZRANGEBYSCORE` 命中的到期索引才会被取出并投递；不支持"立刻 RPOP zset"绕过延迟。

### 失败重试与死信

各驱动统一采用"成功才确认、失败按退避重试、超过上限进死信"的语义：

- 重试上限：disk/redis/rabbitmq 默认 5 次（disk/pgsql 可通过 `retry` 配置），退避从 `retryInterval` 秒起指数增加，最长 5 分钟。
- 重试消息保留原始 `MsgId`，便于跨重试追踪；坏包（反序列化失败/缺 MsgId）不静默丢弃。
- 死信位置：
  - disk：`<queue.disk.path>/<groupName>/_dead/<topic>.jsonl`，每行 `{reason,payload}`。
  - redis：`queue:<group>_dead:<topic>`（List，可用 `LRANGE` 查看）；坏包写入 `queue:<group>_dead:bad`。
  - rabbitmq：`<group>.<topic>.dead` 队列（可用管理台/CLI 查看）。
  - pgsql：`hg_sys_queue_message` 表中 `status=1` 的记录。
- 磁盘队列旧路径：`path` 未配置时沿用 `config/storage/diskqueue`；旧版本数据文件保持原样，不会因为延迟/死信目录的新增而迁移或删除。若修改了 `path`，需人工迁移旧目录中的数据文件与 `.index`。
- rabbitmq：同一 exchange 使用带组名的 routing key，避免跨组重复投递；失败时先通过延迟队列可靠发布重试消息并等待发布确认，确认成功后再 Ack 原投递。若重试/死信副本发布未获确认，原消息保持未确认并等待 1 秒后再 Nack 重入队，避免其他消费者绕过退避；进程在等待期间关闭时，broker 会在 channel 关闭后重新投递原消息。

### 控制台

控制台用于处理队列消息，即消费者。

相关命令请参考： [控制台](sys-console.md)


### 自定义队列驱动

只需实现消息队列的生成者和消费者接口，并加入到初始化中进行相应调用即可。

- 接口片段：server/internal/library/queue/queue.go

```go
package queue

import (
	"time"
)

type MqMsg struct {
	RunType   int       `json:"run_type"`
	Topic     string    `json:"topic"`
	MsgId     string    `json:"msg_id"`
	Offset    int64     `json:"offset"`
	Partition int32     `json:"partition"`
	Timestamp time.Time `json:"timestamp"`
	Body      []byte    `json:"body"`
}

type MqProducer interface {
	SendMsg(topic string, body string) (mqMsg MqMsg, err error)
	SendByteMsg(topic string, body []byte) (mqMsg MqMsg, err error)
	SendDelayMsg(topic string, body string, delay int64) (mqMsg MqMsg, err error)
}

type MqConsumer interface {
	ListenReceiveMsgDo(topic string, receiveDo func(mqMsg MqMsg) error) (err error)
}

```

将实现过接口（MqProducer、MqConsumer）的实例方法分别加入到NewProducer、NewConsumer中进行相应调用即可。

