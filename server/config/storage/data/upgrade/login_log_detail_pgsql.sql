-- PostgreSQL 存量库：登录日志补全请求上下文（请求地址、请求方式、POST参数、请求头、错误码）。
-- 可重复执行；默认表前缀 hg_，如自定义前缀请同步替换表名；历史记录新增字段保持默认值。
ALTER TABLE IF EXISTS hg_sys_login_log
    ADD COLUMN IF NOT EXISTS url VARCHAR(255),
    ADD COLUMN IF NOT EXISTS method VARCHAR(16),
    ADD COLUMN IF NOT EXISTS post_data JSONB,
    ADD COLUMN IF NOT EXISTS header_data JSONB,
    ADD COLUMN IF NOT EXISTS error_code INT DEFAULT 0;
COMMENT ON COLUMN hg_sys_login_log.url IS '请求地址';
COMMENT ON COLUMN hg_sys_login_log.method IS '请求方式';
COMMENT ON COLUMN hg_sys_login_log.post_data IS 'POST数据';
COMMENT ON COLUMN hg_sys_login_log.header_data IS '请求头';
COMMENT ON COLUMN hg_sys_login_log.error_code IS '错误码';
