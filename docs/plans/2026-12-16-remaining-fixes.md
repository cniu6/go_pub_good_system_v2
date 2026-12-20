# HotGo 剩余问题清单与回归记录

本轮从 `v2.0` 的 `f9d5a21` 和第一批尚未提交的修改继续。下表按实际故障和验收条件拆分。最后一列在代码与测试完成后更新，涉及第三方正式账号的验收单独记录。

| 编号 | 范围 | 验收条件 | 进度 |
|---|---|---|---|
| 01 | 充值创建与回调 | 确定性失败不冻结，未确认结果保留商户单号，区分已付和已入账 | 已实施 |
| 02 | 优惠、退款及对账 | 订单、买家实付和商家可退款资金分别核对，禁止重复入账、超可退资金退款或自动补偿未知结果 | 已实施 |
| 03 | 登录模式 | 数据库提交失败保留原会话，撤销失败有确定处置，旧配置与界面一致 | 已实施，见下 |
| 04 | 在线监控、WebSocket | 按会话撤销，保护其他设备，缓存故障可重连，握手和拥塞有界 | 已实施，见下 |
| 05 | 登录限速与可信代理 | 追加自定义路由保留缺失的默认登录规则，明确关闭及恢复默认生效，代理全链路一致 | 已实施 |
| 06 | 缓存迁移 | 区分预检故障和冲突，删除源失败时先确认源恢复，再撤销本次目标写入 | 已实施 |
| 07 | Redis 锁 | 解锁失败停止续期，重复释放和超时可控，其他持有者不受影响 | 已实施 |
| 08 | 队列开关、磁盘 | 关闭时停止生产与消费，分组互相隔离，明确存量目录迁移 | 已实施 |
| 09 | Redis 消息 | 到期后再处理，失败有界退避，坏消息、到期索引、停机可验证 | 已实施 |
| 10 | RabbitMQ 与 RocketMQ | 持久化重试和死信后确认，单条消费，任务提交失败不阻塞 | 已实施（语义测试；未连接真实 broker） |
| 11 | 插件及后台前缀 | 未知插件返回明确错误，嵌套前缀按最长匹配 | 已实施 |
| 12 | 短信、邮件与绑定 | 公开发送仅登录注册，首绑和换绑权限与目标一致，验证码限次、并发核销与脱敏 | 已实施（厂商响应用本地替身验证） |
| 13 | 极验、微信授权 | 组件按就绪状态触发并支持重试，缓存跨实例一次性消费，过期和异常拒绝 | 已实施（真实极验/微信待手工验收） |
| 14 | 分片上传、搜索和表格 | 拒绝超限后保留有效分片，合并校验完整性，搜索字面量及业务列可用 | 已实施 |
| 15 | 数据库升级 | 各数据库分别执行对应脚本，重复执行保留原值与原权限 | 已实施（脚本按方言；未在真实存量库执行） |
| 16 | 构建与部署 | 保护原配置和数据，修正构建上下文、入口及挂载策略，生成新版本供核对 | 已实施（`build/` 已重建，见 18） |
| 17 | 旧环境兼容 | 明确生产 Redis 要求，校验旧磁盘队列与 CZ88 路径，更新操作说明 | 已实施 |
| 18 | 本地验收 | 构建、静态检查、单测、可用的临时数据库和浏览器回归，单列跳过与失败 | 部分完成，见下 |

## 03/04 会话与 WebSocket 余项实施记录

### 登录模式（03）
- 模式切换在数据库事务内同时写入 login 配置和独立的 durable 待同步记录（`__session_policy` 分组）；事务失败回滚不撤销任何会话。
- 提交后由 `reconcileLoginModePending` 在独立事务中对 pending 行加写锁、重读、发布全局登录世代、条件删除（仅删除当前及更早 id）。世代带 `UnixNano` 单调前缀，一次性发布锁只保护单次读改写，旧任务无法覆盖新世代，也不会阻塞后续换代。
- 缓存发布失败时 pending 行保留，`LoadConfig`（启动/配置 reload）、`ClusterSync`、模式切换响应都会重试；`InitConfig` 额外注册每 30 秒的补偿任务（`login-mode-pending-reconcile`，随服务关闭移除），缓存暂不可用时不必等到下次配置加载即可完成撤销世代发布；世代只前进不回退，补偿不会复活已撤销会话。通用配置读写接口拒绝内部策略分组与内部键，避免前端/其他分组注入。
- 单端旧登录与模式切换共用同一套全局世代语义，缺配置回退 YAML 默认，令牌校验热路径只读缓存不查库；缓存异常按 fail closed 处理。

