## 模块开发流程

目录

- 创建新插件
- 开发
- 调用主模块服务接口
- 访问路径
- 数据迁移



### 创建新插件

1、HotGo 后台进入 开发工具->插件管理->找到创建新插件，根据引导进行创建即可。

```shell
创建成功后默认情况下会在以下目录中生成插件文件，假设新生成的插件名为：hgexample

1. /server/addons/hgexample/                   # 插件模块目录
2. /server/addons/modules/hgexample.go         # 隐式注册插件文件
3. /server/config/addons/hgexample           # 静态资源和页面模板目录，属于扩展功能选项，勾选对应选项后才会生成
4. /web/src/api/addons/hgexample               # webApi目录
5. /web/src/views/addons/hgexample             # web页面目录

# 默认情况下没有为web页面生成菜单权限，因为在实际场景中插件不一定需要用到web页面，所以如有需要请手动到后台 权限管理 -> 菜单权限->自行添加菜单和配置权限
```


2、创建插件完毕重启服务端后，插件管理中会出现你新创建的插件信息。操作栏有几个按钮，在此进行说明
- 安装：插件管理调用 `server/internal/library/addons/install.go` 的安装流程，在写入安装记录的事务中执行 `server/addons/hgexample/main.go` 的 `Install(ctx)`。示例回调默认为空；菜单、配置或数据初始化等操作需由插件明确实现，安装记录成功也不代表自动生成菜单。
```go
// Install 安装模块
func (m *module) Install(ctx context.Context) (err error) {
	// ...
	return
}
```

- 更新：仅已安装插件可更新。系统在事务中更新插件版本记录并调用 `server/addons/hgexample/main.go` 的 `Upgrade(ctx)`；数据库变更等升级逻辑需在回调中实现。
```go
// Upgrade 更新模块
func (m *module) Upgrade(ctx context.Context) (err error) {
	// ...
	return
}
```

- 卸载：仅已安装插件可卸载。系统在事务中将安装状态改为未安装并调用 `server/addons/hgexample/main.go` 的 `UnInstall(ctx)`；系统不会自动删除插件数据表或清理业务数据，是否保留/清理由回调逻辑明确决定。
```go
// UnInstall 卸载模块
func (m *module) UnInstall(ctx context.Context) (err error) {
	// ...
	return
}
```



### 开发

完全可以根据HotGo正常的开发流程去开发对应的API、控制器、业务逻辑、插件内的应用

### 调用主模块服务接口

这里推荐的方式是在插件input层新建一个结构，继承主模块中的input结构。这样做的目的是为了服务与服务之间的输入/输出关系解耦，便于参数扩展和避免插件模块下使用`gf gen service`时出现`import cycle not allowed`。

一个简单的例子：
> 假设hgexample插件模块要通过主模块的服务接口更新插件配置

插件模块input：\server\addons\hgexample\model\input\sysin\config.go
```go
package sysin

import (
	"hotgo/internal/model/input/sysin"
)

// UpdateConfigInp 更新指定配置
type UpdateConfigInp struct {
	sysin.UpdateAddonsConfigInp
}

```

插件模块业务逻辑：\server\addons\hgexample\logic\sys\config.go
```go
package sys

import (
	"context"
	"hotgo/addons/hgexample/global"
	"hotgo/addons/hgexample/model/input/sysin"
	"hotgo/addons/hgexample/service"
	isc "hotgo/internal/service"
)

type sSysConfig struct{}

func NewSysConfig() *sSysConfig {
	return &sSysConfig{}
}

func init() {
	service.RegisterSysConfig(NewSysConfig())
}

// UpdateConfigByGroup 更新指定分组的配置
func (s *sSysConfig) UpdateConfigByGroup(ctx context.Context, in sysin.UpdateConfigInp) error {
	in.UpdateAddonsConfigInp.AddonName = global.GetSkeleton().Name
	return isc.SysAddonsConfig().UpdateConfigByGroup(ctx, in.UpdateAddonsConfigInp)
}

```

主模块input：\server\internal\model\input\sysin\addons_config.go
```go
package sysin

import (
	"github.com/gogf/gf/v2/frame/g"
)

// UpdateAddonsConfigInp 更新指定插件的配置
type UpdateAddonsConfigInp struct {
	AddonName string `json:"addonName"`
	Group     string `json:"group"`
	List      g.Map  `json:"list"`
}

```

主模块业务逻辑：\server\internal\logic\sys\addons_config.go
```go
package sys

import (
	"context"
	"hotgo/internal/model/input/sysin"
	"hotgo/internal/service"
)

type sSysAddonsConfig struct{}

func NewSysAddonsConfig() *sSysAddonsConfig {
	return &sSysAddonsConfig{}
}

func init() {
	service.RegisterSysAddonsConfig(NewSysAddonsConfig())
}

// UpdateConfigByGroup 更新指定分组的配置
func (s *sSysAddonsConfig) UpdateConfigByGroup(ctx context.Context, in sysin.UpdateAddonsConfigInp) error {
	// ...
	return nil
}

```




### 访问路径

路径示例按默认应用前缀列示；实际前缀由 `router.<应用>.prefix` 与插件路由中的 `addons.RouterPrefix(ctx, app, name)` 决定，访问路径应以运行配置和路由绑定为准。

#### 后台插件访问路径

```
// IP+端口或域名/admin/插件名称/API路径
如：127.0.0.1:8000/admin/hgexample/index/test
```

- 对应控制器路径：`server/addons/hgexample/controller/admin/sys/index.go`

#### 前端API插件访问路径

```
// IP+端口或域名/api/插件名称/API路径
如：127.0.0.1:8000/api/hgexample/index/test
```

- 对应控制器路径：`server/addons/hgexample/controller/api/index.go`

#### 前台页面插件访问路径

```
// IP+端口或域名/home/插件名称/API路径
如：127.0.0.1:8000/home/hgexample/index/test
```

- 对应控制器路径：`server/addons/hgexample/controller/home/index.go`
- 默认模板路径：`server/config/addons/hgexample/template`（由插件资源路径配置决定）

#### 静态资源插件访问路径

```
// IP+端口或域名/home/插件名称/API路径
如：127.0.0.1:8000/addons/hgexample/default
```

- 默认静态资源路径：`server/config/addons/hgexample/public/`；映射前缀默认为 `/addons/hgexample`，实际资源根目录由 `system.addonsResourcePath` 决定。


#### WebSocket 插件接入

WebSocket 建连前缀由 `router.websocket.prefix` 配置和插件名共同决定。插件路由入口见 `server/addons/hgexample/router/websocket.go`；连接消息处理函数位于 `server/addons/hgexample/controller/websocket/`，并通过 `ws.RegisterMsg` 注册事件。它不是普通的 `/socket/<插件名>/<controller>` HTTP Controller 路径。

### 数据迁移

- 可在 `server/addons/hgexample/main.go` 的 `Install(ctx)` 中实现插件首次安装所需的数据初始化；升级迁移应放在 `Upgrade(ctx)`。两个回调由插件管理流程调用，具体事务和数据保留要求以 `server/internal/library/addons/install.go` 为准。
