## 环境搭建

### 前端

安装 [Node.js](https://nodejs.org/zh-cn/) 和 pnpm 10.34.9。Node.js 版本须符合前端清单的 `^20.19.0 || >=22.12.0`，不要使用旧版 Node 16/18。用 `node -v`、`pnpm -v` 检查实际版本，再在 `web` 目录执行 `pnpm install --frozen-lockfile`。

### 后端

从 [Go 官方下载页](https://go.dev/dl/) 安装符合 `server/go.mod` 的工具链（当前最低为 Go 1.27.5），用 `go version` 检查。离线机器提前准备工具链和依赖缓存。构建不需要连接业务库；启动完整应用则需要 MySQL（InnoDB）或 PostgreSQL，并导入对应方言的初始化 SQL。

生产优先 Redis。默认缓存 `auto` 只允许开发单实例在 Redis 不可用时回退到内存。安装、可信代理、缓存选择与旧库升级步骤见[安装文档](start-installation.md)；测试命令、所需数据和验证范围见[本地验收指南](start-acceptance.md)。
