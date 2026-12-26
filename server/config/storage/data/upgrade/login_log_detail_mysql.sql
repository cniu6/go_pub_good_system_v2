-- MySQL / MariaDB 存量库：登录日志补全请求上下文（请求地址、请求方式、POST参数、请求头、错误码）。
-- 可重复执行；默认表前缀 hg_，如自定义前缀请同步替换表名；历史记录新增字段保持默认值。
SET @hotgo_login_log_url_exists = (
    SELECT COUNT(*)
    FROM information_schema.COLUMNS
    WHERE TABLE_SCHEMA = DATABASE()
      AND TABLE_NAME = 'hg_sys_login_log'
      AND COLUMN_NAME = 'url'
);
SET @hotgo_login_log_url_ddl = IF(
    @hotgo_login_log_url_exists = 0,
    'ALTER TABLE `hg_sys_login_log` ADD COLUMN `url` varchar(255) DEFAULT NULL COMMENT ''请求地址'' AFTER `user_agent`',
    'SELECT 1'
);
PREPARE hotgo_login_log_url_stmt FROM @hotgo_login_log_url_ddl;
EXECUTE hotgo_login_log_url_stmt;
DEALLOCATE PREPARE hotgo_login_log_url_stmt;

SET @hotgo_login_log_method_exists = (
    SELECT COUNT(*)
    FROM information_schema.COLUMNS
    WHERE TABLE_SCHEMA = DATABASE()
      AND TABLE_NAME = 'hg_sys_login_log'
      AND COLUMN_NAME = 'method'
);
SET @hotgo_login_log_method_ddl = IF(
    @hotgo_login_log_method_exists = 0,
    'ALTER TABLE `hg_sys_login_log` ADD COLUMN `method` varchar(16) DEFAULT NULL COMMENT ''请求方式'' AFTER `url`',
    'SELECT 1'
);
PREPARE hotgo_login_log_method_stmt FROM @hotgo_login_log_method_ddl;
EXECUTE hotgo_login_log_method_stmt;
DEALLOCATE PREPARE hotgo_login_log_method_stmt;

SET @hotgo_login_log_post_data_exists = (
    SELECT COUNT(*)
    FROM information_schema.COLUMNS
    WHERE TABLE_SCHEMA = DATABASE()
      AND TABLE_NAME = 'hg_sys_login_log'
      AND COLUMN_NAME = 'post_data'
);
SET @hotgo_login_log_post_data_ddl = IF(
    @hotgo_login_log_post_data_exists = 0,
    'ALTER TABLE `hg_sys_login_log` ADD COLUMN `post_data` json DEFAULT NULL COMMENT ''POST数据'' AFTER `method`',
    'SELECT 1'
);
PREPARE hotgo_login_log_post_data_stmt FROM @hotgo_login_log_post_data_ddl;
EXECUTE hotgo_login_log_post_data_stmt;
DEALLOCATE PREPARE hotgo_login_log_post_data_stmt;

SET @hotgo_login_log_header_data_exists = (
    SELECT COUNT(*)
    FROM information_schema.COLUMNS
    WHERE TABLE_SCHEMA = DATABASE()
      AND TABLE_NAME = 'hg_sys_login_log'
      AND COLUMN_NAME = 'header_data'
);
SET @hotgo_login_log_header_data_ddl = IF(
    @hotgo_login_log_header_data_exists = 0,
    'ALTER TABLE `hg_sys_login_log` ADD COLUMN `header_data` json DEFAULT NULL COMMENT ''请求头'' AFTER `post_data`',
    'SELECT 1'
);
PREPARE hotgo_login_log_header_data_stmt FROM @hotgo_login_log_header_data_ddl;
EXECUTE hotgo_login_log_header_data_stmt;
DEALLOCATE PREPARE hotgo_login_log_header_data_stmt;

SET @hotgo_login_log_error_code_exists = (
    SELECT COUNT(*)
    FROM information_schema.COLUMNS
    WHERE TABLE_SCHEMA = DATABASE()
      AND TABLE_NAME = 'hg_sys_login_log'
      AND COLUMN_NAME = 'error_code'
);
SET @hotgo_login_log_error_code_ddl = IF(
    @hotgo_login_log_error_code_exists = 0,
    'ALTER TABLE `hg_sys_login_log` ADD COLUMN `error_code` int(11) NOT NULL DEFAULT ''0'' COMMENT ''错误码'' AFTER `header_data`',
    'SELECT 1'
);
PREPARE hotgo_login_log_error_code_stmt FROM @hotgo_login_log_error_code_ddl;
EXECUTE hotgo_login_log_error_code_stmt;
DEALLOCATE PREPARE hotgo_login_log_error_code_stmt;
