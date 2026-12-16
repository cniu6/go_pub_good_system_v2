-- MySQL / MariaDB 存量库补齐极验配置，重复执行保留已有设置。
-- PostgreSQL 和 SQLite 请分别使用 login_geetest_pgsql.sql 和 login_geetest_sqlite.sql。
START TRANSACTION;
INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
SELECT 'login', '验证码方式', 'int', 'loginCaptchaType', '1', '2', 1200, '', 1, 1, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginCaptchaType');

INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
SELECT 'login', '极验验证ID', 'string', 'loginGeetestId', '', '', 1201, '极验GT4后台的Captcha ID，验证码方式为极验时必填', 1, 1, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginGeetestId');

INSERT INTO `hg_sys_config` (`group`, `name`, `type`, `key`, `value`, `default_value`, `sort`, `tip`, `is_default`, `status`, `created_at`, `updated_at`)
SELECT 'login', '极验验证密钥', 'string', 'loginGeetestKey', '', '', 1202, '极验GT4后台的Captcha Key，仅服务端使用', 1, 1, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_config` WHERE `key` = 'loginGeetestKey');
COMMIT;
