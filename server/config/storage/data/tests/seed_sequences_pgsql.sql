-- 在已导入完整初始化脚本的 PostgreSQL 测试库运行。仅检查，不调用 nextval/setval。
DO $$
DECLARE
    table_name regclass;
    seq regclass;
    max_id bigint;
    seq_last bigint;
    called boolean;
BEGIN
    IF to_regclass('hg_sys_config') IS NULL OR to_regclass('hg_sys_provinces') IS NULL THEN
        RAISE EXCEPTION '请在已初始化的 HotGo 测试库执行种子序列检查';
    END IF;
    FOR table_name IN
        SELECT c.oid::regclass FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = 'id' AND NOT a.attisdropped
        WHERE n.nspname = current_schema() AND c.relkind = 'r' AND left(c.relname, 3) = 'hg_'
    LOOP
        seq := pg_get_serial_sequence(table_name::text, 'id')::regclass;
        IF seq IS NULL THEN CONTINUE; END IF;
        EXECUTE format('SELECT MAX(id) FROM %s', table_name) INTO max_id;
        EXECUTE format('SELECT last_value, is_called FROM %s', seq) INTO seq_last, called;
        IF seq_last < max_id OR (seq_last = max_id AND NOT called) THEN
            RAISE EXCEPTION '表 % 的序列 % 未越过已有 ID %', table_name, seq, max_id;
        END IF;
    END LOOP;
END $$;
