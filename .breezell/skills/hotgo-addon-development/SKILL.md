---
name: hotgo-addon-development
description: HotGo 主项目插件的新建、接入、安装、升级、卸载、路由注册和生命周期问题时使用；涉及插件 Go/Vue 实现时组合后端或前端技能。
---

# HotGo 插件开发

## 适用范围

指导 HotGo 插件模块的目录设计、注册、生命周期和主系统集成，覆盖 `server/addons/` 及按需的 `web/src/api/addons/`、`web/src/views/addons/`。独立目录 `资料/pub_good_system/` 不在范围内。插件内 Go 与 Vue 业务细节分别遵循 `hotgo-backend` 和 `hotgo-frontend`；本技能专注插件边界。

## 开始前

1. 从仓库根目录完整阅读 `AGENTS.md`，再阅读 `server/addons/hgexample/` 中与任务相关的入口、global、router、logic 和生成路由实现，以及 `server/addons/modules/` 和 `server/internal/library/addons/`。
2. 查看 `server/config/generate/default/addon/` 理解脚手架生成结构；模板只供参考，不直接改模板。已有插件实现可能按功能省略部分目录，先核实需要的能力再决定结构。
3. 从用户需要的插件行为追踪注册、安装状态、路由与依赖路径；确认它是本插件业务、主系统公共能力还是跨插件耦合，不把主系统所有目录复制进每个插件。

## 插件边界与目录

仓库示例表明插件有独立包前缀和模块入口，并沿用类似主系统的分层。按功能需要组织 `api/`、`controller/`、`service/`、`logic/`、`model/`、`router/`、`global/`；定时任务、队列、静态资源和前端页面是按需能力，不是假设每个插件都必备的文件清单。

- 插件入口实现 `server/internal/library/addons` 定义的 `Module` 合约；核对当前接口中的 `Start`、`Stop`、`Ctx`、`GetSkeleton`、安装/升级/卸载方法及 `Option`，不要另设平行生命周期。
- 插件在自己的包内通过初始化注册骨架/模块；由 `server/addons/modules/` 的匿名导入使插件包进入主程序。新增插件若遗漏该显式导入，单独存在的包不会因此自动被主程序发现。
- 插件自己的 `logic/`、`crons/`、`queues/` 可按示例用匿名导入触发各自注册；每条注册链都要确认入口确实被插件主包导入。
- 模块管理器在 `StartModules` 中按安装状态过滤后调用插件 `Start`，并设置已安装插件静态资源路径；HTTP 关闭流程调用 `StopModules`。是否执行插件路由、资源或后台任务，必须结合当前安装状态和真实调用路径验证。
- 路由使用现有 `addons.RouterPrefix()`、应用类型和插件骨架生成前缀；检查插件 admin/API/home/WebSocket 路由实际实现，不硬编码主机/插件前缀。
- 插件上下文和 skeleton 通过插件 `global` 入口提供；访问前确认初始化顺序已保证所需值存在。

## 集成与隔离规则

- 插件之间保持包级隔离：一个插件不直接 import 另一个插件的内部包。要复用主系统能力，调用主系统公开的 `server/internal/service/` 接口，并沿用项目已有输入模型/上下文模式。
- 插件的 API、Controller、Service、Logic、DAO 责任遵循根目录 `AGENTS.md` 的后端分层。需要共享数据库、租户、权限、字典、缓存或响应能力时，复用已存在的主系统机制，并从真实请求链确认上下文和权限被带入。
- 插件前端 API、页面和菜单/权限接入应查 `AGENTS.md`、同类页面及后端插件路由；只有确有用户操作入口时才添加 UI，不凭目录名臆造动态插件加载能力。
- 定时任务、队列消费者、WebSocket、静态资源分别检查注册触发点和关闭/停止语义；仅在需求需要时增加，不将可选集成当作默认依赖。
- 插件安装、升级和卸载可能触及数据库/配置状态。先按产品代码现有安装服务追踪副作用和回滚点，避免把开发时包注册等同于已安装启用。

## 完成与验证

1. 确认插件包由 `addons/modules/` 导入，`RegisterModule` 使用的名称与 skeleton 一致，目标环境的安装状态允许执行该插件。
2. 对照实际请求验证预期应用路由、插件前缀、中间件/权限和响应；插件若提供静态资源，另核对映射目标和资源存在性。
3. 对启停、定时任务和队列等生命周期行为，优先运行项目已有聚焦检查或能覆盖该行为的测试；没有安全可运行的环境时标明运行时验证缺口。
4. 插件业务涉及后端/前端时，按改动边界组合 `hotgo-backend` / `hotgo-frontend` 的验证方式；不以插件目录存在或编译通过作为安装、权限与运行时行为均正确的证明。
5. 最后检查插件间没有新增反向包依赖，主系统以外的文件未被顺手修改。

## 配套指南

- **插件边界与生命周期**：[插件目录](../../../docs/guide-zh-CN/addon-introduce-catalog.md)、[开发流程](../../../docs/guide-zh-CN/addon-flow.md)、[辅助方法与路由](../../../docs/guide-zh-CN/addon-helper.md)。
- **插件生成及业务实现**：[代码生成配置](../../../docs/guide-zh-CN/code-config.md)、[CURD 生成](../../../docs/guide-zh-CN/code-curd.md)、[树表生成](../../../docs/guide-zh-CN/code-tree.md)、[代码模板开发](../../../docs/guide-zh-CN/code-template-dev.md)。
- 插件的 Go 分层与 Vue 页面分别组合 `hotgo-backend` / `hotgo-frontend`，规范仍以根目录 `AGENTS.md` 和当前插件样例为准。

## 常用定位入口

- 插件目录、主模块隔离与完整样例：根目录 `AGENTS.md`
- 示例插件：`server/addons/hgexample/`
- 主程序插件匿名导入：`server/addons/modules/`、`server/main.go`
- 模块接口、安装过滤、启停和静态资源：`server/internal/library/addons/`
- 插件生成模板：`server/config/generate/default/addon/`
- 安装/卸载服务实现：`server/internal/library/addons/install.go`
- 插件路由：`server/addons/hgexample/router/`
