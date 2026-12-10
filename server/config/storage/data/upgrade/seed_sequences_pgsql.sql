-- 仅用于已导入旧版种子数据的 PostgreSQL 库。先备份、停止写入，再在目标 schema 中执行。
-- 不修改业务行，不将序列回拨；空表、已领先的序列以及重复执行均不改变其当前位置。
BEGIN;
LOCK TABLE hg_sys_config, hg_sys_provinces IN SHARE ROW EXCLUSIVE MODE;

SELECT setval('hg_sys_config_id_seq', seed.max_id, true)
FROM (SELECT MAX(id) AS max_id FROM hg_sys_config) AS seed, hg_sys_config_id_seq AS seq
WHERE seq.last_value < seed.max_id OR (seq.last_value = seed.max_id AND NOT seq.is_called);

SELECT setval('hg_sys_provinces_id_seq', seed.max_id, true)
FROM (SELECT MAX(id) AS max_id FROM hg_sys_provinces) AS seed, hg_sys_provinces_id_seq AS seq
WHERE seq.last_value < seed.max_id OR (seq.last_value = seed.max_id AND NOT seq.is_called);
COMMIT;
