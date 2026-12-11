---
name: hotgo-frontend
description: HotGo 管理前端 Vue 3/TypeScript 页面、API、状态、权限、字典和组件变更时使用。
---

# HotGo 前端开发

## 适用范围

只指导 HotGo 主项目 `web/` 及其和 `server/` 的接口协作。独立目录 `资料/pub_good_system/` 不纳入本技能。插件前端接入由 `hotgo-addon-development` 统筹；涉及页面或接口实现时同时遵循本技能。

## 开始前

1. 从仓库根目录完整阅读 `AGENTS.md`，再查看 `web/package.json`、目标页面、该页面调用的 API、相邻同类页面和复用组件。规范冲突时以项目规范和当前实现为准。
2. 先沿用户操作追踪页面状态、API 请求、路由/权限和后端响应；确认问题属于页面、共享组件、API 封装还是后端契约，不只在视觉或调用表层打补丁。
3. 明确共享组件、类型、菜单权限或接口改动触及的实际使用方，再选择最小完整改动和对应验证。

## 项目技术与结构

- 项目技术基线是 Vue 3、TypeScript、Vite、Naive UI 和 Pinia；以 `web/package.json` 的当前依赖和脚本为准。
- API 封装通常在 `web/src/api/<module>/`；业务页面位于 `web/src/views/` 对应模块，常见列表/编辑状态、搜索 schema 和表格 columns 组织方式可参考同类页面的 `model.ts`。
- 优先复用 `web/src/components/`、`web/src/hooks/`、`web/src/store/` 和 `web/src/utils/`。具体组件、字段、交互和页面组织以当前相邻实现为依据，不把路径示例当作新增所有功能的强制模板。
- 后端 API 契约位于 `server/api/`；跨前后端变更需核对真实路由、方法、请求参数、响应包装和认证要求。

## 实施约定

- 通过项目封装 `@/utils/http/axios` 发起 API 请求；不要在业务页面绕过封装直接构建一套请求/拦截器。
- 权限判断复用项目权限 Hook/Store，并与后端菜单、路由权限标识一致；不要仅隐藏按钮来代替后端鉴权。
- 字典选项和展示使用后端字典及项目 Store；不要把可配置状态值散落硬编码在页面、列定义或选项中。
- 沿用项目 Naive UI 组件、共享表单/表格、日期及文件/图片工具。不要引入并行 UI 框架、自制已有组件的替代品，或复制共享组件逻辑。
- 新增或调整页面时，按目标页面的真实交互确定 API、状态、表单校验、加载/空态、错误反馈和权限行为；不为了套用 CRUD 模板加入无需求字段或接口。
- 变更共享 API、响应类型、组件 props、权限标识或字典名时，搜索并检查真实调用方、生成类型和相关测试/页面。
- 按 `AGENTS.md` 遵循样式、组件和代码格式限制；如现有规则与某个旧实现冲突，先确认当前权威规范，不照搬已废弃样式。

## 完成与验证

1. 用目标操作核对页面状态、发出的接口参数、错误/成功处理以及权限/字典呈现，确认修复位于问题所有层。
2. 从 `web/package.json` 选择和改动相称的项目检查；检查脚本是否带自动修复，避免宽泛 lint 命令修改无关文件。
3. 类型、共享契约或构建入口变更时，优先使用项目已有类型检查/构建；纯局部逻辑则先检查相关文件和对应测试。
4. 记录实际运行结果。登录态、后端服务、数据库或外部依赖缺失时，指出哪部分未能运行验证，不把源码审阅说成界面实测。

## 配套指南

按页面行为选读指南；涉及产品代码时先以根目录 `AGENTS.md` 与当前页面实现确认约定。

- **页面与 API**：[前端表单组件](../../../docs/guide-zh-CN/web-form.md)、[权限控制](../../../docs/guide-zh-CN/sys-auth.md)、[国际化](../../../docs/guide-zh-CN/sys-i18n.md)、[WebSocket 客户端](../../../docs/guide-zh-CN/sys-websocket-client.md)。
- **生成页面与联调**：[代码生成总览](../../../docs/guide-zh-CN/sys-code.md)、[CURD](../../../docs/guide-zh-CN/code-curd.md)、[关联表](../../../docs/guide-zh-CN/code-curd-join.md)、[树表](../../../docs/guide-zh-CN/code-tree.md)、[前端独立部署](../../../docs/guide-zh-CN/web-deploy.md)。
- **跨层问题**：[目录结构](../../../docs/guide-zh-CN/sys-catalog.md)、[中间件](../../../docs/guide-zh-CN/sys-middleware.md)、[常见问题](../../../docs/guide-zh-CN/start-issue.md)；接口契约以 `server/api/` 和后端实际路由为准。

## 常用定位入口

- 项目统一规范、前后端 CRUD 示例与 UI 限制：根目录 `AGENTS.md`
- 前端依赖与命令：`web/package.json`
- 页面入口：`web/src/views/`
- API：`web/src/api/`
- 路由：`web/src/router/`
- Pinia 状态：`web/src/store/`
- 共享组件、hooks 与工具：`web/src/components/`、`web/src/hooks/`、`web/src/utils/`
- 项目页面参考：`web/src/views/curdDemo/` 和 `AGENTS.md` 中列出的同类实现
