-- SQLite 存量库：分离买家实付与商家可退款金额。
-- SQLite 的 ALTER TABLE ADD COLUMN 不支持 IF NOT EXISTS；请先备份，并且只对未升级的库执行一次。
-- 历史记录保持 NULL，退款逻辑回退到原 actual_amount。
BEGIN;
ALTER TABLE `hg_pay_log` ADD COLUMN `refundable_amount` decimal(10,2) DEFAULT NULL;
COMMIT;
