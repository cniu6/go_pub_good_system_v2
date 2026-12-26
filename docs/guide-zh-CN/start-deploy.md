## 生产部署

目录

- 一键打包（推荐）
- 安全隔离打包与升级
- 容器与 Kubernetes
- 手动编译
- 产物结构
- 生产入口配置
- 修改生产配置文件
- 启动服务
- Nginx配置

### 一键打包（推荐）

项目根目录的 `build.bat` 只交叉编译一个 Linux amd64 目标：先在系统临时目录复制源码、构建前端并用 GoFrame `gres` 压缩、嵌入静态资源，编译再用 UPX `--lzma` 压缩和校验 `hotgo`。所有中间产物都在隔离临时目录中，**不会清空根目录 `build/`，也不会删除旧运行数据**。本地开发继续使用开发环境配置和 `go run`。

```bat
REM Vite 自动读取 web/.env.production
build.bat

REM 复用按当前 web/.env.production 构建的 web/dist
build.bat skipweb
```

安全隔离打包调用方法（主代理最终本机新包也按此方式）：

1. 先确认 `web/.env.production` 的 `VITE_PUBLIC_PATH` 与 `VITE_GLOB_API_URL_PREFIX`。`build.bat` 不接收入口参数；如需不同入口，改该文件并重新构建前端。
2. 默认输出目录是项目根的 `build/`。可用环境变量 `BUILD_OUT` 指定**项目目录之外**的独立发布目录，工具会拒绝指向项目内部、`server/`、`web/` 的危险路径。示例：
   ```bat
   set BUILD_OUT=C:\release\hotgo-prod
   build.bat
   ```
3. 构建先在 `%TEMP%\hotgo-build-<guid>` 完成：前端产物不匹配、编译/UPX 失败时直接退出，旧发布目录保持不变。成功后 `server/tools/packrelease` 只覆盖 `hotgo` 和配置文件，并用旧 `config/config.yaml` 作为基准增量合并；`cert/`、`cache/`、`diskqueue/`、`logs/`、上传文件等运行数据不会删除。
4. 升级前仍建议自行备份数据库与 `config/`、`logs/`；本脚本只保证不删除旧数据，不负责回滚数据库结构变更。

前端和后端入口都从 `web/.env.production` 读取：`VITE_PUBLIC_PATH` 控制前端静态资源基路径，`VITE_GLOB_API_URL_PREFIX` 控制前端 API 与后端管理路由前缀，两者可按部署路径分别设置；后端 WebSocket、swagger 和 api.json 从 API 前缀派生。BAT 不接收入口参数、不覆盖 Vite 环境变量。

管理员 API 的入口路径不替代 `AdminAuth` 或防爆破。访问限速覆盖后台 API、普通 `/api`、健康检查、支付回调及通过主 HTTP 服务注册的插件 admin/api 路由。请求先按来源 IP 计数；通过原有认证和权限检查的后台请求再按管理员账号计数。普通 `/api` 不新增登录要求。WebSocket、TCP 和静态资源不纳入限速。

- 默认 IP 额度：后台 `20 次/秒、突发 40`，普通 API `10 次/秒、突发 20`。后台账号和手机登录共享同一个 IP 桶，初始突发 10 次，约每 6 秒补 1 次；原有账号/手机号连续失败锁继续生效。
- 默认账号额度：普通管理员 `5 次/秒、突发 10`，超管 `20 次/秒、突发 40`。档位优先级为账号绑定、超管专档、角色绑定、应用默认；同角色账号不共享额度。
- 在后台菜单「访问限速」中按应用、HTTP 方法和去掉部署前缀后的注册路径配置接口。例如后台字典接口使用 `GET /dictData/option/{Type}`，不要填写某个实际参数值。同一 IP 桶组必须使用相同速率和突发值。关闭单条接口规则只关闭它的 IP 桶，不会取消账号限速或鉴权。
- 档位接口覆盖可只填速率或突发值；两项都留空即移除接口覆盖。删除数据库同名规则或档位可回到 YAML 默认；全局开关和可信代理也可分别恢复部署默认。

已有数据库先执行当前数据库类型对应的 `config/storage/data/upgrade/api_rate_limit_*.sql`。按 `config.example.yaml` 的 `rateLimit` 段设置部署默认，后台只保存覆盖项。单机开发使用 `auto`、SQL、file 或 memory 时，限速改用进程内令牌桶，仅当前实例有效；多实例部署必须使用 Redis，与所有节点共用同一数据库、Redis 和限速默认配置，并启用 `system.isCluster`。保存后本节点立即生效，其他节点收到 Redis 通知后刷新；漏收通知的节点每 30 秒检查一次数据库版本。超限返回 HTTP 429 和 `Retry-After`；Redis 模式故障时受保护请求返回 HTTP 503，不进入业务处理。页面统计为当前节点的令牌桶检查次数，不是集群请求总量。

