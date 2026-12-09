## 系统安装

目录

- 环境要求
- 安装

### 环境要求

- node版本 >= v20.0.0
- golang版本 >= v1.23
- goframe版本 >=v2.9.4
- mysql版本 >=5.7 或 postgresql版本 >=14
- redis版本 >=6.0（**生产必需**；仅开发环境不装也能跑，默认 `cache.adapter: auto` 只在开发模式降级为进程内缓存，生产模式/集群不会降级）

> 必须先看[环境搭建文档](start-environment.md)，如果安装遇到问题务必先查看[常见问题文档](start-issue.md)

### 安装

> **生产环境务必阅读的两项配置**
>
> **1. 反向代理与可信代理（`rateLimit.trustedProxies`）**
>
> 服务端判断客户端来源 IP 时，只有在“直接连接方属于可信代理”的情况下才会采信 `X-Forwarded-For` 请求头。
> 如果前面有 Nginx、Traefik、负载均衡等反向代理，却不配置可信代理，所有请求都会被识别成代理的那一个 IP，
> 导致登录限速、黑名单、短信日发送上限全部按同一个 IP 计数；反过来，如果配置成 `["*"]` 或过于宽松的网段，
> 客户端可以自行伪造 `X-Forwarded-For` 头绕过这些限制。
>
> ```yaml
> # config/config.yaml
> rateLimit:
>   trustedProxies:
>     - 127.0.0.1
>     - 10.0.0.0/8        # 只填实际反代所在的地址或网段
> ```
>
> 没有反向代理、服务直接暴露公网时保持空数组 `[]` 即可。
>
> **2. Redis 与缓存驱动（`cache.adapter`）**
>
> 默认缓存驱动为 `auto`：优先连接 Redis，连接不到时**仅开发模式（非 product、非集群）**降级为进程内内存缓存；**生产模式或集群部署下不会降级，Redis 不可用会直接拒绝启动**。生产环境请显式配置 `redis`；可选驱动为 `auto|redis|sql|file|memory`，旧配置中的 `pgsql` 等价于 `sql`：
>
> ```yaml
> cache:
>   adapter: "auto"
>   fileDir: "./config/storage/cache" # adapter=file 时使用
> redis:
>   default:
>     address: "127.0.0.1:6379"
>     db: "2"
>     pass: ""
> ```
>
> 登录会话、限速令牌桶、分布式锁、验证码、分片上传进度都依赖缓存。缓存层默认 `auto`：**仅开发模式**没有 Redis 时可降级为进程内内存；生产模式/集群不会降级，Redis 不可用会拒绝启动。缓存迁移等离线工具也不需要业务数据库。但**完整应用仍需配置业务数据库并导入初始化 SQL**（见下文“配置你的站点信息”），不要理解为“整个应用无数据库也能启动”。生产环境推荐显式配置 `redis`。
>
> | 驱动 | 配置 | 适用场景 | 说明 |
> |------|------|----------|------|
> | **auto（默认）** | `cache.adapter: auto` | 开发、单机调试 | 先探测 Redis；仅开发模式连不上时降级为进程内内存缓存。生产模式/集群不降级，Redis 不可用直接拒绝启动 |
> | **Redis（生产首选）** | `cache.adapter: redis` | 生产环境、多实例 | 连不上直接拒绝启动。登录会话撤销、限速令牌桶需要它跨实例共享 |
> | SQL 缓存 | `cache.adapter: sql` | 无 Redis 的单机过渡方案 | 复用业务库（MySQL/PostgreSQL），启动时自动创建 `hg_sys_cache`；性能远低于 Redis，不能提供集群限速、Pub/Sub 或分布式锁 |
> | 文件缓存 | `cache.adapter: file` | 本机单进程调试 | 单进程内临时文件原子替换，但不提供跨进程锁，**不要用于生产或多实例** |
> | 内存缓存 | `cache.adapter: memory` | 单元测试 | 进程重启即丢失，多实例互不可见 |
>
> **上线切换缓存驱动**：开发用默认 `auto`，上线显式配置 `cache.adapter: redis`，代码和表结构都不需要调整；Redis 是生产推荐驱动。开启集群部署（`system.isCluster: true`）时配置 `sql`、`file` 或 `memory`，服务会**直接拒绝启动**；只有 Redis 能提供跨实例限速、Pub/Sub 和分布式锁。老配置中的 `adapter: "pgsql"` 仍然兼容，等价于 `sql`。
>
> **切换前的数据迁移**（可选）：这是离线工具，不是在线热迁移。如果旧驱动是 file/sql/redis，并且需要保留在线用户与分片进度，请**先停服并备份源数据**，在维护窗口执行：
>
> ```shell
> cd server
> # dry-run 全程只读：不写目标、不建表、不建目录、不删除任何数据
> go run main.go tools -m=cache -a1=file -a2=redis -a3=dry
> # 正式复制：默认不覆盖、不删源；遇到目标同名键冲突直接失败并禁止切换
> go run main.go tools -m=cache -a1=file -a2=redis
> # 显式覆盖目标冲突；全部键写后校验成功才删除源
> go run main.go tools -m=cache -a1=file -a2=redis -a3=overwrite -a4=delete-source
> # 再修改 config.yaml 的 cache.adapter 并重启
> ```
>
> 迁移按绝对到期时间保留 TTL；撤销墓碑（`token_revoked`，TTL 为 0 或超长寿命时永久保留）、用户/全局世代、登录令牌/会话、分片上传进度会成组迁移，避免被踢账号复活。写后逐键校验值与到期时间，失败会回滚已写入的目标键且不删除源。`delete-source` 跨存储不具备真正事务一致性，工具会尽力恢复中断清理的源键，但仍必须先备份。Redis 使用 `SCAN`，不会用 `KEYS *` 阻塞实例。验证码、登录失败计数等短命数据会跳过。
>
> `memory` 属于运行中进程私有数据，离线命令不能迁移；从 auto 的内存降级切到 Redis 时让用户重新登录、分片重传即可。旧版 file 文件内容没有记录原始 key（文件名又是 SHA-256），无法逆向恢复；工具会**明确拒绝**迁移损坏或无法反推 key 的旧格式数据，不存在“允许部分丢失”的危险选项，请先备份并修复源数据。
>
> 不迁移也可以，代价只是所有用户重新登录、未完成分片重新上传。
>
> 无论选哪种驱动，改密、管理员重置密码、禁用账号、踢出设备都会立即让对应令牌失效，不依赖自然过期（内存/文件驱动下仅对当前实例生效）。

