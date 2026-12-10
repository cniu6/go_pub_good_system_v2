# HotGo-V2

<div align="center">
	<img width="140px" src="https://gmycos.facms.cn/hotgo/logo.sig.png">
    <p>
        <h1>HotGo V2</h1>
    </p>
    <p align="center">
        <a href="https://goframe.org/pages/viewpage.action?pageId=1114119" target="_blank">
	        <img src="https://img.shields.io/badge/goframe-2.10.3-green" alt="goframe">
	    </a>
	    <a href="https://v3.vuejs.org/" target="_blank">
	        <img src="https://img.shields.io/badge/vue.js-vue3.5-green" alt="vue">
	    </a>
	    <a href="https://www.naiveui.com" target="_blank">
	        <img src="https://img.shields.io/badge/naiveui-%3E2.45.3-blue" alt="naiveui">
	    </a>
		<a href="https://www.tslang.cn/" target="_blank">
	        <img src="https://img.shields.io/badge/typescript-%3E4.0.0-blue" alt="typescript">
	    </a>
		<a href="https://vitejs.dev/" target="_blank">
		    <img src="https://img.shields.io/badge/vite-%3E6.4.4-yellow" alt="vite">
		</a>
		<a href="https://github.com/bufanyun/hotgo/blob/v2.0/LICENSE" target="_blank">
		    <img src="https://img.shields.io/badge/license-MIT-success" alt="license">
		</a>
	</p>
</div>

## 平台简介

- 基于 GoFrame2 + Vue3 + NaiveUI + uniapp 的企业级全栈框架，为二次开发而生。
- 前端采用 Naive-Ui-Admin、Vue、Naive UI、uniapp。
- 企业级 AI 赋能基础开发平台，内置 AI 开发规范，适配主流 AI 开发工具，实现人机协同开发，大幅提升开发效率。

## 演示地址

