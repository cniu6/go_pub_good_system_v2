---
name: hotgo-architecture
description: 了解 HotGo 系统架构、功能归属、服务启动/请求/关闭链路，或分析跨 server、web、插件边界任务时使用。
---

# HotGo 系统架构

## 项目范围

本技能描述仓库的 HotGo 主项目：`server/` 是 GoFrame 后端，`web/` 是 Vue 管理前端，`docs/guide-zh-CN/` 是项目指南，`deploy/` 存放部署清单。`资料/pub_good_system/` 是独立项目，不并入本架构图。

遇到产品代码改动，先从仓库根目录完整阅读 `AGENTS.md`；它是项目编码约定的权威来源。按任务进入 `hotgo-backend`、`hotgo-frontend` 或 `hotgo-addon-development`，本技能负责系统地图和跨边界定位，不替代专题规则。

## 系统职责地图

### 服务端 `server/`

- `main.go`：安装数据库/Redis 驱动，初始化全局状态，并通过匿名导入加载主逻辑和 `addons/modules` 中的插件包，最后运行命令入口。
- `internal/cmd/`：组织 `all`、`http`、`queue`、`cron` 等命令及信号关闭流程。默认 `all` 入口并行启动 HTTP、队列和定时任务服务。
- `api/`：GoFrame HTTP/TCP/WebSocket 接口契约；`internal/controller/`：入口控制器；`internal/service/`：业务服务接口及注册点；`internal/logic/`：业务实现；`internal/dao/`：数据访问。
- `internal/router/`：后台、API、Home 和 WebSocket 主路由及生成路由注册；`internal/model/`：配置、实体、输入和响应等模型；`internal/consts/`：业务常量；`internal/global/`：进程级全局初始化和状态。
- `internal/library/`：项目内基础能力，例如插件管理、权限、数据访问封装、队列、缓存、支付、存储等；`utility/`：可复用通用工具。新增能力前先查已有实现和 `AGENTS.md`，不要另造平行机制。缓存驱动由 `internal/library/cache` 统一选择；Redis 才提供跨实例限速、Pub/Sub 和分布式锁，SQL/file/memory 属于单实例过渡边界。
- `addons/`：可插拔业务模块。单个插件拥有自己的包结构与服务入口，仍运行在主服务进程内；插件注册及启停细节见 `hotgo-addon-development`。

### 前端 `web/`

- `src/api/`：前端 API 调用；`src/views/`：业务页面；`src/router/`：路由；`src/store/`：Pinia 状态。
- `src/components/`、`src/hooks/`、`src/utils/`、`src/locale/` 提供共享 UI、逻辑、工具和本地化入口。
- 项目技术栈和可运行命令以 `web/package.json` 为准；具体页面、权限、字典及请求模式由 `hotgo-frontend` 指引。

### 功能域索引

根目录 `README.md` 描述的系统能力包括后台用户/部门/岗位/角色与权限、配置/字典/日志/监控、资金与支付、附件存储、代码生成和插件、队列与定时任务、WebSocket/TCP、公告与地区数据。该列表是代码导航，不证明某项功能在任意部署环境都已配置或启用；回答当前实现时需继续查看对应 `server/api/`、`internal/`、`addons/`、`web/src/` 或功能指南。

## 关键运行链路

### 进程启动与关闭

1. `server/main.go` 调用 `global.Init`，运行 `cmd.Main`。
2. `server/internal/cmd/cmd.go` 的默认主命令进入 `All`，启动 HTTP、Queue、Cron 命令并协调关闭。
3. `server/internal/cmd/http.go` 配置 HTTP hooks 和全局中间件、注册 Admin/Api/WebSocket/Home 主路由，并启动已安装插件；随后初始化权限及其他服务组件并运行 HTTP 服务。
4. 信号处理和 `server/internal/cmd/handler_shutdown.go` 协调服务退出；HTTP 关闭路径停止 WebSocket、TCP、插件，再关闭 HTTP。具体启动顺序和错误路径应以当前代码与用户的启动方式为准。

### HTTP 业务请求

主模块常见链路是：

`web 页面/API 请求 → server/api 契约与路由 → internal/controller → internal/service → internal/logic → internal/dao → 数据库或外部服务`。

后台与普通 API 路由组先消耗来源 IP 令牌桶，后台接口在 `AdminAuth` 完成权限校验后再消耗管理员身份桶。请求还可能经过全局 hooks、中间件、应用专属鉴权和响应处理。并非每个请求都经过每一层：例如公开回调、静态资源或 WebSocket 有独立入口。定位缺陷时从实际 URL/协议入口和路由绑定开始，逐步确认经过的分支与数据，再判定应改的拥有层。

### 插件注册与生命周期

- `server/main.go` 导入 `hotgo/addons/modules`；其中每个插件文件通过匿名导入插件包，使其初始化注册能进入主进程。
- 插件入口实现 `internal/library/addons` 的 `Module` 接口，并以 `RegisterModule` 注册。
- 模块管理器依据安装状态筛选模块，启动时调用 `Start`、配置静态资源路径；HTTP 关闭阶段调用插件 `Stop`。
- 插件自己的路由、logic、queue 或 cron 通常还需要由其入口导入，并遵循实际插件安装状态与注册机制。不能把“包被编译”直接等同于“插件已安装并对外启用”。

