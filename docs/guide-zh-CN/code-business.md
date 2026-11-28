## 业务代码生成与 CLI 命令

HotGo 中有两条不同的生成路径，不要把“根据 API 自动生成整套业务逻辑”当作当前 `gf gen` 命令的能力：后台 CRUD 模板生成和 GoFrame CLI 生成各自有不同输入、输出与用途。

### 后台 CRUD 模板生成

开发工具中的代码生成读取数据库表及生成配置，按 `hggen.application.crud.templates` 选择模板，可以生成 API、Controller、Input、Logic、路由、SQL 和 Web 页面等业务文件。模板与配置入口见[代码生成总览](sys-code.md)和[生成配置](code-config.md)：

- 主模块与插件 CRUD 模板：`server/config/generate/default/curd/`。
- 插件脚手架模板：`server/config/generate/default/addon/`。
- HotGo 生成实现：`server/internal/library/hggen/`。

此路径以数据库表和后台生成配置为输入，不是从已有 API 文件直接推导全部业务代码。

### `gf gen ctrl`

HotGo 集成的 `gen ctrl` 命令解析已有 `api/` 定义，生成 API 接口辅助文件和尚未实现的 Controller 框架；配置 SDK 输出目录时还可生成 SDK。它不会根据接口定义自动生成业务 Logic、数据库操作或完整 Service 实现。具体参数以 `server/internal/library/hggen/internal/cmd/genctrl/` 为准。

### `gf gen service`

`gen service` 从源目录的 Go 包解析结构体与关联函数，生成对应 Service 接口文件。HotGo 默认从 `internal/logic` 读取并写入 `internal/service`；配置位于 `server/config/hack/config.yaml` 的 `gfcli.gen.service`。项目 Makefile 提供主模块快捷目标：

```powershell
cd server
make service
```

插件可按其包路径指定输入和输出，例如：

```powershell
gf gen service -s=addons/hgexample/logic -d=addons/hgexample/service
```

该命令生成的是 Service 接口/注册代码，不会替代业务 Logic 的编写；运行前应在目标环境确认 `gf` CLI 与相应配置。

### `gf gen dao`

`gen dao` 按 `server/config/hack/config.yaml` 中的 DAO 配置生成 DAO、DO 和 Entity 等文件。不要直接修改这些生成产物；字段或表结构变化应通过对应表定义和生成流程处理。主模块 Makefile 提供 `make dao`。

### 能力选择

| 需求 | 使用入口 |
| --- | --- |
| 从数据库表快速搭建含前后端的 CRUD | 后台代码生成及 `server/config/generate/` 模板，见 `sys-code.md`。 |
| 从 API 声明生成 Controller/SDK 辅助代码 | `gf gen ctrl`。 |
| 从 Logic 包生成 Service 接口文件 | `gf gen service`。 |
| 从数据库配置生成 DAO/DO/Entity | `gf gen dao`。 |

实现入口可从 `server/internal/library/hggen/` 与 `server/config/generate/` 继续追踪；功能状态以当前代码和项目配置为准。