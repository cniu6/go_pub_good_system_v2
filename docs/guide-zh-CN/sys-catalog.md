## 目录结构

本页按当前仓库的实际目录说明 HotGo 服务端与管理前端。目录名称可能随版本调整；具体功能和入口以源码为准。开发规范统一以[根目录 `AGENTS.md`](../../AGENTS.md)为准。

### 服务端

```text
server/
├── addons/
│   ├── modules/                 # 插件显式导入入口
│   └── <插件名>/                # 插件包及按需的功能目录
├── api/
│   ├── admin/                   # 后台 API 契约
│   ├── api/                     # 通用 API 契约
│   ├── home/                    # 前台页面接口
│   ├── servmsg/                 # 服务消息接口
│   └── websocket/               # WebSocket 接口
├── config/
│   ├── addons/                  # 插件运行资源（模板、静态文件等）
│   ├── generate/                # CRUD、插件等生成模板
│   ├── hack/                    # GoFrame CLI 生成配置
│   ├── i18n/                    # 服务端多语言资源
│   ├── ip/                      # IP 归属地库文件
│   ├── public/                  # 服务端静态资源
│   ├── storage/                 # 本地运行数据与证书等
│   ├── template/                # 服务端页面模板
│   └── config.example.yaml      # 配置示例
├── internal/
│   ├── cmd/                     # HTTP、队列、定时任务等命令入口
│   ├── consts/                  # 常量与枚举
│   ├── controller/              # 请求入口控制器
│   ├── crons/                   # 主模块定时任务
│   ├── dao/                     # 数据访问层及生成文件
│   ├── global/                  # 全局初始化
│   ├── library/                 # HotGo 内部基础能力
│   ├── logic/                   # 主模块业务实现
│   ├── model/                   # entity、do、input 等模型
│   ├── packed/                  # 资源打包相关代码
│   ├── queues/                  # 主模块队列消费者
│   ├── router/                  # 主模块路由
│   ├── service/                 # 业务接口与注册点
│   └── websocket/               # WebSocket 实现
├── utility/                     # 通用工具包
├── main.go                      # 程序入口
├── Makefile                     # 常用开发与构建命令
└── go.mod
```

| 路径 | 职责与定位 |
| --- | --- |
| `server/main.go` | 加载数据库/Redis 驱动、插件模块与主逻辑，初始化全局状态并进入命令入口。 |
| `server/internal/cmd/` | 组织 HTTP、队列和定时任务命令及关闭流程。 |
| `server/api/` | 声明接口请求、响应和路由元数据；不同应用入口分目录维护。 |
| `server/internal/controller/` | 接收请求并调用 Service，保持薄控制器职责。 |
| `server/internal/service/`、`server/internal/logic/` | 分别维护业务接口/注册与业务实现。 |
| `server/internal/dao/`、`server/internal/model/` | 数据访问及数据结构；生成目录修改边界见 `AGENTS.md`。 |
| `server/config/generate/`、`server/config/hack/config.yaml` | 分别配置 HotGo 业务模板生成和 GoFrame CLI 生成。 |
| `server/config/addons/` | 默认插件模板与静态资源根目录；实际映射由 `system.addonsResourcePath` 等配置决定。 |
| `server/internal/library/`、`server/utility/` | 分别提供项目内部基础能力和通用工具；新增前先复用现有实现。 |
| `server/addons/modules/` | 通过匿名导入让插件包进入程序；模块管理器还会按安装状态决定是否启动。 |

### Web 管理前端

```text
web/src/
├── api/                         # HTTP API 封装；含 addons/、apply/ 等功能域
├── assets/                      # 图片、图标等资源
├── components/                  # 共享 Vue 组件
├── directives/                  # 指令
├── enums/                       # 枚举与前端常量
├── hooks/                       # 可复用 hooks
├── layout/                      # 页面布局
├── locale/                      # 多语言资源
├── plugins/                     # Vue 插件
├── router/                      # 路由及路由守卫
├── settings/                    # 前端设置
├── store/                       # Pinia 状态
├── styles/                      # 样式
├── utils/                       # 请求、日期、WebSocket 等工具
└── views/                       # 页面；含 addons/ 等功能域
```

前端依赖和实际可用脚本以 [`web/package.json`](../../web/package.json) 为准。当前源码目录使用 `layout/`、`locale/`、`styles/` 等名称；不要照搬旧版目录图中的 `layouts/`、`locales/`、`design/`、`logics/` 或 `windi.config.ts`。

### 插件加载与扩展

插件代码位于 `server/addons/<插件名>/`，由 `server/addons/modules/` 显式匿名导入；插件入口初始化时注册 `Module`，模块管理器只启动已安装插件。插件可按需提供 API、Controller、Service、Logic、路由、队列、定时任务、资源和前端页面，并非每个插件都需要复制主系统全部目录。流程详见[插件开发流程](addon-flow.md)、[插件目录说明](addon-introduce-catalog.md)和[插件辅助说明](addon-helper.md)。

### UniApp

当前仓库没有独立的 UniApp 客户端目录；本指南只描述仓库中实际存在的 `server/` 与 `web/`。如后续加入移动端工程，应按其实际目录和实现补充文档。