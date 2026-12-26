-- SQLite 存量库：登录日志补全请求上下文（请求地址、请求方式、POST参数、请求头、错误码）。
-- SQLite 的 ALTER TABLE ADD COLUMN 不支持 IF NOT EXISTS；请先备份，并且只对未升级的库执行一次。
-- 默认表前缀 hg_，如自定义前缀请同步替换表名；历史记录新增字段保持默认值。
PRAGMA foreign_keys=OFF;
BEGIN;
ALTER TABLE `hg_sys_login_log` ADD COLUMN `url` TEXT DEFAULT NULL;
ALTER TABLE `hg_sys_login_log` ADD COLUMN `method` TEXT DEFAULT NULL;
ALTER TABLE `hg_sys_login_log` ADD COLUMN `post_data` TEXT;
ALTER TABLE `hg_sys_login_log` ADD COLUMN `header_data` TEXT;
ALTER TABLE `hg_sys_login_log` ADD COLUMN `error_code` INTEGER NOT NULL DEFAULT 0;
COMMIT;
PRAGMA foreign_keys=ON;