### WebSocket 与强制下线（04）
- `SysLoginSession.KickConnection(ctx, connectionID)` 校验操作者身份、目标账号数据范围、仅允许 `admin` 应用连接（防跨应用 uid 碰撞），服务端先撤销目标会话令牌再以最高优先写出 `kick`；撤销失败不发敏感消息。控制器不再接触原始令牌，WebSocket 包无跨层令牌 accessor。
- 逐消息校验保持及时性：空闲轮询 1 秒、消息处理前、消息写出前均校验建连令牌；凭据失效/撤销/世代不符返回 tokenInvalid 并终止踢出，缓存或存储暂时不可用返回 tokenUnavailable：读循环暂停处理并退避（500ms）重试、写协程等待恢复后重新校验同一条消息，都不发送终止 kick，缓存恢复后连接继续可用（凭据无效仍 fail closed）。令牌读取合并为一次批量读取（Redis 单次 MGET，其余驱动逐键读取），每条校验不再多次往返。写超时与帧读超时（70 秒，心跳远小于此）防止慢握手/半开连接占住协程；前端握手 10 秒超时、错误后由 `onclose` 统一重连；收到 kick 锁定自动重连、清理会话，凭据变化才解除锁定，因此有效登录断线可重连，强制下线不会复活。
- 其他鉴权入口（后台/API/WebSocket 中间件）同样区分凭据失效（CodeNotAuthorized）与会话存储暂不可用（CodeServerBusy），避免缓存抖动时前端误清有效登录态。
- 慢消费者发送队列满时不再静默丢弃：累计丢弃数与最近事件名有界记录（`Client.DroppedMessages()`），内部 kick 独立于队列优先写出。

## 本轮补完的“待单独设计”项（2026-12-16 续）

- **支付本地失败区分（01/02）**：新增叶子包 `internal/library/payment/payerr`（`Local`/`Unsupported` 标记，避免渠道与 payment 包循环引用），`payment.LocalCreateFailure`/`UnsupportedPayRequest` 作为类型别名保持兼容。三个渠道的 `CreateOrder` 把确定尚未向渠道提交下单请求的失败标为本地失败：支付宝客户端初始化失败、页面/WAP 生成签名链接参数失败、不支持的交易方式；微信金额换算失败、不支持的交易方式、客户端私钥/证书初始化与平台证书/JS-SDK 准备失败、不支持的交易方式；QQ 金额换算与不支持的交易方式。统一下单/微信预下单请求发出后的错误仍不标记，保留商户单号待核对。`create.go` 原有清理占位分支因此真正生效；单测 `local_channel_failure_test.go` 覆盖。
- **已支付未入账可见性与对账告警（02）**：`AdminOrder.List` 返回服务端计算的 `reconcilePending`（待付款且存在已支付支付宝/微信/QQ 支付记录），充值日志页的对账提示与“补跑入账”按钮改以该标记为准，不再用前端条件推断；新增只读服务 `AdminOrder.ReconcilePending` 查询已支付未入账订单摘要；新增定时任务 `pay_reconcile_alert`（默认停用，日志只含订单号/金额/商户单号，单次最多列 10 笔），并在三种方言的全新安装数据与 `upgrade/pay_reconcile_alert_{mysql,pgsql,sqlite}.sql` 中提供（可重复执行，不覆盖已有配置）。
- **限速默认登录规则合并（05）**：`applyApiRateLimitDefaults` 改为按路由键合并：配置了任意其他 `rateLimit.routes` 时缺失的 `/site/accountLogin`、`/site/mobileLogin` 仍注入 `admin-login` 共享桶（1/6, burst 10）；显式配置的同键规则（含 `enabled:false` 与自定义额度）原样保留，不被默认覆盖。新增单测覆盖追加、自定义与关闭场景。
- **Redis 队列失败回落**：`loopInstant` 遇到带未来 `ExecuteAt` 的回落消息（延迟写入失败后进入即时队列）不再立即消费：先尝试重新写入延迟索引，失败时先把消息放回队列尾部再退避 1 秒，避免确定性失败高速空转，且停机或索引故障时不丢消息。新增两个单测（到期前不消费、索引持续失败时有界且不丢消息）。
- **RocketMQ 停机等待**：`setRocketCloseEvent` 等待在途消费任务改为有界等待（`rocketShutdownWait` 15 秒），业务处理卡死不再阻塞进程退出。
- **登录模式补偿定时任务（03）**：见上节。
- **WebSocket/鉴权令牌校验批量读取与存储故障区分（04）**：见上节；`cache.GetMany` 新增 Redis 批量适配器包装（`RedisBatchAdapter`，`cache.Instance()` 在 Redis 模式下使用，保留单键读取全部行为与 `Take`/迁移的原子能力），校验读取由多次往返变为一次批量读取。

## 18 本地验收记录（2026-12-16）