默认直接使用 TCP 连接来源，不信任 `X-Forwarded-For`。只有经过可信反向代理时，才在后台「可信代理」或 `rateLimit.trustedProxies` 填写实际代理 IP/CIDR；代理应正确追加 `X-Forwarded-For`。应用从链尾向前查找第一个非可信地址。只有 `rateLimit.trustedProxies` 未设置时，才兼容读取 `router.admin.loginRateLimit.trustedProxies`；显式空列表表示不信任任何代理。

前端生产构建会压缩 HTML、JavaScript 和 CSS；前后端应用代码及前端资源合并在 `build/hotgo`。运行配置、模板、插件数据、日志、上传文件等仍保留在 `build/config/` 和 `build/logs/`，因此是“前后端一个可执行文件”，不是整个部署只有一个文件。

打包时 `server/tools/packrelease` 从同一个 `.env.production` 读取入口，按 YAML 结构增量更新输出目录的 `config/config.yaml`：`system.mode=product`、`debug=false`，并同步 `router.admin.prefix`、`router.admin.publicPath`、`router.websocket.prefix`、`server.openapiPath` 和 `server.swaggerPath`。数据库地址、令牌密钥、证书路径、上传路径等用户值会保留；`router.admin.exceptAuth` 若已有列表，只补齐缺失的会话相关项（`/site/sessionList`、`/site/kickSession`、`/site/updateLoginMode`），不删除已有项。旧配置缺少 `rateLimit` 时不写入空默认值，运行时继续按既有逻辑兼容 `router.admin.loginRateLimit.trustedProxies`。前端产物中的 API 前缀与 `.env.production` 不一致会中止打包并提示重新构建，避免前后端入口错配。

### 安全隔离打包与升级

- 每次打包只替换发布目录中的 `hotgo` 与配置模板文件，`config/config.yaml` 用旧文件做基准增量更新，绝不 `rd /s /q` 整个输出目录。
- `config/storage/cert/`、`config/storage/cache/`、`config/storage/diskqueue/`、`logs/` 中的证书、缓存、磁盘队列和日志均保留；磁盘队列旧布局 `config/storage/diskqueue/<group>/_delay`、`_dead` 与 `queue.disk.path` 自定义路径一并保留。
- 使用 `build.bat skipweb` 时，`packrelease` 会先校验 `web/dist/index.html` 引用的 `app.config.js` 路径和 `app.config.js` 中的 API 前缀；不匹配则拒绝覆盖旧输出。
- 升级旧部署：先保留旧 `build/config` 与 `build/logs`，运行新包后检查 `config.yaml` 是否补齐会话相关 `exceptAuth`。若修改了 `.env.production` 的入口前缀，打包时会明确提示旧→新；Linux 程序与配置必须一起切换，回滚时同时恢复旧程序和旧配置，不要只回滚其中一项。
- CZ88 外部 IP 库不是仓库自带资源：如使用 `system.ipMethod=cz88`，需自行取得有使用权的 UTF-8 QQWry 数据并放到运行时 `config/ip/qqwry-utf8.dat`；镜像中不烘焙该数据，升级时保留 `config/ip/`。默认 `whois` 模式不依赖该文件。
- 静态检查：`cd server && go test ./tools/deploycheck ./tools/packrelease ./tools/packfrontend`，验证 Dockerfile 不烘焙密钥/证书/运行数据、entrypoint 前台 exec、路径一致及配置合并规则；该检查不调用 Docker、kubectl 或外网。

### 容器与 Kubernetes

Docker 镜像只包含 `build/hotgo` 和 `deploy/docker/entrypoint.sh`，`.dockerignore` 排除 `config.yaml`、证书、存储、日志、`.env` 和源码缓存。容器以前台 `exec ./hotgo` 运行，不使用后台进程加 `tail` 保活。运行配置必须在启动时挂载：

```shell
docker run --rm -p 8000:8000 \
  -v /srv/hotgo/config:/app/config:ro \
  -v /srv/hotgo/logs:/app/logs \
  hotgo:tag
```

镜像构建入口为 `server/Makefile` 的 `make image tag=...`：直接在仓库根目录运行 `docker build -f deploy/docker/Dockerfile`，使构建上下文、`.dockerignore` 与 Dockerfile 中的 `build/hotgo`、`deploy/docker/` 路径一致；先运行 `build.bat` 准备可执行文件。

`deploy/kustomize/kustomize/` 的 base/overlay 可离线渲染检查，不执行 apply：

```shell
cd server && make kustomize.render TAG=develop
```

overlay 中的 ConfigMap 仅提供最小非敏感示例；真实 `config.yaml`、证书和 Secret 应通过独立 ConfigMap/Secret 或卷挂载注入，不要把凭据写入镜像或源码。`make deploy` 会执行真实 `kubectl apply`，仅在确认目标集群后运行。

