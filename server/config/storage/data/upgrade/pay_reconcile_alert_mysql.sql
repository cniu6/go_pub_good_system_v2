-- MySQL / MariaDB 存量库补充“充值支付对账告警”定时任务配置。
-- 任务默认停用，管理员在「定时任务」中按需启用；重复执行不重复插入。
START TRANSACTION;
INSERT INTO `hg_sys_cron` (`group_id`, `title`, `name`, `params`, `pattern`, `policy`, `count`, `sort`, `remark`, `status`, `created_at`, `updated_at`)
SELECT 1, '充值支付对账告警', 'pay_reconcile_alert', '', '0 */5 * * * *', 1, 0, 110, '扫描已支付未入账充值订单并记录告警，5分钟运行一次', 2, NOW(), NOW()
FROM DUAL
WHERE NOT EXISTS (SELECT 1 FROM `hg_sys_cron` WHERE `name` = 'pay_reconcile_alert');
COMMIT;
