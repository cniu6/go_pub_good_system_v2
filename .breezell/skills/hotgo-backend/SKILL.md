---
name: hotgo-backend
description: HotGo 主项目 GoFrame 后端新增、修改或排查任务使用；涵盖 API 契约、分层业务、数据访问、权限、事务、队列和定时任务。
---

# HotGo 后端开发

## 适用范围

只指导仓库主项目 `server/` 内的 Go 后端。独立目录 `资料/pub_good_system/` 不属于 HotGo 后端。插件目录的组织、注册和生命周期以 `hotgo-addon-development` 为主；插件中的 Go 业务仍遵循本技能的后端分层约定。

## 开始前

1. 从仓库根目录完整阅读 `AGENTS.md`；它是后端目录约定、分层、生成文件边界、验证与错误处理方式的权威来源。本技能是导航，不取代或重写该规范。
2. 阅读目标功能的 API 契约、controller、service、logic、input/DAO 和相邻测试或最近邻实现。按任务追踪实际调用链，不以文件名或 README 推断行为。
3. 确认行为由哪一层拥有、变更触及哪些注册点和调用方、怎样以最小范围验证。若用户报告的缺陷在代码路径上无法解释，先复现或收集能区分机制的证据，不臆造修补。

## 项目分层与职责

主模块常见调用链：

`server/api/` 契约 → `server/internal/controller/` 参数转发 → `server/internal/service/` 接口和注册 → `server/internal/logic/` 业务实现 → `server/internal/dao/` 数据访问。

- API 描述请求/响应和 GoFrame 路由元数据；变更契约时检查路由绑定及前端/其他调用方。
- Controller 保持薄层，仅转发请求、组装响应，不把业务规则或 DAO 查询移入控制器。
- Service 定义跨层业务接口和项目的注册入口；接口及文件布局按 `AGENTS.md` 与邻近服务实现，不另造注册方式。
- Logic 拥有业务规则和协调；复用项目的校验、上下文、权限/数据范围、事务和库封装，不承担 HTTP 响应细节。
- DAO 及 model 承担数据访问和结构定义；字段、软删除、租户和数据权限规则以目标表实现与 `AGENTS.md` 为准。

路由可能由 `server/internal/router/`、`server/internal/router/genrouter/` 与 `init()` 注册共同组成。新增服务实现也可能由 `server/internal/logic/logic.go` 的匿名导入触发。修改时先检查真实注册路径，不只增加文件却遗漏加载入口。

## 实施约定

- 先搜索同类接口、业务方法、输入结构、DAO 和测试；在最近邻实现已满足需求时沿用它，不为单个功能增加平行抽象或重复工具。
- 使用仓库现有请求过滤/校验方式，明确区分用户输入验证、业务不变量和持久化约束；不要在 Controller 与 Logic 重复做同一校验。
- 读取或写入敏感业务数据时，核实调用者身份、角色权限、数据范围、租户边界和插件上下文是否进入查询与写入路径；接口可达不等于数据访问已授权。
- 多步写入只有在业务要求原子性时使用既有事务模式；检查事务闭包中返回的错误及提交后的缓存、权限刷新等副作用。
- 复用项目错误、日志、缓存、字典、消息队列、定时任务、文件存储等机制；遵循 `AGENTS.md` 的错误包装和日志规则，避免重复记录同一错误或记录敏感数据。
- 缓存业务访问统一使用 `cache.Instance()`；Redis PING/SCAN、限速 Lua、Pub/Sub 等直接 Redis 调用只允许留在 `internal/library/cache` 或 `internal/library/hgrds` 基础设施中。Redis 才提供跨实例限速、Pub/Sub 和分布式锁，SQL/file/memory 只能在单实例边界使用。
- `entity/`、`do/`、`internal/dao/internal/` 等生成目录不得直接手改。需要变更生成内容时，找到对应模型/表定义和 CLI 生成流程，按项目规则更新。
- 跨层改动时一次检查契约、注册、调用方、权限和测试；只改完成需求所需范围，不顺带整理无关模块。

## 完成与验证

1. 对照目标行为复查整个请求/任务链，确认改动落在产生行为的拥有层，错误路径和权限边界没有遗漏。
2. 选择能证明本次变更的最小 Go 测试或项目已有检查；优先运行相关包/测试，而不是默认启动依赖数据库或外部服务的全量流程。
3. 依赖未配置、服务不可用或缺少真实运行环境时，记录检查实际运行到的边界和未覆盖的行为；不把静态阅读说成运行时验证。
4. 只修本次变更引入的问题；对既有失败或检查阻塞如实说明，不改变测试、生成文件或基础配置来制造通过结果。

## 配套指南

按任务挑选指南，不需要把整套文档当作开发规范；具体代码规则仍以根目录 `AGENTS.md` 为准。

- **API、模型与代码生成**：[代码生成总览](../../../docs/guide-zh-CN/sys-code.md)、[生成前提](../../../docs/guide-zh-CN/code-start.md)、[生成配置](../../../docs/guide-zh-CN/code-config.md)、[CURD](../../../docs/guide-zh-CN/code-curd.md)、[关联表](../../../docs/guide-zh-CN/code-curd-join.md)、[树表](../../../docs/guide-zh-CN/code-tree.md)、[业务模板与 CLI 命令](../../../docs/guide-zh-CN/code-business.md)、[模板开发](../../../docs/guide-zh-CN/code-template-dev.md)、[常见问题](../../../docs/guide-zh-CN/code-help.md)。
- **后端基础能力**：[数据库](../../../docs/guide-zh-CN/sys-db.md)、[权限](../../../docs/guide-zh-CN/sys-auth.md)、[中间件](../../../docs/guide-zh-CN/sys-middleware.md)、[多租户](../../../docs/guide-zh-CN/sys-tenant.md)、[缓存/字典/通知/地理定位](../../../docs/guide-zh-CN/sys-library.md)、[支付](../../../docs/guide-zh-CN/sys-payment.md)、[队列](../../../docs/guide-zh-CN/sys-queue.md)、[定时任务](../../../docs/guide-zh-CN/sys-cron.md)、[Webhook](../../../docs/guide-zh-CN/sys-webhook.md)、[WebSocket 服务端](../../../docs/guide-zh-CN/sys-websocket-server.md)、[TCP 服务端](../../../docs/guide-zh-CN/sys-tcp-server.md)、[工具方法](../../../docs/guide-zh-CN/sys-utility.md)。
- **质量与运维**：[单元测试](../../../docs/guide-zh-CN/sys-test.md)、[国际化](../../../docs/guide-zh-CN/sys-i18n.md)、[环境搭建](../../../docs/guide-zh-CN/start-environment.md)、[部署](../../../docs/guide-zh-CN/start-deploy.md)。

## 常用定位入口

- 项目规则与 CRUD/插件约定：根目录 `AGENTS.md`
- 服务进程与命令入口：`server/main.go`、`server/internal/cmd/`
- HTTP 路由：`server/internal/router/`、`server/internal/router/genrouter/`
- 业务接口与注册：`server/internal/service/`
- 主模块业务实现：`server/internal/logic/`
- 插件业务实现：`server/addons/<插件名>/logic/`
- 现有完整模块样例：从 `AGENTS.md` 的参考实现表选择与需求最接近的模块