- [https://hotgo.facms.cn/admin](https://hotgo.facms.cn/admin)
  > 账号：admin 密码：123456

### 使用文档

[安装文档](docs/guide-zh-CN/start-installation.md) · [本地文档](docs/guide-zh-CN/README.md) · [验收复现](docs/guide-zh-CN/start-acceptance.md) · [更新历史](docs/guide-zh-CN/start-update-log.md) · [常见问题](docs/guide-zh-CN/start-issue.md)

### 缓存驱动（自动适配，优先 Redis）

登录会话、接口限速、分布式锁、验证码、分片上传进度都依赖缓存。驱动默认 `auto`：**仅开发模式（非 product、非集群）**在 Redis 连不上时降级为进程内内存缓存；**生产模式或集群部署下不会降级，Redis 不可用会直接拒绝启动**，避免不同实例看到不同的会话/限速状态。迁移/工具命令不需要业务数据库。注意：**完整应用仍需按安装文档配置业务数据库**，缓存降级不等于整个应用无需数据库或无需初始化。生产环境推荐显式配置 `redis`。

| 驱动 | 配置 | 适用场景 | 说明 |
|------|------|----------|------|
| **auto（默认）** | `cache.adapter: auto` | 开发、单机调试 | 优先 Redis；仅开发模式连不上时降级为进程内内存缓存。生产模式/集群不降级，Redis 不可用会直接拒绝启动 |
| **Redis（生产首选）** | `cache.adapter: redis` | 生产环境、多实例 | 连不上直接拒绝启动。限速令牌桶、会话撤销依赖它才能跨实例共享 |
| SQL 缓存 | `cache.adapter: sql` | 无 Redis 时的单机过渡方案 | 复用业务库（MySQL/PostgreSQL），**启动时自动建 `hg_sys_cache` 表**；性能远低于 Redis，不能提供集群限速、Pub/Sub 或分布式锁 |
| 文件缓存 | `cache.adapter: file` | 本机单进程调试 | 单进程内使用临时文件原子替换，但不提供跨进程锁；磁盘 I/O 性能低，**不要用于生产或多实例** |
| 内存缓存 | `cache.adapter: memory` | 单元测试 | 进程重启即丢失，多实例互不可见 |

从开发到生产的迁移路径：开发用默认 `auto` 即可 → 上线前显式配置 `redis`（代码和表结构不变；Redis 是生产推荐驱动）→ 实在没有 Redis 再临时用 `sql`。开启集群部署（`system.isCluster: true`）时，配置 `sql`、`file`、`memory` 会**直接拒绝启动**，因为只有 Redis 能提供跨实例限速、Pub/Sub 和分布式锁。老配置中的 `adapter: "pgsql"` 仍然兼容，等价于 `sql`。

切换驱动时如需保留在线用户，可用内置**离线迁移工具**（先停服、备份源数据，在维护窗口执行；不是在线热迁移）。dry-run 全程只读，不建表、不建目录、不删除任何数据；正式迁移默认不覆盖、不删除源。**任何目标同名键冲突、损坏文件或无法反推 key 的旧格式都会直接失败并禁止切换驱动**：

```shell
cd server
go run main.go tools -m=cache -a1=file -a2=redis -a3=dry   # 只读预览，不写目标、不删源

go run main.go tools -m=cache -a1=file -a2=redis           # 正式复制：冲突即失败，不覆盖、不删源

go run main.go tools -m=cache -a1=file -a2=redis -a3=overwrite -a4=delete-source
# 显式覆盖目标冲突；全部键写后校验成功才删除源
```

迁移按**绝对到期时间**保留 TTL；撤销墓碑（`token_revoked`）、用户/全局世代等永久键（TTL 为 0 或超长寿命）会原样保留，避免被踢账号复活。写后逐键校验值与到期时间，任何失败会回滚已写入的目标键且绝不删除源。Redis 使用 `SCAN`，不会用 `KEYS *` 阻塞实例。`memory` 是当前进程私有数据，不能通过离线命令迁移；从 `auto` 的内存降级切到 Redis 时，用户重新登录、未完成分片重传即可。

旧版 file 文件名是 key 的 SHA-256，文件内容没有原始 key，无法逆向恢复。工具会明确拒绝迁移损坏/无法反推 key 的旧格式数据；不存在“允许部分丢失”的危险选项，请先备份并修复源数据。

不迁移也可以，代价只是所有用户需重新登录、未完成的分片上传需重传。

### 登录凭据与本地验证

- HTTP 接口使用 `Authorization` 请求头；不再接受 URL/表单中的 `authorization`。前后端应配套升级，旧的带令牌下载链接不再生效。
- WebSocket 通过握手请求头传递凭据，服务端只选择不含凭据的 `hotgo` 子协议；反向代理必须透传 `Sec-WebSocket-Protocol`，禁止把该头记录到访问日志。生产必须使用 HTTPS/WSS。
- 导出经统一 HTTP 客户端鉴权后下载 Blob；微信授权接口返回授权地址，由前端跳转，不再携带登录令牌导航。
- 无外部服务的后端回归：在 server 目录运行 `go build ./...`、`go vet ./...`、`go test ./...`。在 web 目录使用 pnpm 10.34.9 运行 `pnpm run test:unit` 和 `pnpm run build`。完整命令分层说明见[验收复现指南](docs/guide-zh-CN/start-acceptance.md)。
- 真实 MySQL、PostgreSQL、Redis、缓存迁移、资金回归和浏览器验收的结果及边界见[本地验收记录](docs/guide-zh-CN/start-acceptance.md)。旧版 PostgreSQL 种子库升级请按[安装文档](docs/guide-zh-CN/start-installation.md)检查自增序列，不要重新导入整库。
- 未做容量压测，不承诺 file/SQL/Redis 驱动达到“10 万并发”或“10 万 QPS”；高并发优先 Redis，并按真实业务链路和部署资源压测。

## 特征

- 高生产率：极强的可扩展性，应用化、模块化、插件化机制敏捷开发，几分钟即可搭建一个应用开发骨架。
- 多应用入口：多入口分为 Admin (后台)、Home (前台页面)、Api (对外通用接口)、WebSocket (即时通讯接口)，不同的业务，进入不同的应用入口。
- 极致的插件化： 微核架构，功能隔离，高可定制性，可以渐进式开发，亦可以多人协同开发。支持一键创建插件模板、一键安装、更新、卸载插件、可以非常方便的将插件迁移到新项目中。
- 快速生成代码：无需编写代码，只需创建表进行简单配置就能生成一个完善的 CURD、树表等常用的开发代码，其中所需表单控件也是勾选即可直接生成。
- 认证机制：采用 JWT 的用户状态认证及 casbin 的权限认证
- 路由模式：得益于 GoFrame 提供了规范化的路由注册方式，无需注解自动生成api文档
- 模块化设计，面向接口开发

## 内置功能

1. 用户管理：用户是系统操作者，该功能主要完成系统用户配置。
2. 部门管理：配置系统组织机构（公司、部门、岗位），树结构展现支持数据权限。
3. 岗位管理：配置系统用户所属担任职务。
4. 菜单管理：配置系统菜单，操作权限，按钮权限标识等。
5. 角色管理：角色菜单权限分配、设置角色按机构或按上下级关系进行数据范围权限划分。
6. 字典管理：对系统中经常使用的一些特定数据进行维护，支持枚举字典和自定义方法字典。
7. 配置管理：对系统动态配置常用参数。
8. 操作日志：系统正常操作日志记录和查询；系统异常信息日志记录和查询。
9. 登录日志：系统登录日志记录查询包含登录异常。
10. 服务日志：服务端运行所产生的警告、异常、崩溃日志的详细数据和堆栈信息。
11. 支付网关：集成支付宝、微信支付、QQ支付等多种支付方式，只需简单配置即可使用。
12. 资金管理：支持在线充值、订单申请/原路退款、资金提现、资金/积分变动明细等通用模块。
13. 在线用户：当前系统中活跃用户状态监控。
14. 定时任务：在线（添加、修改、删除)任务调度包含执行结果日志。
15. 代码生成：支持自动化生成前后端代码。CURD关联表、树表、消息队列、定时任务一键生成等。
16. 插件应用：支持一键生成插件模板，每个插件之间开发隔离，拥有独立多应用入口、独立配置。完美支持多人协同开发、插件插拔不会对原系统产生影响等。
17. 服务监控：监视当前系统CPU、内存、磁盘、网络、堆栈等相关信息。
18. 附件管理：文件图片上传，大文件分片上传、断点续传，支持本地、阿里云oss、腾讯云cos、ucloud对象存储、七牛云对象存储、minio等多种上传驱动，后台一键切换配置，并集成了文件选择器。
19. TCP服务：基于gtcp的服务应用，支持长连接、断线重连、服务认证、路由分发、RPC消息、拦截器和数据绑定等。简化和规范了服务器开发流程。
20. 消息队列：同时兼容 kafka、redis、rocketmq、pgsql、磁盘队列，一键配置切换到场景适用的MQ。
21. 通知公告：采用WebSocket实时推送在线用户最新通知、公告、私信消息。
22. 地区编码：整合国内通用省市区编码，运用于项目于一身，支持动态省市区选项。
23. 常用工具：集成常用的工具包和命令行工具，可以快速开发自定义命令行，多种启动入口。

