# HotGo Breezell 技能与项目指南完善计划

- 日期：2026-11-27
- 状态：已完成
- 依据：`docs/designs/2026-11-27-hotgo-breezell-skills-design.md` 与用户明确提出的技能深化和 docs 更新要求
- 边界：细化四项 `.breezell/skills/`，并对 `docs/guide-zh-CN/` 做有源码证据的定点校准；不改产品代码、根目录 `AGENTS.md`、依赖、数据库结构或部署配置。

## 目标

四项技能能按架构、后端、前端、插件任务独立加载，并把开发者带到对应指南和真实代码入口。项目指南应反映当前仓库目录、分层、插件行为、已有系统能力和代码生成边界；根目录 `AGENTS.md` 仍是唯一开发规范权威来源。

## 技能范围

- `.breezell/skills/hotgo-architecture/SKILL.md`：系统结构、运行链路、跨层定位和完整指南地图。
- `.breezell/skills/hotgo-backend/SKILL.md`：Go 后端分层、注册、业务能力与指南入口。
- `.breezell/skills/hotgo-frontend/SKILL.md`：Vue 页面、API、状态/权限/字典与指南入口。
- `.breezell/skills/hotgo-addon-development/SKILL.md`：插件导入、安装、路由、生命周期及前后端协作。

技能只覆盖 HotGo 主项目；独立目录 `资料/pub_good_system/` 不纳入 HotGo 架构和开发约定。

## 指南定点校准

- `sys-catalog.md`、`sys-exploit.md`：按当前目录树更新系统结构；把开发规范收束到 `AGENTS.md`，删除冲突的 Controller/Logic/init 建议。
- `addon-introduce-catalog.md`、`addon-flow.md`、`addon-helper.md`：核准显式导入、安装状态、生命周期回调、模板/静态资源路径、WebSocket 路由和 Skeleton 字段。
- `sys-library.md`、`sys-payment.md`：补齐地理定位及通知链路；根据支付接口明确单笔转账的当前能力边界。
- `code-business.md`、`sys-code.md`、`code-template-dev.md`：区分 CRUD 模板和 `gf gen ctrl/service/dao`，把树表导向已有专篇，修复截图链接。
- `README.md`（指南目录索引）：补齐代码生成总览和准确的业务生成说明入口。

只修经当前源码核实的过时描述与缺口，不重写无关指南；保留 `start-deploy.md` 中用户已有改动。

## 执行步骤

1. 已完成：建立四项职责清晰的 HotGo 技能，并补入按任务划分的指南导航。
2. 已完成：校准系统目录、规范入口、插件路径与生命周期、定位/通知/支付能力边界、代码生成指南和指南索引。
3. 已完成：全量检查 40 篇指南与 4 项技能，共 239 个 Markdown 链接及 36 个图片引用，未发现无效目标；四项技能 frontmatter 的名称与目录一致。
4. 已完成：编辑诊断无新增问题；未编辑 `start-deploy.md`、产品代码或 `AGENTS.md`，未暂存或提交。

## 验收标准

1. 四项技能元数据与目录相符，职责清晰，文档链接全部可达，并以 `AGENTS.md` 为规范入口。
2. 更新后的目录、分层、插件生命周期及资源路径和当前代码一致；能力尚未实现时不得写成已实现。
3. 通知、地理定位、支付和代码生成指南基于已查实现；不存在失效图片引用。
4. 工作区其他已有修改保持不变；不修改产品源码、`AGENTS.md`、依赖、数据库或部署配置；不提交或暂存。
5. 编辑诊断无新问题，所有已改本地 Markdown 链接和图片路径通过检查。

## 验证方法

- 检查四项技能的 frontmatter、目录名、专题边界及相对指南链接。
- 审计 `docs/guide-zh-CN/` 的 Markdown 与图片引用；抽查关键指南描述对应源码。
- 以编辑诊断和内容/路径检查验收；不运行与文档修改无关的 Go/Vue 构建、测试或依赖安装。