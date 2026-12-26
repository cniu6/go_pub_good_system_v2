# go_pub_good_system_v2

基于 HotGo `v2.0` 深度二次开发的企业级全栈管理后台，融合上游 **v2.20.0** 全部安全与框架更新，并在会话生命周期、支付对账、分布式限速、队列可靠性和多驱动缓存上做了系统性加固。

| 层 | 技术栈 |
|----|--------|
| 后端 | Go 1.25+ · GoFrame `v2.10.7` · MySQL / PostgreSQL / SQLite · Redis（生产推荐）· RabbitMQ / RocketMQ / Kafka |
| 前端 | Vue `3.5.48` · Vite `6` · TypeScript · Naive UI · Pinia · Vue Router 4 |
| 开发规范 | 见根目录 [AGENTS.md](./AGENTS.md)（唯一开发规范来源） |

## 仓库与分支

- 仓库地址：`https://github.com/cniu6/go_pub_good_system_v2`
- 主分支：`main`（完整主开发分支）
- 上游参考：`upstream` 指向 `https://github.com/bufanyun/hotgo.git`（`v2.0` 分支），仅用于对照上游补丁，不直接合并覆盖本地实现

## 相对上游 HotGo 的核心增强

1. **会话与登录安全**
   - JWT + Casbin RBAC，单端/多端登录可后台动态切换；切换世代原子发布、失败 30 秒周期补偿重试，数据库回滚不撤销会话。
   - 支持按会话/设备强制下线、按账号全局撤销；凭据失效与缓存暂不可用严格区分（缓存抖动不误踢在线用户，鉴权 fail-closed）。
   - 登录接口按路由键合并共享桶的 IP 限速（默认账号密码、手机登录共享限速桶，自定义规则不顶掉默认防护）。
   - 支持图形验证码与极验 GT4 滑块（误配密钥自动降级图形码，前端按 ready 事件驱动、支持重试），锁屏解锁要求同账号有效后台 token，演示模式无绕过旁路。
   - WebSocket 握手通过子协议 `hotgo-auth.<token>` 传递凭据（只回显 `hotgo`），消息大小、握手超时、慢消费者有界；监控事件要求后台身份与服务监控菜单权限；服务异常日志写库失败自动熔断回写防死循环。

2. **支付、退款与对账**
   - 集成支付宝、微信、QQ 支付，区分“买家实付金额”与“商家可退款资金上限”。
   - 渠道确定性本地失败标记与未确认结果分开处理；已支付未入账订单提供服务端识别、只读核对接口、手动补跑入账与可选定时告警（`pay_reconcile_alert`，默认停用）。
   - 重复回调与并发退款有上限校验，禁止超可退资金退款或重复入账。

3. **队列、缓存与分布式锁**
   - 队列消费者 panic 恢复；关闭开关立即停生产与消费、分组隔离；Redis 延迟/回落消息到期控制与有界退避；RabbitMQ 未确认副本持有原消息退避重投、死信确认；RocketMQ 停机有界等待。
   - 缓存驱动默认 `auto`（优先 Redis，仅开发非集群模式下连不上降级内存缓存；生产/集群拒绝降级）。支持 `redis` / `sql` / `file` / `memory`，提供离线 dry-run 优先、保留 TTL 与撤销墓碑的缓存驱动迁移工具。
   - 内置离线缓存迁移、Redis 锁看门狗生命周期管理、一次性取出与迁移恢复语义。

4. **同步上游 v2.20.0 更新（2026-12）**
   - GoFrame 内核与驱动升级至 `v2.10.7`，前端 Vue 升至 `3.5.48`，版本号 `2.20.0`。
   - 接口文档启用访问密码 + 图形验证码（配置 `server.swaggerPassword`，留空 `""` 可关闭），界面改为 RapiDoc（受保护路由加载脚本，兼容隐藏后台前缀）。
   - 新增 CORS 白名单配置 `server.corsAllowOrigins`（默认 `["*"]` 兼容原行为，支持域名归一化与子域名放行）。
   - 登录日志异步快照写入、IP 归属地解析移出全局锁且失败降级；新增请求地址/方式/POST参数/请求头/错误码字段（敏感字段自动脱敏）与后台详情抽屉。
   - 代码生成器兼容多库自定义表前缀与 PostgreSQL `current_schema()`，加固表名 SQL 注入校验；前端拆分 `deepMerge` 消除请求模块循环依赖，修改密码启用 AES 传输加密。

