-- PostgreSQL 存量库：分离买家实付与商家可退款金额。
-- 可重复执行；历史记录保持 NULL，退款逻辑回退到原 actual_amount。
ALTER TABLE hg_pay_log
    ADD COLUMN IF NOT EXISTS refundable_amount NUMERIC(10,2);
COMMENT ON COLUMN hg_pay_log.refundable_amount IS '商家可退款资金金额';
