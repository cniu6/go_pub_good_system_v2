## 生产部署

目录

- 一键打包（推荐）
- 手动编译
- 产物结构
- 隐藏后台入口
- 修改生产配置文件
- 启动服务
- Nginx配置

### 一键打包（推荐）

项目根目录提供 `build.bat`，一次完成前端构建、依赖拷贝与 Linux amd64 交叉编译：

```bat
REM 普通打包，后台入口为 /admin
build.bat

REM 隐藏后台入口（推荐生产使用），如：
build.bat sys-mgr-x8

REM 跳过前端构建（沿用已有 web/dist）
build.bat skipweb [入口名]
```

产物输出到根目录 `build/`：静态链接 ELF 二进制（CGO_ENABLED=0，无 glibc 依赖）+ `config/` 依赖目录 + `logs/`。

打包时 `deploy/pack_config.ps1` 会自动把 `build/config/config.yaml` 生产化：
`system.mode=product`、`debug=false`，并按入口名重写 `router.admin.prefix`、
`router.websocket.prefix`、`server.openapiPath`、`server.swaggerPath`。

### 手动编译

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

> 也支持 `cd server && make build` 一键编译（需 make 与 gf cli 环境）。
> `config/hack/config.yaml` 中 `gfcli.build` 仅为 gf cli 的开发编译参数，无资源内嵌配置，
> 所有资源一律以 `config/` 目录外置形式部署。

### 产物结构

```
build/
├── hotgo                # Linux amd64 静态二进制
├── config/              # 全部运行时依赖（配置/模板/静态资源/i18n/插件资源/建库SQL等）
│   ├── config.yaml
│   ├── casbin.conf
│   ├── i18n/
│   ├── public/
│   │   └── <入口名>/     # 前端 SPA（默认 admin）
│   ├── template/
│   ├── addons/
│   ├── generate/
│   ├── hack/
│   ├── ip/
│   └── storage/         # data(建库SQL)/cert(证书)/cache/diskqueue
└── logs/                # 运行日志目录
```

### 隐藏后台入口

后台 SPA、后台 REST API、websocket、swagger、api.json 统一挂在 `/<入口名>` 前缀下，
`/admin` 返回 404。前台 `/`、`/home`、`/api` 等路由不受影响。

- 打包：`build.bat <入口名>` 注入到前端 `VITE_PUBLIC_PATH`、`VITE_GLOB_API_URL_PREFIX`
  与后端 `router.admin.prefix` 等配置，一个参数五处联动
- 入口名等同访问口令，生产环境建议随机串（如 `sys-mgr-x8`），不要使用字典词汇
- 域名部署时记得把后台「基本配置」中的 websocket 地址改为 `wss://域名/<入口名>/socket`

### 修改生产配置文件
- 配置文件：`config/config.yaml`
> 修改数据库地址、缓存驱动、队列驱动等（mode/debug 已由打包脚本自动生产化）


### 启动服务
```shell
cd build && chmod +x hotgo && ./hotgo
# 后台入口：http://服务器IP:8000/<入口名>
```

> 其他启动方式可参考 gf 官方推荐：https://goframe.org/pages/viewpage.action?pageId=1114403


### Nginx配置
```
      # websocket（默认 /socket，隐藏入口部署时改为 /<入口名>/socket）
      location = /socket  {
  			proxy_pass http://127.0.0.1:8000/socket;
  			proxy_set_header X-Real-IP $remote_addr;
  			proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  			proxy_set_header Host $host;
  			proxy_set_header X-NginX-Proxy true;
  			proxy_http_version 1.1;
  			proxy_set_header Upgrade $http_upgrade;
  			proxy_set_header Connection "Upgrade";
  			proxy_connect_timeout 600s;
  			proxy_read_timeout 600;
  			proxy_send_timeout 600s;
      }

      # http
      location ^~ / {
          proxy_set_header Host $http_host;
          proxy_set_header  X-Real-IP $remote_addr;
          proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
          proxy_set_header X-Forwarded-Proto $scheme;
          proxy_pass http://127.0.0.1:8000/;
          proxy_redirect off;
          proxy_buffering off;
          proxy_http_version 1.1;
          proxy_set_header Upgrade $http_upgrade;
          proxy_set_header Connection upgrade;
    }
```