通过：
- `cd server && go build ./...`、`go vet ./...`。
- `go test -count=1 ./...`（全包通过，含 payment、token、cache、queue、hgrds/lock、sms、ems、geetest、middleware、admin、websocket、crons、tools/deploycheck 等；本轮补完项新增 `local_channel_failure_test.go`、`order_reconcile_visibility_test.go`、`pay_reconcile_alert_test.go`、`cache_failure_test.go`、`cache_unavailable_test.go`、`batch_read_test.go`、`auth_failure_code_test.go`、限速合并与 Redis 回落单测）。
- `web`：`esno --test tests/*.test.ts`（21 项通过）。
- `web`：`vite build` 成功。

本轮早些时候在隔离环境执行过的集成验收（loopback 专用库/Redis，不触碰业务库）：
- 支付套件在 MySQL 与 PostgreSQL 上以 `-race` 通过（重复/并发回调、退款上限、对账）。
- 缓存迁移故障注入、Redis 锁生命周期、微信 OAuth 并发一次性消费、Redis 队列集成按各包 opt-in 开关通过。

未执行/未验证：
- 浏览器端交互回归（强制下线、绑定换绑、极验）。
- 真实短信/邮件/极验/微信/支付厂商账号。
- Docker 镜像构建与 RabbitMQ/RocketMQ 真实 broker。
- 生产 Redis 集群故障注入。
- `build/` 发布包已用 `build.bat` 重建（Linux amd64 + UPX，嵌入 `web/dist`）；旧运行配置与数据保留，管理入口前缀由旧包的 `/sys-mgr-x8` 切换为 `web/.env.production` 的 `/admin`，旧静态目录 `build/config/public/sys-mgr-x8` 未自动删除，回滚需同时恢复旧程序与配置。本轮补完后已再次完整打包，并修复了打包工具的一个真实缺口：`packrelease` 原先只更新二进制与 `config.yaml`，`build/config/storage/data` 的建库种子与升级脚本一直停留在旧版本（缺 `api_rate_limit`、`contact_reconcile`、`pay_reconcile_alert` 等历轮新增内容）；现在每次发布都会把模板中的 `storage/data` 整目录刷新到发布目录（只增改、不删除用户自留文件），已核对发布目录与源码种子逐字节一致，新增测试 `TestPublishReleaseRefreshesStorageData` 覆盖。
- 本轮补完项的数据库路径已在隔离环境实库验证（2026-12-16 续，WSL 临时实例 MariaDB / PostgreSQL 18 / SQLite，用后即弃，不触碰业务库）：
  - 三方言全新安装种子导入成功，`hg_sys_cron` 中 `pay_reconcile_alert` 恰好 1 行、默认停用（status=2）。
  - 三方言 `pay_reconcile_alert_*.sql` 升级脚本连跑两次不重复插入；MySQL 上先删种子行模拟存量库，脚本能正确补插 1 行。
  - PostgreSQL 种子导入后 `hg_sys_cron_id_seq` last_value=12，序列分配新 id 不与显式 id=11 冲突。
  - `ReconcilePending` 等价 SQL 在三方言上均只命中"待付款 + 已验签已支付"的订单（构造已支付待入账 / 未支付 / 已完成已支付 / 支付失败四类样例，仅第一类入选）。
  - 附带确认：`hg_pay_log.order_sn` 三方言均有唯一索引，一单最多一条支付日志，代码中的按单去重为纯防御。
  - 真实极验/微信/短信/邮件/支付沙箱、Docker、真实 broker 仍未验证。

## 继续审查与其他缺陷修复（2026-12-20）

对前一批提交以外的代码再做一轮跨模块审查，确认以下问题并修复：

