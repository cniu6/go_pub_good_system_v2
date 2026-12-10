# 本地验收与复现

本文记录 **2026-12-10** 在隔离环境中实际跑过的检查。测试实例均只监听回环地址。数据库、缓存和浏览器是真实的；支付渠道是可控测试替身，没有使用商户密钥、发起真实扣款或发送短信。

## 本次结果

| 验收层 | 实际结果 |
|---|---|
| Go 1.27.5 / Windows amd64 | 全量构建、`go vet`、带 `integration` 标签的支付包 vet 通过。默认测试/子测试 **277 通过、16 跳过、0 失败**；跳过的用例不算通过，真实基础设施另行验收。另在 Windows 386 运行了心跳并发读写测试。 |
| Linux amd64 / GCC / CGO | `go test -race ./...` 通过；登录令牌、WebSocket、代理路由各重复 5 轮通过。PostgreSQL 资金用例也单独通过了 `-race`。这些结论仅限实际执行的代码路径。 |
| 缓存与迁移 | 真实 Redis 8.0.6、MySQL 8.4.13、PostgreSQL 18.6；两个 SQL 后端各自通过适配器测试及 file、Redis、SQL 间的 6 个方向（共 12 组）。每组用编译后的命令行程序检查预演、默认复制、冲突、覆盖删源、绝对到期时间与永久键；含大整数和撤销记录。Redis 锁的 5 项集成用例通过。 |
| 资金 | MySQL 与 PostgreSQL **各 15 项**：后台草稿调整、出单冻结、回调身份与金额匹配、并发入账幂等、流水写入失败回滚、退款拒绝补偿、结果未知或本地落库失败保持待核对。这里只把已验签通知作为业务输入，不代表支付商户实网联调。 |
| PostgreSQL 初始化与升级 | 新库导入后所有带序列的种子表通过只读检查。旧库的配置表、地区表序列修复后再跑一次不变；已领先的序列不会回拨，业务行数和 ID 不变。 |
| 前端 | 锁文件冻结安装、4 项单元测试、Vite 生产构建及运行时配置生成通过。Vite 构建不是独立的全项目 TypeScript 类型检查。 |
| 浏览器 | 生产资源的 6 条流程通过：登录；设备列表、踢出和新旧会话区分；普通角色不能编辑充值订单或修改其状态；下载真实可解压的 XLSX（中文文件名、URL 无登录凭据）；富文本上传本地图片并保存（停用公告不向在线用户推送）；切换登录模式后浏览器退出且 HTTP 拒绝旧令牌。单独用图形验证码完成过真实登录；自动套件仅在专用测试库临时关闭验证码，结束后恢复。浏览器阻止出网，种子数据的外链头像使用本地图片替身。 |
| 已知依赖公告 | `govulncheck` 对当前 Windows 构建目标的源码符号扫描无命中；`pnpm audit` 对最终锁文件各严重级别均为 0，未屏蔽公告。结果与检查当日的公告库有关，不是“系统无漏洞”证明。 |

**未验收：** 仓库不附带真实 CZ88/QQWry 地理库。本次按本地 CZ88 配置显式运行 3 项地理查询用例时因缺少 `qqwry-utf8.dat` 失败；没有改查公网服务，也没有把失败改记为通过。支付商沙箱/生产、真实短信、云存储以及线上峰值容量也不在本次验证范围内。

## 快速复现

Go 最低版本以 `server/go.mod` 为准（本次 1.27.5）。离线构建机应预装匹配的 Go 并准备好模块缓存，不要依赖运行时下载工具链。前端使用 Node.js `^20.19.0 || >=22.12.0`、pnpm 10.34.9 和仓库锁文件。

```sh
# 从仓库根目录执行
(cd server && go build ./... && go vet ./... && go test -count=1 ./...)
(cd server && go vet -tags=integration ./internal/logic/pay)
# 以下需要支持 race 的工具链和 C 编译器；本次在 WSL/Linux 执行
(cd server && CGO_ENABLED=1 go test -race -count=1 ./...)
(cd web && pnpm install --frozen-lockfile && pnpm run test:unit && pnpm run build)
(cd web && pnpm audit --registry=https://registry.npmjs.org)
# 预先安装官方 govulncheck；本次使用 v1.9.0
(cd server && govulncheck ./...)
```

HTML 标题和运行时配置脚本由 Vite 自身的 HTML 钩子注入，不再依赖额外的 EJS/HTML 解析链。顶层 await 转换保留已实测兼容的插件/SWC 组合；修改构建依赖后同时重跑冻结安装、审计、构建和页面验收。

## 专用数据库与缓存测试

**只使用全新、可丢弃的本机实例。** 测试库名不是授权边界，不要把现有业务库改名当测试库。迁移命令按命名空间工作，不能从非空的业务缓存中挑几条当测试数据。不要并行运行共用同一个 SQL 库或 Redis 库号的套件。

以下命令从 `server` 目录执行。`HOTGO_SQLCACHE_DSN` / `HOTGO_PAYMENT_TEST_DSN` 使用服务端配置中 `mysql:…@tcp(127.0.0.1:端口)/库名` 或 `pgsql:…@tcp(127.0.0.1:端口)/库名` 的形式，由本地环境注入，不要提交凭据。

