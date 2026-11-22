-- ============================================================
-- 登录验证码方式新增"极验"选项所需配置行
-- 适用对象：从旧版种子导入的存量库（新导入完整种子已包含，无需执行）
-- 说明：不指定 id，交由自增分配；语句幂等，可重复执行
-- ============================================================

-- ---------- MySQL / MariaDB ----------
INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
SELECT 'login', '验证码方式', 'int', 'loginCaptchaType', '1', '2', 1200, '', 1, 1, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginCaptchaType');

INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
SELECT 'login', '极验验证ID', 'string', 'loginGeetestId', '', '', 1201, '极验GT4后台的Captcha ID，验证码方式为极验时必填', 1, 1, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginGeetestId');

INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
SELECT 'login', '极验验证密钥', 'string', 'loginGeetestKey', '', '', 1202, '极验GT4后台的Captcha Key，仅服务端使用', 1, 1, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginGeetestKey');

-- ---------- PostgreSQL ----------
-- INSERT INTO hg_sys_config ("group", name, type, key, value, default_value, sort, tip, is_default, status, created_at, updated_at)
-- SELECT 'login', '验证码方式', 'int', 'loginCaptchaType', '1', '2', 1200, '', 1, 1, NOW(), NOW()
-- WHERE NOT EXISTS (SELECT 1 FROM hg_sys_config WHERE key = 'loginCaptchaType');
-- INSERT INTO hg_sys_config ("group", name, type, key, value, default_value, sort, tip, is_default, status, created_at, updated_at)
-- SELECT 'login', '极验验证ID', 'string', 'loginGeetestId', '', '', 1201, '极验GT4后台的Captcha ID，验证码方式为极验时必填', 1, 1, NOW(), NOW()
-- WHERE NOT EXISTS (SELECT 1 FROM hg_sys_config WHERE key = 'loginGeetestId');
-- INSERT INTO hg_sys_config ("group", name, type, key, value, default_value, sort, tip, is_default, status, created_at, updated_at)
-- SELECT 'login', '极验验证密钥', 'string', 'loginGeetestKey', '', '', 1202, '极验GT4后台的Captcha Key，仅服务端使用', 1, 1, NOW(), NOW()
-- WHERE NOT EXISTS (SELECT 1 FROM hg_sys_config WHERE key = 'loginGeetestKey');

-- ---------- SQLite ----------
-- INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
-- SELECT 'login', '验证码方式', 'int', 'loginCaptchaType', '1', '2', 1200, '', 1, 1, datetime('now'), datetime('now')
-- WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginCaptchaType');
-- INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
-- SELECT 'login', '极验验证ID', 'string', 'loginGeetestId', '', '', 1201, '极验GT4后台的Captcha ID，验证码方式为极验时必填', 1, 1, datetime('now'), datetime('now')
-- WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginGeetestId');
-- INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
-- SELECT 'login', '极验验证密钥', 'string', 'loginGeetestKey', '', '', 1202, '极验GT4后台的Captcha Key，仅服务端使用', 1, 1, datetime('now'), datetime('now')
-- WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginGeetestKey');
