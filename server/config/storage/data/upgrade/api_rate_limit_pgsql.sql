-- 全 API 分层限速数据库升级脚本（PostgreSQL）
-- 可重复执行；菜单按 name 补缺，新菜单 id 由数据库分配。
CREATE TABLE IF NOT EXISTS hg_sys_api_rate_limit_rule (
    id BIGSERIAL PRIMARY KEY,
    app VARCHAR(32) NOT NULL,
    method VARCHAR(16) NOT NULL,
    path VARCHAR(512) NOT NULL,
    enabled SMALLINT NOT NULL DEFAULT 1,
    ip_rate NUMERIC(12,4) DEFAULT NULL,
    ip_burst INTEGER DEFAULT NULL,
    bucket_group VARCHAR(64) DEFAULT NULL,
    created_at timestamptz,
    updated_at timestamptz,
    CONSTRAINT uk_hg_sys_api_rate_limit_rule_app_method_path UNIQUE (app, method, path)
);

CREATE TABLE IF NOT EXISTS hg_sys_api_rate_limit_tier (
    id BIGSERIAL PRIMARY KEY,
    tier_key VARCHAR(64) NOT NULL UNIQUE,
    name VARCHAR(128) NOT NULL,
    rate NUMERIC(12,4) DEFAULT NULL,
    burst INTEGER DEFAULT NULL,
    super_admin SMALLINT NOT NULL DEFAULT 0,
    created_at timestamptz,
    updated_at timestamptz
);

CREATE TABLE IF NOT EXISTS hg_sys_api_rate_limit_tier_rule (
    id BIGSERIAL PRIMARY KEY,
    tier_key VARCHAR(64) NOT NULL,
    app VARCHAR(32) NOT NULL,
    method VARCHAR(16) NOT NULL,
    path VARCHAR(512) NOT NULL,
    rate NUMERIC(12,4) DEFAULT NULL,
    burst INTEGER DEFAULT NULL,
    created_at timestamptz,
    updated_at timestamptz,
    CONSTRAINT uk_hg_sys_api_rate_limit_tier_rule_tier_app_method_path UNIQUE (tier_key, app, method, path)
);

CREATE TABLE IF NOT EXISTS hg_sys_api_rate_limit_role_binding (
    id BIGSERIAL PRIMARY KEY,
    role_id BIGINT NOT NULL UNIQUE,
    tier_key VARCHAR(64) NOT NULL,
    created_at timestamptz,
    updated_at timestamptz
);
CREATE INDEX IF NOT EXISTS idx_hg_sys_api_rate_limit_role_binding_tier_key ON hg_sys_api_rate_limit_role_binding (tier_key);

CREATE TABLE IF NOT EXISTS hg_sys_api_rate_limit_member_binding (
    id BIGSERIAL PRIMARY KEY,
    member_id BIGINT NOT NULL UNIQUE,
    tier_key VARCHAR(64) NOT NULL,
    created_at timestamptz,
    updated_at timestamptz
);
CREATE INDEX IF NOT EXISTS idx_hg_sys_api_rate_limit_member_binding_tier_key ON hg_sys_api_rate_limit_member_binding (tier_key);

CREATE TABLE IF NOT EXISTS hg_sys_api_rate_limit_revision (
    id BIGINT PRIMARY KEY,
    revision BIGINT NOT NULL,
    updated_at timestamptz
);

CREATE TABLE IF NOT EXISTS hg_sys_api_rate_limit_settings (
    id BIGINT PRIMARY KEY,
    enabled BOOLEAN,
    trusted_proxies TEXT,
    updated_at timestamptz
);

-- 默认档位来自 YAML；数据库只存实际覆盖，重复升级不得恢复已删除的覆盖。

INSERT INTO hg_sys_api_rate_limit_revision (id, revision, updated_at)
SELECT 1, 1, NOW()
WHERE NOT EXISTS (SELECT 1 FROM hg_sys_api_rate_limit_revision WHERE id = 1);

-- 菜单通过名称补缺，子菜单 id 由数据库分配。
INSERT INTO hg_admin_menu (pid, level, tree, title, name, path, icon, type, redirect, permissions, permission_name, component, always_show, active_menu, is_root, is_frame, frame_src, keep_alive, hidden, affix, sort, remark, status, updated_at, created_at)
SELECT parent.id, parent.level + 1, COALESCE(parent.tree, '') || 'tr_' || parent.id::text || ' ', '访问限速', 'system_api_rate_limit', 'apiRateLimit', '', 2, '', '/apiRateLimit/get,/apiRateLimit/save', '访问限速', '/system/apiRateLimit/index', 1, '', 0, 0, '', 0, 0, 0, 50, '', 1, NOW(), NOW()
FROM hg_admin_menu AS parent
WHERE parent.name = 'System'
  AND NOT EXISTS (SELECT 1 FROM hg_admin_menu WHERE name = 'system_api_rate_limit');

-- manage 角色只关联新菜单；Casbin 仅授权指定方法和接口。
INSERT INTO hg_admin_role_menu (role_id, menu_id)
SELECT 2, menu.id
FROM hg_admin_menu AS menu
WHERE menu.name = 'system_api_rate_limit'
  AND EXISTS (SELECT 1 FROM hg_admin_role AS role_row WHERE role_row.id = 2)
  AND NOT EXISTS (SELECT 1 FROM hg_admin_role_menu WHERE role_id = 2 AND menu_id = menu.id);

INSERT INTO hg_admin_role_casbin (p_type, v0, v1, v2, v3, v4, v5)
SELECT 'p', 'manage', '/apiRateLimit/get', 'GET', '', '', ''
WHERE NOT EXISTS (SELECT 1 FROM hg_admin_role_casbin WHERE p_type = 'p' AND v0 = 'manage' AND v1 = '/apiRateLimit/get' AND v2 = 'GET');

INSERT INTO hg_admin_role_casbin (p_type, v0, v1, v2, v3, v4, v5)
SELECT 'p', 'manage', '/apiRateLimit/save', 'POST', '', '', ''
WHERE NOT EXISTS (SELECT 1 FROM hg_admin_role_casbin WHERE p_type = 'p' AND v0 = 'manage' AND v1 = '/apiRateLimit/save' AND v2 = 'POST');