```sh
go build -o "$PWD/hotgo-acceptance" .
export HOTGO_CACHE_BINARY="$PWD/hotgo-acceptance"  # Windows 使用对应 .exe 绝对路径
export HOTGO_CACHE_INTEGRATION=1
export HOTGO_CACHE_REDIS_ADDR='127.0.0.1:测试端口'
export HOTGO_CACHE_REDIS_DB=14                   # 专用空 DB，编号 >= 10；有密码设置 HOTGO_CACHE_REDIS_PASS
export HOTGO_SQLCACHE_DIALECT=mysql               # 改成 pgsql 并设置相应 DSN，再跑一遍
# 设置 HOTGO_SQLCACHE_DSN：回环 IP，库名 hotgo_cache_acceptance
# 迁移套件会建缓存表；已有表必须为空，且验收期间不得有其他写入者。
go test -count=1 ./internal/library/cache/sqlcache -run '^TestLiveSQLAdapter$' -v
go test -count=1 ./internal/library/cache -run '^TestLiveCacheMigrationCLI$' -v
```

资金测试在**另一专用库** `hotgo_business_acceptance` 运行。先导入该数据库方言的完整初始化文件，再设置 `HOTGO_PAYMENT_TEST_DSN`；测试要求回环 IP 且精确库名匹配。测试创建独立用户、订单及限定于测试数据的约束，退出时清理，不重置整库。

```sh
HOTGO_PAYMENT_INTEGRATION=1 go test -tags=integration -count=1 ./internal/logic/pay -v
# 在支持 race 的环境重跑（同一时刻只运行一份）
HOTGO_PAYMENT_INTEGRATION=1 CGO_ENABLED=1 go test -race -tags=integration -count=1 ./internal/logic/pay
```

- 管理员可以维护订单说明、调整未出支付单的待付款草稿并关闭草稿；订单号、收款人、已出单金额和入账/退款状态不能通过通用编辑接口重写。普通用户不能调用后台编辑和改状态接口。
- 以分为单位核对金额。支付渠道通知的订单总额与本地下单额匹配；充值入账仍要求实付金额覆盖充值额。超时不代表下单失败，保留订单和商户单号用于迟到通知与对账。
- 退款明确未提交或确认拒绝时才允许本地补偿。微信 `PROCESSING`、支付宝未确认资金变动、渠道超时、平台成功但本地记录未提交时，不自动恢复余额或重新发起退款。用保存的业务单号、商户单号和退款单号核对平台最终结果，**不要手工把状态改回待付款或删除支付记录**。

其他集成测试：使用专门的 `GF_GCFG_FILE` 后开启 `HOTGO_REDIS_INTEGRATION=1`（锁）、`HOTGO_DB_INTEGRATION=1`（排序/租户）、`HOTGO_CASBIN_INTEGRATION=1`（会写策略，因此需要独立业务测试库与 Casbin 模型）。`HOTGO_TCP_INTEGRATION=1` 使用本机回环地址的临时端口运行 TCP 消息和 RPC 示例，本次还在独立 Linux 网络命名空间运行了带 `-race` 的示例。排序、租户钩子和 Casbin 示例使用另一专用 MySQL 库通过；其中租户钩子保持原有 ORM dry-run 行为。

如需验收**真实离线 IP 归属地**，先取得有使用权的 CZ88 UTF-8 数据，把它放在 `server/config/ip/qqwry-utf8.dat`，准备 `system.ipMethod: cz88` 的本地配置。在 `server` 目录用 `go test -c -o ./location-acceptance.test ./internal/library/location` 编译，再从同一目录设置 `GF_GCFG_FILE` 和 `HOTGO_LOCATION_INTEGRATION=1` 运行该测试二进制，使相对数据路径指向正确位置。没有数据文件时不能验证真实地理结果；不要自动切换到公网 Whois。

## 本机性能基线，不是容量承诺

每个驱动串行执行 **100 次**同一小对象的 `Set + Get`，不是 100 个并发，也不是每秒 10 万个请求。以下为 Windows 客户端访问 WSL 本机测试服务的观测值，受文件系统、同步写盘、数据库配置和虚拟化开销影响。

| 驱动 | 单次 Set + Get 耗时 |
|---|---:|
| Memory | 约 1.4–1.9 微秒 |
| Redis | 约 0.40 毫秒 |
| File | 约 2.5–6.9 毫秒 |
| SQL / PostgreSQL | 约 2.26 毫秒 |
| SQL / MySQL | 约 88.9 毫秒 |

```sh
# Memory/File 不接触外部服务；真实驱动另需上文的专用 DSN、回环 Redis 地址及 DB 编号。
go test ./internal/library/cache -run '^$' -bench '^BenchmarkAdapterSetGet$' -benchtime=100x -benchmem
HOTGO_CACHE_BENCHMARK=1 go test ./internal/library/cache -run '^$' -bench '^BenchmarkAdapterSetGet$' -benchtime=100x -benchmem
```

生产优先 Redis；SQL 是单实例过渡方案，file 只用于本机调试。要回答目标是否能承载 10 万 QPS，需要给出请求分布、并发连接数、读写比例、延迟目标和目标机器配置，在独立环境另行测量。
