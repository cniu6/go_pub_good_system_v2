-- SQL 缓存表升级脚本（MySQL / MariaDB）
-- 适用：没有 Redis、临时用业务库充当缓存（cache.adapter: sql）时执行。
-- 应用启动时也会自动建表，本脚本用于提前准备或权限受限时手工执行。可重复执行。
CREATE TABLE IF NOT EXISTS `hg_sys_cache` (
  `cache_key` varchar(512) NOT NULL COMMENT '缓存键',
  `cache_value` longtext NOT NULL COMMENT '缓存值(JSON)',
  `expire_at` bigint(20) NOT NULL DEFAULT '0' COMMENT '过期时间，Unix秒，0表示不过期',
  PRIMARY KEY (`cache_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin COMMENT='系统缓存(SQL适配器)';
