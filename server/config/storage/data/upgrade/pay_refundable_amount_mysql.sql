-- MySQL / MariaDB 存量库：分离买家实付与商家可退款金额。
-- 可重复执行；历史记录保持 NULL，退款逻辑回退到原 actual_amount。
SET @hotgo_refundable_amount_exists = (
    SELECT COUNT(*)
    FROM information_schema.COLUMNS
    WHERE TABLE_SCHEMA = DATABASE()
      AND TABLE_NAME = 'hg_pay_log'
      AND COLUMN_NAME = 'refundable_amount'
);
SET @hotgo_refundable_amount_ddl = IF(
    @hotgo_refundable_amount_exists = 0,
    'ALTER TABLE `hg_pay_log` ADD COLUMN `refundable_amount` decimal(10,2) DEFAULT NULL COMMENT ''商家可退款资金金额'' AFTER `actual_amount`',
    'SELECT 1'
);
PREPARE hotgo_refundable_amount_stmt FROM @hotgo_refundable_amount_ddl;
EXECUTE hotgo_refundable_amount_stmt;
DEALLOCATE PREPARE hotgo_refundable_amount_stmt;