一、克隆项目

```
git clone https://github.com/bufanyun/hotgo.git && cd hotgo
```

二、配置你的站点信息

1、服务端：
- 项目数据库文件 `config/storage/data/hotgo.sql` 创建数据库并导入
- 将配置文件 `config/config.example.yaml` 复制后改为`config/config.yaml`
- 将`config/config.yaml`中的`database.default.link`数据库配置改为你自己的：
```yaml
# Database. 配置参考：https://goframe.org/pages/viewpage.action?pageId=1114245
database:
  logger:
    path: "logs/database"                       # 日志文件路径。默认为空，表示关闭，仅输出到终端
    <<: *defaultLogger
    stdout: true
  default:
#   link: "mysql:账号:密码@tcp(127.0.0.1:3306)/数据库名?loc=Local&parseTime=true&charset=utf8mb4"
    link: "mysql:hotgo:hg123456.@tcp(127.0.0.1:3306)/hotgo?loc=Local&parseTime=true&charset=utf8mb4"
    debug: true
    Prefix: "hg_"
```

- 将`config/hack/config.yaml`中的`gfcli.gen.dao[0].link`数据库配置改为你自己的：
```yaml
gfcli:
  gen:
    dao:
      - link: "mysql:hotgo:hg123456.@tcp(127.0.0.1:3306)/hotgo?loc=Local&parseTime=true&charset=utf8mb4"
        group: "default"                                                # 分组 使用hotgo代码生成功能时必须填
        #        tables:          ""                                    # 指定当前数据库中需要执行代码生成的数据表。如果为空，表示数据库的所有表都会生成。
        tablesEx:        "hg_sys_addons_install,hg_sys_cache,hg_sys_queue_message"                        # 指定当前数据库中需要排除代码生成的数据表。
        removePrefix: "hg_"
        descriptionTag: true
        noModelComment: true
        jsonCase: "CamelLower"
        gJsonSupport: true
        clear: false
```

2、web前端：
- 配置服务端地址，包含在以下文件中：
* /hotgo/web/.env.development
* /hotgo/web/.env.production
* /hotgo/web/.env


三、 启动服务

1、服务端：
```shell
      cd server
      
      # 设置国内代理，如果已经设置好了代理可以跳过
      go env -w GOPROXY=https://goproxy.io,direct
      
      # 更新包
      go mod tidy  
      
      # 查看命令行方法
      go run main.go help
      
      # 启动所有服务
      go run main.go  # 热编译启动： gf run main.go
```

2、web前端：
```shell
    cd web
    # 首先确定你以安装node16.0以上版本并安装了包[npm、pnpm]，否则可能会出现一些未知报错
    
    # 安装依赖
    pnpm install 
    
    # 启动web项目
    pnpm run dev 
    
    # 如果顺利，至此到浏览器打开：http://你的IP:8001/admin
    # 登录账号：admin, 密码：123456
```