- **买家实付与商家可退款金额混用（高影响）**：支付回调曾把 `min(buyer_pay_amount, receipt_amount)` 写进 `actual_amount`，导致支付宝买家已全额付款但商户净额较低时充值仍被拒绝入账。现在 `actual_amount` 保存买家实付（入账覆盖判断），新增可空 `refundable_amount` 保存渠道退款上限；`PayLog` entity/do/dao/internal 由 GoFrame generator 从隔离 MariaDB schema 生成。历史已支付记录只在重复验签通知确认 `旧 actual_amount == 新 refundable_amount < 新 buyer actual` 时修复折叠金额；重复通知缺少可退金额且历史实付不一致时无法证明资金上限，继续保留待人工核对，不猜测、不覆盖。历史退款上限兼容回退原 `actual_amount`，显式零可退仍保留为零。新增 MySQL/PG/SQLite 升级脚本；SQLite 不支持 `ADD COLUMN IF NOT EXISTS`，脚本注明只能对未升级库执行一次。
- **支付宝明确拒绝退款后卡在“退款中”**：仅 `Code=40004 && SubCode=ACQ.TRADE_NOT_EXIST` 返回 `Rejected=true`，调用方可安全撤销本地占位；其它业务码、`fund_change=N` 和传输错误继续按结果未知保留占位。测试覆盖明确拒绝与模糊错误。
- **待对账查询限量顺序错误**：先以支付日志 `PayStatusOk` 的订单号子查询过滤，再对待付款订单限量，防止大量较新未付款订单把较早已支付未入账订单挤出告警窗口。隔离 MariaDB/PostgreSQL/SQLite 测试构造“已支付异常订单之后有较新普通待付款单”，limit=1 仍能命中异常单；`verify.sh` 检查失败时返回非零退出码。
- **旧格式验证码漏进发送间隔限流**：短信、邮件发送路径改为读取目标+事件最新日志（包括升级前明文格式）做间隔校验；v2 digest 前缀仍只用于验证码核销，旧格式不能再用于登录/绑定核销。历史日志 `created_at` 为空时 fail-closed 返回可理解错误，不再 nil panic。新增间隔和空时间回归测试。
- **RabbitMQ 重试/死信副本发布失败会丢原件**：确认发布失败时原投递曾 `Nack(requeue=false)`，而主队列没有 DLX。现在原消息保持未确认，先等待 1 秒再 `Nack(requeue=true)`；其他消费者在退避结束前拿不到这条消息，只有副本发布确认后才 Ack。单测锁定先退避、后重投和停机时保留未确认消息；真实 broker 仍待环境验收。
- **登录模式撤销仍待补偿但 API 不告知**：`UpdateLoginMode` 和通用配置更新返回 `revocationPending`，controller 透传；登录设置页在此状态下提示“配置已保存、旧会话撤销待补偿”，当前浏览器仍清本地会话。`publishLoginMode` 每次调用都重试已有 pending，重复保存相同模式也不会把未完成撤销报告成已完成。
- **支付宝实付字段缺失时不能用订单总额代替**：成功回调缺少 `buyer_pay_amount` 时映射为零实付，仍记录验签支付结果并进入已支付待核对；不把 `total_amount` 冒充实付，显式 `0.00` 同样保留为零实付。

复核中排除的候选误报/既有约定：默认登录限速配置在 YAML 内存快照和 DB 覆盖后仍保留；非 Redis 采用进程内限速是已文档化策略；RabbitMQ 默认 exchange 按队列名隐式路由，正常死信发布确认后再 Ack 正确；微信平台证书获取是下单前只读准备，不会产生微信订单；登录补偿 cron 使用进程级 `gctx.GetInitCtx()`；微信 OAuth state 是随机单次消费并只接受同源目标；限速响应的 `CodeNil` 实际是项目错误码 `-1`，不是成功码 `0`。自动退款仍要求已入账金额与渠道可退资金一致；两者不等时人工核对是既有资金安全规则，并非本轮要放开的自动退款场景。`hg_pay_log.order_sn` 三方言有唯一索引，复审提出的“同一订单多条不同 pay_status 日志导致验证 SQL join 不确定”在当前 schema 下不可发生。

本轮验证（2026-12-20）：`go build ./...`、`go vet ./...`、`go test -count=1 ./...` 通过；前端 21 项 `esno --test tests/*.test.ts` 通过，`npm run build` 成功；三方言临时实库验证新列、MySQL/PG 幂等升级、SQLite 单次升级、三方言限量对账查询通过；`build.bat skipweb` 成功并核对发布 SQL 目录与源码一致。`go test -race` 未能运行：Windows CGO 关闭且本机无 GCC；WSL 自动下载 Go 1.27.5 也因外网超时失败，不能记为 race 通过。真实厂商账号/浏览器、Docker、RabbitMQ/RocketMQ broker、生产 Redis 故障注入仍待真实环境。

## 集成测试开关（默认跳过，离线不访问真实服务/业务库）

- `HOTGO_TOKEN_INTEGRATION=1`：需 `HOTGO_CACHE_REDIS_ADDR`（loopback）、`HOTGO_CACHE_REDIS_DB`（>=10 专用库）、可选 `HOTGO_CACHE_REDIS_PASS`。`server/internal/library/token/session_integration_test.go` 验证共享缓存下换代撤销跨实例一致、旧任务不能回退世代。
- `HOTGO_LOGINMODE_INTEGRATION=1`：需 `HOTGO_LOGINMODE_DSN`（`mysql:`/`pgsql:`，库名必须 `hotgo_policy_acceptance`，loopback）。`server/internal/logic/sys/login_mode_integration_test.go` 验证回滚不误踢、提交后 pending 补偿。
- `HOTGO_REDIS_INTEGRATION=1`：需 `HOTGO_CACHE_REDIS_ADDR`（loopback）、`HOTGO_CACHE_REDIS_DB`（>=10 专用库）。`server/internal/library/queue/` 验证 Redis 队列投递、延迟与清理。
- 以上测试均做 loopback 和专用库校验，不满足条件直接 fail/skip，不触碰业务库或外部服务。