## 快速开始

### 后端

```bash
cd server
# 首次运行：复制配置模板并按需修改数据库与 Redis
cp config/config.example.yaml config/config.yaml

go run main.go http    # 启动 HTTP 服务（开发模式默认监听 :8000）
# 也可独立启动队列消费者或定时任务：
go run main.go queue
go run main.go cron
```

后端代码生成配置位于 `server/config/hack/config.yaml`。

### 前端

推荐使用 pnpm 10（与 `pnpm-lock.yaml` 一致）：

```bash
cd web
corepack pnpm@10.34.9 install --frozen-lockfile
pnpm run dev        # 开发服务器
pnpm run test:unit  # 前端单元测试（esno）
pnpm run build      # 生产构建（输出到 web/dist）
```

开发环境 API 地址与前缀配置在 `web/.env.development` 与 `web/.env.production`。

### 生产打包与部署

Windows 下在仓库根目录执行一键打包（生成隔离构建产物到 `build/`，不覆盖 `build/config/config.yaml` 中已有的运行配置，并自动刷新 `storage/data` 种子与升级脚本）：

```bash
build.bat            # 完整构建前端 + 交叉编译 Linux amd64 单文件（嵌入前端）并发布到 build/
build.bat skipweb    # 跳过前端重新构建（复用已校验的 web/dist）
```

Docker 镜像构建与 Kustomize 部署说明见 [生产部署文档](./docs/guide-zh-CN/start-deploy.md)（镜像只包含二进制与入口脚本，不烘焙密钥与运行配置）。

## 数据库初始化与存量升级

- 全新安装种子：`server/config/storage/data/` 下的 `hotgo.sql`（MySQL/MariaDB）、`hotgo-pg.sql`（PostgreSQL）、`sqlite/tables.sql` + `sqlite/data.sql`（SQLite）。
- 存量库增量升级脚本：`server/config/storage/data/upgrade/`。统一命名后缀：
  - `*_mysql.sql`：MySQL / MariaDB
  - `*_pgsql.sql`：PostgreSQL
  - `*_sqlite.sql`：SQLite（不支持 `ADD COLUMN IF NOT EXISTS`，请严格按文件头注释对未升级库执行一次并先备份）
- 最近同步 v2.20.0 后，存量库需额外执行登录日志扩展字段脚本：`upgrade/login_log_detail_{mysql,pgsql,sqlite}.sql`（MySQL/PG 可重复执行）。不执行不影响登录本身，但登录日志会缺列写入失败。

## 安全上线检查清单

- `system.mode: "product"`、`system.debug: false`、`system.isDemo: false`（关闭时演示提示/限制均按生产行为，安全默认 `debug`/`isDemo` 缺省即 `false`）。
- 接口文档：`server.swaggerPassword` 修改为强密码（默认 `hotgo`），生产不需要开放文档时建议改掉；`hggen.allowedIPs` 只保留运维 IP，禁止配置 `*`。
- CORS：生产环境配置 `server.corsAllowOrigins` 为实际前端域名列表（例如 `["https://admin.example.com"]`）。
- PProf：生产环境 `server.pprofEnabled` 设为 `false`。
- 反向代理透传 `Sec-WebSocket-Protocol` 且不要把该请求头记入访问日志；强制 HTTPS/WSS。

## 本地验证命令

```bash
cd server && go build ./... && go vet ./... && go test ./...
cd server && go test ./tools/deploycheck ./tools/packrelease ./tools/packfrontend
cd web && pnpm run test:unit && pnpm run build
```

## 文档导航

- [文档总目录](./docs/guide-zh-CN/README.md)
- [安装文档](./docs/guide-zh-CN/start-installation.md) · [生产部署](./docs/guide-zh-CN/start-deploy.md) · [验收复现](./docs/guide-zh-CN/start-acceptance.md)
- [更新历史](./docs/guide-zh-CN/start-update-log.md) · [支付网关](./docs/guide-zh-CN/sys-payment.md) · [消息队列](./docs/guide-zh-CN/sys-queue.md) · [缓存驱动](./docs/guide-zh-CN/sys-cache.md) · [访问限速](./docs/guide-zh-CN/sys-rate-limit.md)

## License

基于 [HotGo](https://github.com/bufanyun/hotgo)（MIT License）二次开发，遵循原 MIT 开源协议，见 [LICENSE](./LICENSE)。
