## 生成模板与 CLI 开发

HotGo 同时提供后台业务 CRUD 模板和 GoFrame CLI 生成命令。两者的入口、输入和产物不同；业务生成配置见[代码生成总览](sys-code.md)，CLI 能力边界见[业务代码生成说明](code-business.md)。

### 后台业务模板

- CRUD 主模块/插件模板默认位于 `server/config/generate/default/curd/`，插件脚手架模板位于 `server/config/generate/default/addon/`。
- 模板分组、输入/输出路径及前端目标路径由 `hggen` 配置决定；修改前检查 `server/config/config.yaml` 中实际生效的 `hggen.application` 配置和相邻模板。
- `server/internal/library/hggen/views/` 中的 `curd_generate_*.go` 是生成器实现代码，不是可直接修改的业务模板目录；可配置模板位于 `server/config/generate/`。
- 生成涉及主模块、插件、菜单权限或已有文件覆盖时，先在后台预览生成内容并检查目标路径/覆盖选项，避免覆盖用户业务实现。

### GoFrame CLI 命令

HotGo 的 CLI 集成实现位于 `server/internal/library/hggen/internal/cmd/`，DAO/Service 默认值和配置读取位于 `server/internal/library/hggen/`。项目配置通过 `server/config/hack/config.yaml` 的 `gfcli.gen.dao` 与 `gfcli.gen.service` 管理。

- `gf gen dao`：按数据库配置生成 DAO、DO 和 Entity。
- `gf gen ctrl`：根据 API 定义生成 Controller/SDK 辅助代码。
- `gf gen service`：从 Logic 包生成 Service 接口文件。

关于各命令的输入、输出及其不能替代的业务工作，见[业务代码生成说明](code-business.md)。定制或升级集成代码时，先比对当前 HotGo 版本与目标 GoFrame 版本，再检查依赖和生成结果；不要无差别覆盖 `internal/library/hggen/internal/`。

### 数据库驱动

代码生成数据库驱动由 `server/internal/library/hggen/internal/cmd/cmd_gen_dao.go` 的显式导入控制。当前启用的驱动以该文件和 `server/go.mod` 为准；变更时一并核对依赖、连接配置和生成结果。