### 手动编译（前端外置）

下面的手动流程仍把前端放在 `server/config/public/admin/`，不会生成前后端单文件；若修改 `web/.env.production` 的 `VITE_PUBLIC_PATH`，也要同步调整手动部署目录。需要嵌入式产物时请运行上面的一键脚本。

```shell
cd server                                             # 切换到服务端目录下
rm -rf ./config/public/admin/                         # 删除之前的web资源
mkdir ./config/public/admin/                          # 重新创建web资源存放目录，除首次编译后续可以跳过执行此步骤
cd ../web && pnpm run build                           # 切换到web项目下，编译web项目
\cp -rf ./dist/*  ../server/config/public/admin/      # 将编译好的web资源复制到server对应的资源存放路径下
cd ../server                                          # 切换回服务端目录下
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "-s -w" -o ./temp/hotgo main.go

# 不出意外你已经编译好了hotgo可执行文件！
```

> 也支持 `cd server && make build` 一键编译（需 make 与 gf cli 环境），该手动流程仍以外置资源部署。
> `config/hack/config.yaml` 中 `gfcli.build` 仅为 gf cli 的开发编译参数；根目录 `build.bat`
> 会在构建时生成 `internal/packed` 资源包并由主程序导入，从而把后台前端嵌入可执行文件。

### 产物结构

```
build/
├── hotgo                # Linux amd64 静态二进制
├── config/              # 全部运行时依赖（配置/模板/静态资源/i18n/插件资源/建库SQL等）
│   ├── config.yaml
│   ├── casbin.conf
│   ├── i18n/
│   ├── public/           # 其他静态文件和上传内容；后台 SPA 已嵌入 hotgo
│   ├── template/
│   ├── addons/
│   ├── generate/
│   ├── hack/
│   ├── ip/
│   └── storage/         # data(建库SQL)/cert(证书)/cache/diskqueue
└── logs/                # 运行日志目录
```

### 生产入口配置

静态资源目录由 `VITE_PUBLIC_PATH` 决定，后端管理 API 路由由 `VITE_GLOB_API_URL_PREFIX` 决定；两者在同一个 `web/.env.production` 中分别配置，默认值均为 `/admin`。需要调整时按实际访问路径设置，再运行 `build.bat`，不向 BAT 传入口参数。

使用 `build.bat skipweb` 时，脚本会检查 `web/dist` 的 `index.html` 和 `app.config.js`；页面或 API 前缀不匹配、产物缺失会在清空旧 `build` 前中止。修改入口后运行 `build.bat` 重新构建前端。日常本机开发使用 `.env.development` 和 `go run`；根目录打包脚本只生成 Linux amd64 产物。

一键打包会把管理 API 前缀和由它派生的 WebSocket 路径写入输出的 `config/config.yaml`，并启用 `router.websocket.sameOrigin`。例如 `VITE_GLOB_API_URL_PREFIX=/admin` 对应 `/admin/socket`，改为 `/ops/console` 则对应 `/ops/console/socket`，设为 `/` 时是 `/socket`。前端从服务端读取实际路径，使用当前页面的域名和端口，HTTP 用 `ws://`，HTTPS 用 `wss://`；后台「基本配置」无需填写 WebSocket 地址。兼容入口 `/login` 按 `VITE_PUBLIC_PATH` 跳转到前端页面，不使用管理 API 前缀。同源打包时 `VITE_GLOB_API_URL` 留空，普通 `/api` 路由不随管理前缀改变。

### 修改生产配置文件
- 配置文件：`config/config.yaml`
> 修改数据库地址、缓存驱动、队列驱动等（mode/debug 已由打包脚本自动生产化）


### 启动服务
```shell
cd build && chmod +x hotgo && ./hotgo
# 后台入口：http://服务器IP:8000/<入口名>
```

> 其他启动方式可参考 gf 官方推荐：https://goframe.org/pages/viewpage.action?pageId=1114403


### 宝塔 / Nginx 整站反向代理

在宝塔添加一条反向代理，将整个站点转发到 Go 的 HTTP 服务，例如 `http://127.0.0.1:7154`。Go 的 `server.address` 要监听同一端口，例如 `127.0.0.1:7154`；若仍使用默认 `8000`，代理目标也填 `8000`。`proxy_pass` 只填上游地址，不附加 URI；保留 HTTP/1.1 和升级头即可，伪静态留空，不需要单独配置 `/socket` 或管理入口。

```nginx
location / {
    proxy_pass http://127.0.0.1:7154;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 86400s;
}
```

页面、静态资源、API 和 WebSocket 都通过这条代理到达同一个 Go 服务。用域名加 `VITE_PUBLIC_PATH` 访问后台，例如 `https://example.com/admin/`。如需按真实客户端 IP 限速，按前文只信任 Go 看到的代理连接来源 IP；同机环回代理可配置 `127.0.0.1`。