## 架构分析与改动方法

1. **从现象定位入口。** 根据用户操作区分 HTTP 页面/API、后台任务、队列消费者、Cron、TCP、WebSocket 或插件生命周期；先找到该行为真实经过的路由、命令或注册点。
2. **沿调用链追踪。** 顺着实际输入、路由、控制器、Service、Logic、DAO/外部依赖和响应或副作用向下，必要时确认调用方、权限与注册机制。不要在错误结果的表层叠补丁。
3. **确定行为所有者。** 选择产生错误值/状态/响应的层作为改动点；共享契约或注册接口变动时一并检查它的实际使用者。区分主模块公共能力与插件私有业务。
4. **复用现有边界。** 优先沿用 `AGENTS.md`、相邻模块和项目 library 的既有做法，只做满足需求的完整改动，不为一个局部行为新建平行架构或顺手重构无关模块。
5. **按行为验证。** 选择能直接证明本次链路的最小测试、类型检查、构建或运行方式。数据库、账号或外部依赖不可用时说明验证边界，不用无关全量命令替代实际证据。
6. **系统介绍从需求出发。** 回答系统概览时按目录职责与运行链路解释，按需追到功能实现；避免把 README 宣传特性当成未经核实的运行事实，也避免一次性罗列无关文件。

## 项目文档地图

先从[指南目录](../../../docs/guide-zh-CN/README.md)按主题进入；指南用于解释功能和流程，代码行为以当前实现为准，代码规范以[根目录 `AGENTS.md`](../../../AGENTS.md)为准。

- **系统与运行**：[目录结构](../../../docs/guide-zh-CN/sys-catalog.md)、[环境搭建](../../../docs/guide-zh-CN/start-environment.md)、[安装](../../../docs/guide-zh-CN/start-installation.md)、[生产部署](../../../docs/guide-zh-CN/start-deploy.md)、[常见问题](../../../docs/guide-zh-CN/start-issue.md)。
- **请求与基础设施**：[权限](../../../docs/guide-zh-CN/sys-auth.md)、[中间件](../../../docs/guide-zh-CN/sys-middleware.md)、[Webhook](../../../docs/guide-zh-CN/sys-webhook.md)、[队列](../../../docs/guide-zh-CN/sys-queue.md)、[定时任务](../../../docs/guide-zh-CN/sys-cron.md)、[WebSocket 服务端](../../../docs/guide-zh-CN/sys-websocket-server.md)、[TCP 服务端](../../../docs/guide-zh-CN/sys-tcp-server.md)、[SaaS 多租户](../../../docs/guide-zh-CN/sys-tenant.md)、[访问限速](../../../docs/guide-zh-CN/sys-rate-limit.md)。
- **系统能力**：[支付](../../../docs/guide-zh-CN/sys-payment.md)、[功能扩展库](../../../docs/guide-zh-CN/sys-library.md)、[工具方法](../../../docs/guide-zh-CN/sys-utility.md)、[国际化](../../../docs/guide-zh-CN/sys-i18n.md)、[数据库](../../../docs/guide-zh-CN/sys-db.md)、[单元测试](../../../docs/guide-zh-CN/sys-test.md)。
- **扩展与生成**：[插件目录](../../../docs/guide-zh-CN/addon-introduce-catalog.md)、[插件流程](../../../docs/guide-zh-CN/addon-flow.md)、[插件辅助方法](../../../docs/guide-zh-CN/addon-helper.md)、[代码生成总览](../../../docs/guide-zh-CN/sys-code.md)、[CURD](../../../docs/guide-zh-CN/code-curd.md)、[关联表](../../../docs/guide-zh-CN/code-curd-join.md)、[树表](../../../docs/guide-zh-CN/code-tree.md)、[业务模板](../../../docs/guide-zh-CN/code-business.md)、[模板开发](../../../docs/guide-zh-CN/code-template-dev.md)、[生成问题](../../../docs/guide-zh-CN/code-help.md)。
- **前端**：[表单组件](../../../docs/guide-zh-CN/web-form.md)、[WebSocket 客户端](../../../docs/guide-zh-CN/sys-websocket-client.md)、[前端独立部署](../../../docs/guide-zh-CN/web-deploy.md)。

## 继续阅读

- 项目总览和能力索引：[根目录 `README.md`](../../../README.md)
- 权威开发规范：[根目录 `AGENTS.md`](../../../AGENTS.md)
- 命令入口：`server/main.go`、`server/internal/cmd/cmd.go`
- HTTP 路由与服务链路：`server/internal/cmd/http.go`、`server/internal/router/`
- 插件管理实现：`server/internal/library/addons/`、`server/addons/hgexample/`、`server/addons/modules/`
- 前端依赖和命令：`web/package.json`
- 专题技能：`hotgo-backend`、`hotgo-frontend`、`hotgo-addon-development`
