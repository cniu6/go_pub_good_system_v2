-- 全 API 分层限速数据库升级脚本（MySQL / MariaDB）
-- 可重复执行；菜单按 name 补缺，新菜单 id 由数据库分配。
CREATE TABLE IF NOT EXISTS `hg_sys_api_rate_limit_rule` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键',
  `app` varchar(32) NOT NULL COMMENT '应用类型',
  `method` varchar(16) NOT NULL COMMENT 'HTTP方法',
  `path` varchar(512) NOT NULL COMMENT '精确路由路径',
  `enabled` tinyint(1) NOT NULL DEFAULT 1 COMMENT '是否启用',
  `ip_rate` decimal(12,4) DEFAULT NULL COMMENT '来源IP速率，空或0时继承',
  `ip_burst` int(11) DEFAULT NULL COMMENT '来源IP突发容量，空或0时继承',
  `bucket_group` varchar(64) DEFAULT NULL COMMENT '令牌桶分组',
  `created_at` datetime DEFAULT NULL COMMENT '创建时间',
  `updated_at` datetime DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_hg_sys_api_rate_limit_rule_app_method_path` (`app`, `method`, `path`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统_API限速路由规则';

CREATE TABLE IF NOT EXISTS `hg_sys_api_rate_limit_tier` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键',
  `tier_key` varchar(64) NOT NULL COMMENT '档位标识',
  `name` varchar(128) NOT NULL COMMENT '档位名称',
  `rate` decimal(12,4) DEFAULT NULL COMMENT '每秒补充令牌数，空或0时继承',
  `burst` int(11) DEFAULT NULL COMMENT '令牌桶容量，空或0时继承',
  `super_admin` tinyint(1) NOT NULL DEFAULT 0 COMMENT '是否超管专用档位',
  `created_at` datetime DEFAULT NULL COMMENT '创建时间',
  `updated_at` datetime DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_hg_sys_api_rate_limit_tier_tier_key` (`tier_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统_API限速档位';

CREATE TABLE IF NOT EXISTS `hg_sys_api_rate_limit_tier_rule` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键',
  `tier_key` varchar(64) NOT NULL COMMENT '档位标识',
  `app` varchar(32) NOT NULL COMMENT '应用类型',
  `method` varchar(16) NOT NULL COMMENT 'HTTP方法',
  `path` varchar(512) NOT NULL COMMENT '精确路由路径',
  `rate` decimal(12,4) DEFAULT NULL COMMENT '每秒补充令牌数，空或0时继承',
  `burst` int(11) DEFAULT NULL COMMENT '令牌桶容量，空或0时继承',
  `created_at` datetime DEFAULT NULL COMMENT '创建时间',
  `updated_at` datetime DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_hg_sys_api_rate_limit_tier_rule_tier_app_method_path` (`tier_key`, `app`, `method`, `path`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统_API限速档位路由覆盖';

CREATE TABLE IF NOT EXISTS `hg_sys_api_rate_limit_role_binding` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键',
  `role_id` bigint(20) NOT NULL COMMENT '管理员角色ID',
  `tier_key` varchar(64) NOT NULL COMMENT '档位标识',
  `created_at` datetime DEFAULT NULL COMMENT '创建时间',
  `updated_at` datetime DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_hg_sys_api_rate_limit_role_binding_role_id` (`role_id`),
  KEY `idx_hg_sys_api_rate_limit_role_binding_tier_key` (`tier_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统_API限速角色绑定';

CREATE TABLE IF NOT EXISTS `hg_sys_api_rate_limit_member_binding` (
  `id` bigint(20) NOT NULL AUTO_INCREMENT COMMENT '主键',
  `member_id` bigint(20) NOT NULL COMMENT '管理员账号ID',
  `tier_key` varchar(64) NOT NULL COMMENT '档位标识',
  `created_at` datetime DEFAULT NULL COMMENT '创建时间',
  `updated_at` datetime DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_hg_sys_api_rate_limit_member_binding_member_id` (`member_id`),
  KEY `idx_hg_sys_api_rate_limit_member_binding_tier_key` (`tier_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统_API限速账号绑定';

CREATE TABLE IF NOT EXISTS `hg_sys_api_rate_limit_revision` (
  `id` bigint(20) NOT NULL COMMENT '主键',
  `revision` bigint(20) NOT NULL COMMENT '策略版本',
  `updated_at` datetime DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统_API限速策略版本';

CREATE TABLE IF NOT EXISTS `hg_sys_api_rate_limit_settings` (
  `id` bigint(20) NOT NULL COMMENT '主键',
  `enabled` tinyint(1) DEFAULT NULL COMMENT '限速总开关，NULL 继承配置',
  `trusted_proxies` text COMMENT '可信代理 JSON，NULL 继承配置',
  `updated_at` datetime DEFAULT NULL COMMENT '更新时间',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统_API限速全局设置';

-- 默认档位来自 YAML；数据库只存实际覆盖，重复升级不得恢复已删除的覆盖。

INSERT INTO `hg_sys_api_rate_limit_revision` (`id`, `revision`, `updated_at`)
SELECT 1, 1, NOW()
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_api_rate_limit_revision` WHERE `id` = 1);

-- 菜单通过名称补缺，子菜单 id 由数据库分配。
INSERT INTO `hg_admin_menu` (`pid`, `level`, `tree`, `title`, `name`, `path`, `icon`, `type`, `redirect`, `permissions`, `permission_name`, `component`, `always_show`, `active_menu`, `is_root`, `is_frame`, `frame_src`, `keep_alive`, `hidden`, `affix`, `sort`, `remark`, `status`, `updated_at`, `created_at`)
SELECT parent.`id`, parent.`level` + 1, CONCAT(COALESCE(parent.`tree`, ''), 'tr_', parent.`id`, ' '), '访问限速', 'system_api_rate_limit', 'apiRateLimit', '', 2, '', '/apiRateLimit/get,/apiRateLimit/save', '访问限速', '/system/apiRateLimit/index', 1, '', 0, 0, '', 0, 0, 0, 50, '', 1, NOW(), NOW()
FROM `hg_admin_menu` AS parent
WHERE parent.`name` = 'System'
  AND NOT EXISTS (SELECT 1 FROM `hg_admin_menu` WHERE `name` = 'system_api_rate_limit');

-- manage 角色只关联新菜单；Casbin 仅授权指定方法和接口。
INSERT INTO `hg_admin_role_menu` (`role_id`, `menu_id`)
SELECT 2, menu.`id`
FROM `hg_admin_menu` AS menu
WHERE menu.`name` = 'system_api_rate_limit'
  AND EXISTS (SELECT 1 FROM `hg_admin_role` AS role_row WHERE role_row.`id` = 2)
  AND NOT EXISTS (SELECT 1 FROM `hg_admin_role_menu` WHERE `role_id` = 2 AND `menu_id` = menu.`id`);

INSERT INTO `hg_admin_role_casbin` (`p_type`, `v0`, `v1`, `v2`, `v3`, `v4`, `v5`)
SELECT 'p', 'manage', '/apiRateLimit/get', 'GET', '', '', ''
WHERE NOT EXISTS (SELECT 1 FROM `hg_admin_role_casbin` WHERE `p_type` = 'p' AND `v0` = 'manage' AND `v1` = '/apiRateLimit/get' AND `v2` = 'GET');

INSERT INTO `hg_admin_role_casbin` (`p_type`, `v0`, `v1`, `v2`, `v3`, `v4`, `v5`)
SELECT 'p', 'manage', '/apiRateLimit/save', 'POST', '', '', ''
WHERE NOT EXISTS (SELECT 1 FROM `hg_admin_role_casbin` WHERE `p_type` = 'p' AND `v0` = 'manage' AND `v1` = '/apiRateLimit/save' AND `v2` = 'POST');