> HotGo开源以来得到了大家的很多支持，本项目初衷只为互相学习交流，没有任何盈利性目的！欢迎为HotGo贡献代码或提供建议！

## 演示图

<table>
    <tr>
        <td><img src="./docs/guide-zh-CN/images/demo/1.png"/></td>
        <td><img src="./docs/guide-zh-CN/images/demo/2.png"/></td>
    </tr>
    <tr>
        <td><img src="./docs/guide-zh-CN/images/demo/3.png"/></td>
        <td><img src="./docs/guide-zh-CN/images/demo/4.png"/></td>
    </tr>
    <tr>
        <td><img src="./docs/guide-zh-CN/images/demo/5.png"/></td>
        <td><img src="./docs/guide-zh-CN/images/demo/6.png"/></td>
    </tr>
    <tr>
        <td><img src="./docs/guide-zh-CN/images/demo/7.png"/></td>
        <td><img src="./docs/guide-zh-CN/images/demo/8.png"/></td>
    </tr>
    <tr>
        <td><img src="./docs/guide-zh-CN/images/demo/9.png"/></td>
        <td><img src="./docs/guide-zh-CN/images/demo/10.png"/></td>
    </tr>
    <tr>
        <td><img src="./docs/guide-zh-CN/images/demo/11.png"/></td>
        <td><img src="./docs/guide-zh-CN/images/demo/12.png"/></td>
    </tr>
</table>

## 感谢(排名不分先后)

> gf框架 [https://github.com/gogf/gf](https://github.com/gogf/gf)
>
> naive-ui [https://www.naiveui.com](https://www.naiveui.com)
>
> naive-ui-admin [https://github.com/jekip/naive-ui-admin](https://github.com/jekip/naive-ui-admin)
>
> websocket [https://github.com/gorilla/websocket](github.com/gorilla/websocket)
>
> casbin [https://github.com/casbin/casbin](https://github.com/casbin/casbin)
>
> gopay [https://github.com/go-pay/gopay](https://github.com/go-pay/gopay)

## 交流QQ群

交流群①：190966648 <a target="_blank" href="https://qm.qq.com/cgi-bin/qm/qr?k=mJafkvme3VNyiQlCFIFNRtY8Xlr7pj9U&jump_from=webapi&authKey=jL10vIESr+vO8wpxwyd6DlChzkrbHpzN9uhAsIHgAinL/Vvd+nvuRyilf2UqUlCy"><img border="0" src="https://gmycos.facms.cn/hotgo/group.png" alt="HotGo框架交流1群" title="HotGo框架交流1群"></a>

> <img src="https://gmycos.facms.cn/hotgo/hotgo1qun.png" width="400px"/>

## 商用说明

> HotGo 是开源免费的，遵循 MIT 开源协议，意味着您无需支付任何费用，也无需授权，即可将它应用到您的产品中。

- 使用本项目必须保留所有版权信息。

- 本项目包含的第三方源码和二进制文件之版权信息另行标注。

- 版权所有Copyright © 2020 by Ms (https://github.com/bufanyun/hotgo)

- All rights reserved。

## 免责声明：

- HotGo为开源学习项目，一切商业行为与HotGo无关。

- 用户不得利用HotGo从事非法行为，用户应当合法合规的使用，发现用户在使用产品时有任何的非法行为，HotGo有权配合有关机关进行调查或向政府部门举报，HotGo不承担用户因非法行为造成的任何法律责任，一切法律责任由用户自行承担，如因用户使用造成第三方损害的，用户应当依法予以赔偿。

- 所有与使用HotGo相关的资源直接风险均由用户承担。

#### 如果对您有帮助，您可以点右上角 💘Star💘支持

## License

[MIT © HotGo](./LICENSE)
