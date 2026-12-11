# 访问限速

HotGo 对后台 API、普通 API、健康检查和插件 HTTP 路由做分层令牌桶限速。Redis 模式下令牌状态保存在 Redis，由 Lua 脚本原子执行；SQL、file、memory 和 auto 降级模式使用进程内令牌桶，仅对当前实例生效。集群部署必须使用 Redis。

## 作用范围

- 后台应用（含 `/site/accountLogin`、`/site/mobileLogin` 等公开登录接口）、普通 API 应用（`/api`）、健康检查 `/health`。
- 通过主 HTTP 服务路由注册的插件 admin/api 路由。
- 不限制 WebSocket、TCP 和静态资源。

## 两层令牌桶

1. **来源 IP 桶**：命中限速规则的请求先消耗。匿名 API 只有这一层。
2. **管理员身份桶**：后台接口在 `AdminAuth` 完成权限校验后再消耗，按管理员账号 ID 计数。同角色的账号额度相互独立，不共享角色总池。`router.admin.exceptAuth` 中的免权限后台路由同样受身份桶限制（`AdminAuth` 中的 `IsExceptAuth` 分支）。

限速不替代 `AdminAuth`、Casbin 权限、验证码和账号/手机号连续失败锁，也不放宽任何权限。

## 优先级

- 来源 IP 桶：接口规则 > 应用默认 > 全局默认。
- 管理员身份桶：单账号绑定 > 超管专档 > 角色绑定 > 应用默认身份档位。
- 选中档位后：档位的接口覆盖 > 档位通用额度 > 应用默认身份档位。未设置的字段继续向低优先级继承。

## 规则键

规则按「应用 + HTTP 方法 + 去掉部署前缀后的注册路径」精确匹配，不做通配或前缀匹配。参数化接口按注册路径计数，例如 `GET /dictData/option/{Type}`，不要填写某个实际参数值。

## 配置位置

- **部署默认（YAML）**：`server/config/config.example.yaml` 的 `rateLimit` 段，包含 `enabled`、`trustedProxies`、`defaults`、`tiers`。示例默认值：后台 IP `20/40`，普通管理员身份 `5/10`，超管 `20/40`，普通 API IP `10/20`（速率/突发）。
- **后台覆盖**：后台菜单「访问限速」（前端页面 `web/src/views/system/apiRateLimit/index.vue`），分为接口规则、档位、角色绑定、账号覆盖四个区域。后台只保存已设置的覆盖项，删除覆盖即回退到 YAML 默认。
- 同一 IP 桶组内的规则必须使用相同速率和突发值，否则保存被拒绝。

## 超限与故障

- 超限：返回 HTTP 429 和 `Retry-After`，业务处理不执行。
- Redis 模式连接、超时或 Lua 错误：返回 HTTP 503，业务处理不执行，保持 fail-closed。
- 非 Redis 单机模式：使用进程内令牌桶，不会因为缺少 Redis 返回 503，但限速状态不会跨实例共享。

## 可信代理

默认只使用 TCP 连接来源，不信任 `X-Forwarded-For`。只有经过反向代理时，才在 `rateLimit.trustedProxies` 或后台「可信代理」中填写代理的 IP/CIDR。解析从链尾向前查找第一个非可信地址。

- `rateLimit.trustedProxies` 未设置时，兼容读取旧项 `router.admin.loginRateLimit.trustedProxies`。
- 显式写 `[]` 表示不信任任何代理。

## 部署与升级

- 生产/多实例部署需要 Redis，并启用 `system.isCluster`；SQL、file、memory 仅适合单实例，集群配置会在启动时拒绝。
- 单机开发可使用 `auto`、SQL、file 或 memory，限速会使用进程内令牌桶。多实例部署：所有节点共用同一数据库和 Redis，并启用 `system.isCluster`。策略保存后本节点立即生效，其他节点通过 Redis 通知刷新；漏收通知的节点每 30 秒检查一次数据库版本。
- 已有数据库先执行对应类型的升级脚本：`server/config/storage/data/upgrade/api_rate_limit_mysql.sql`、`api_rate_limit_pgsql.sql` 或 `api_rate_limit_sqlite.sql`。
