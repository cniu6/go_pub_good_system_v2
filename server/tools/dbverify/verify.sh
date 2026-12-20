#!/bin/bash
# 隔离验证：全新安装种子 + 存量升级脚本幂等 + ReconcilePending 等价查询
set -u
R=$(mktemp -d /tmp/hotgo-dbverify.XXXXXX)
echo "workdir=$R"
# 用法（WSL root）：bash verify.sh [data目录]
# 在一次性临时实例上验证三方言种子/升级脚本与对账查询，不触碰任何业务库。
DATA="${1:-$(cd "$(dirname "$0")/../../config/storage/data" && pwd)}"
FAIL=0
note(){ echo "[CHECK] $1"; }
bad(){ echo "[FAIL] $1"; FAIL=1; }

########## SQLite ##########
note "sqlite: fresh seed"
sqlite3 "$R/fresh.db" < "$DATA/sqlite/tables.sql" 2>"$R/sqlite.err" && sqlite3 "$R/fresh.db" < "$DATA/sqlite/data.sql" 2>>"$R/sqlite.err" || bad "sqlite fresh import: $(head -3 $R/sqlite.err)"
C=$(sqlite3 "$R/fresh.db" "SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert';")
[ "$C" = "1" ] && note "sqlite fresh seed row=1" || bad "sqlite fresh seed count=$C"
C=$(sqlite3 "$R/fresh.db" "SELECT count(*) FROM pragma_table_info('hg_pay_log') WHERE name='refundable_amount';")
[ "$C" = "1" ] && note "sqlite fresh schema has refundable_amount" || bad "sqlite refundable_amount column count=$C"
# SQLite lacks ADD COLUMN IF NOT EXISTS; exercise the documented one-time upgrade on a minimal legacy table.
sqlite3 "$R/sqlite-legacy.db" "CREATE TABLE hg_pay_log (id INTEGER PRIMARY KEY, actual_amount decimal(10,2));"
sqlite3 "$R/sqlite-legacy.db" < "$DATA/upgrade/pay_refundable_amount_sqlite.sql" || bad "sqlite pay amount upgrade"
C=$(sqlite3 "$R/sqlite-legacy.db" "SELECT count(*) FROM pragma_table_info('hg_pay_log') WHERE name='refundable_amount';")
[ "$C" = "1" ] && note "sqlite pay amount upgrade added column" || bad "sqlite pay amount column count=$C"
note "sqlite: upgrade idempotent (run twice)"
sqlite3 "$R/fresh.db" < "$DATA/upgrade/pay_reconcile_alert_sqlite.sql" || bad "sqlite upgrade run1"
sqlite3 "$R/fresh.db" < "$DATA/upgrade/pay_reconcile_alert_sqlite.sql" || bad "sqlite upgrade run2"
C=$(sqlite3 "$R/fresh.db" "SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert';")
[ "$C" = "1" ] && note "sqlite idempotent count=1" || bad "sqlite idempotent count=$C"
note "sqlite: reconcile filters paid orders before limit"
sqlite3 "$R/fresh.db" <<'SQL'
INSERT INTO hg_admin_order (order_sn, order_type, money, status, created_at) VALUES
 ('RV-PAID','recharge',10.50,1,datetime('now')),
 ('RV-UNPAID','recharge',20.00,1,datetime('now')),
 ('RV-DONE','recharge',30.00,2,datetime('now')),
 ('RV-FAILPAY','recharge',40.00,1,datetime('now')),
 ('RV-NEWER-UNPAID','recharge',50.00,1,datetime('now'));
INSERT INTO hg_pay_log (order_sn, out_trade_no, pay_type, pay_status, actual_amount, created_at) VALUES
 ('RV-PAID','OUT-1','wxpay',2,10.50,datetime('now')),
 ('RV-DONE','OUT-3','alipay',2,30.00,datetime('now')),
 ('RV-FAILPAY','OUT-4','qqpay',1,NULL,datetime('now'));
SQL
RESULT=$(sqlite3 "$R/fresh.db" "SELECT o.id||'|'||o.order_sn||'|'||p.out_trade_no FROM hg_admin_order o JOIN hg_pay_log p ON p.order_sn=o.order_sn AND p.pay_status=2 WHERE o.status=1 AND o.order_sn IN (SELECT order_sn FROM hg_pay_log WHERE pay_status=2) ORDER BY o.id DESC LIMIT 1;")
ORDER_SN=$(printf '%s\n' "$RESULT" | cut -d'|' -f2)
[ "$ORDER_SN" = "RV-PAID" ] && note "sqlite reconcile selected $ORDER_SN" || bad "sqlite reconcile result=$RESULT"

########## MySQL (MariaDB) ##########
note "mysql: init datadir"
mysql_install_db --datadir="$R/mydata" --auth-root-authentication-method=normal >"$R/myinit.log" 2>&1 || { bad "mysql init"; tail -5 "$R/myinit.log"; }
mariadbd --no-defaults --user=root --datadir="$R/mydata" --socket="$R/my.sock" --port=45891 --skip-networking --pid-file="$R/my.pid" --log-error="$R/my.err" >"$R/my.out" 2>&1 &
MYPID=$!
for i in $(seq 1 60); do mysqladmin --no-defaults -uroot --socket="$R/my.sock" ping >/dev/null 2>&1 && break; sleep 1; done
mysqladmin --no-defaults -uroot --socket="$R/my.sock" ping >/dev/null 2>&1 || { bad "mysqld not up"; tail -8 "$R/my.err"; }
MY="mysql --no-defaults -uroot --socket=$R/my.sock"
$MY -e "CREATE DATABASE hotgo_verify DEFAULT CHARACTER SET utf8mb4;" || bad "mysql createdb"
note "mysql: fresh seed import"
$MY --default-character-set=utf8mb4 hotgo_verify < "$DATA/hotgo.sql" 2>"$R/myimp.err" || { bad "mysql fresh import"; head -5 "$R/myimp.err"; }
C=$($MY -N hotgo_verify -e "SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert';")
[ "$C" = "1" ] && note "mysql fresh seed row=1" || bad "mysql fresh seed count=$C"
C=$($MY -N hotgo_verify -e "SELECT count(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='hotgo_verify' AND TABLE_NAME='hg_pay_log' AND COLUMN_NAME='refundable_amount';")
[ "$C" = "1" ] && note "mysql fresh schema has refundable_amount" || bad "mysql refundable_amount column count=$C"
$MY -e "CREATE DATABASE hotgo_legacy; CREATE TABLE hotgo_legacy.hg_pay_log (id bigint PRIMARY KEY, actual_amount decimal(10,2));" || bad "mysql create legacy pay table"
$MY hotgo_legacy < "$DATA/upgrade/pay_refundable_amount_mysql.sql" || bad "mysql pay amount upgrade run1"
$MY hotgo_legacy < "$DATA/upgrade/pay_refundable_amount_mysql.sql" || bad "mysql pay amount upgrade run2"
C=$($MY -N -e "SELECT count(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='hotgo_legacy' AND TABLE_NAME='hg_pay_log' AND COLUMN_NAME='refundable_amount';")
[ "$C" = "1" ] && note "mysql pay amount upgrade idempotent" || bad "mysql pay amount column count=$C"
note "mysql: upgrade idempotent (run twice)"
$MY hotgo_verify < "$DATA/upgrade/pay_reconcile_alert_mysql.sql" || bad "mysql upgrade run1"
$MY hotgo_verify < "$DATA/upgrade/pay_reconcile_alert_mysql.sql" || bad "mysql upgrade run2"
C=$($MY -N hotgo_verify -e "SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert';")
[ "$C" = "1" ] && note "mysql idempotent count=1" || bad "mysql idempotent count=$C"
note "mysql: upgrade on legacy table without seed row"
$MY hotgo_verify -e "DELETE FROM hg_sys_cron WHERE name='pay_reconcile_alert';"
$MY hotgo_verify < "$DATA/upgrade/pay_reconcile_alert_mysql.sql" || bad "mysql legacy upgrade"
C=$($MY -N hotgo_verify -e "SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert';")
[ "$C" = "1" ] && note "mysql legacy upgrade inserted=1" || bad "mysql legacy count=$C"

########## ReconcilePending 等价查询（MySQL）##########
note "mysql: reconcile fixture"
$MY hotgo_verify <<'SQL'
INSERT INTO hg_admin_order (order_sn, order_type, money, status, created_at) VALUES
 ('RV-PAID',   'recharge', 10.50, 1, NOW()),
 ('RV-UNPAID', 'recharge', 20.00, 1, NOW()),
 ('RV-DONE',   'recharge', 30.00, 2, NOW()),
 ('RV-FAILPAY','recharge', 40.00, 1, NOW()),
 ('RV-NEWER-UNPAID','recharge', 50.00, 1, NOW());
INSERT INTO hg_pay_log (order_sn, out_trade_no, pay_type, pay_status, actual_amount, created_at) VALUES
 ('RV-PAID',    'OUT-1', 'wxpay',  2, 10.50, NOW()),
 ('RV-DONE',    'OUT-3', 'alipay', 2, 30.00, NOW()),
 ('RV-FAILPAY', 'OUT-4', 'qqpay',  1, NULL,  NOW());
SQL
[ $? = 0 ] || bad "mysql fixture insert (schema mismatch?)"
note "mysql: reconcile query filters before limit (期望 RV-PAID，即使其后有更新未支付订单)"
RESULT=$($MY -N hotgo_verify -e "SELECT o.id, o.order_sn, o.money, p.actual_amount, p.out_trade_no, p.pay_type FROM hg_admin_order o JOIN hg_pay_log p ON p.order_sn=o.order_sn AND p.pay_status=2 WHERE o.status=1 AND o.order_sn IN (SELECT order_sn FROM hg_pay_log WHERE pay_status=2) ORDER BY o.id DESC LIMIT 1;")
ORDER_SN=$(printf '%s\n' "$RESULT" | cut -f2)
[ "$ORDER_SN" = "RV-PAID" ] && note "mysql reconcile selected $ORDER_SN" || bad "mysql reconcile result=$RESULT"

########## PostgreSQL ##########
note "pg: init cluster"
useradd -m pgverify 2>/dev/null
mkdir -p "$R/pgdata" "$R/pgsock"; chown -R pgverify "$R"
su pgverify -c "/usr/lib/postgresql/18/bin/initdb -D $R/pgdata -A trust -U pgverify" >"$R/pginit.log" 2>&1 || { bad "pg initdb"; tail -5 "$R/pginit.log"; }
su pgverify -c "/usr/lib/postgresql/18/bin/pg_ctl -D $R/pgdata -o '-p 45892 -k $R/pgsock -c listen_addresses=127.0.0.1' -l $R/pg.log start" >/dev/null 2>&1
for i in $(seq 1 30); do su pgverify -c "psql -h $R/pgsock -p 45892 -U pgverify -d postgres -c 'SELECT 1'" >/dev/null 2>&1 && break; sleep 1; done
PSQL="su pgverify -c"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d postgres -c 'CREATE DATABASE hotgo_verify'" >/dev/null || bad "pg createdb"
note "pg: fresh seed import"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -v ON_ERROR_STOP=1 -q -f '$DATA/hotgo-pg.sql'" >"$R/pgimp.log" 2>&1 || { bad "pg fresh import"; grep -i error "$R/pgimp.log" | head -5; }
C=$($PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -tA -c \"SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert'\"")
[ "$C" = "1" ] && note "pg fresh seed row=1" || bad "pg fresh seed count=$C"
C=$($PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -tA -c \"SELECT count(*) FROM information_schema.columns WHERE table_name='hg_pay_log' AND column_name='refundable_amount'\"")
[ "$C" = "1" ] && note "pg fresh schema has refundable_amount" || bad "pg refundable_amount column count=$C"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d postgres -v ON_ERROR_STOP=1 -q -c 'CREATE DATABASE hotgo_legacy'" || bad "pg create legacy database"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_legacy -v ON_ERROR_STOP=1 -q -c 'CREATE TABLE hg_pay_log (id bigint PRIMARY KEY, actual_amount NUMERIC(10,2))'" || bad "pg create legacy pay table"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_legacy -v ON_ERROR_STOP=1 -q -f '$DATA/upgrade/pay_refundable_amount_pgsql.sql'" || bad "pg pay amount upgrade run1"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_legacy -v ON_ERROR_STOP=1 -q -f '$DATA/upgrade/pay_refundable_amount_pgsql.sql'" || bad "pg pay amount upgrade run2"
C=$($PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_legacy -tA -c \"SELECT count(*) FROM information_schema.columns WHERE table_name='hg_pay_log' AND column_name='refundable_amount'\"")
[ "$C" = "1" ] && note "pg pay amount upgrade idempotent" || bad "pg pay amount column count=$C"
SEQ=$($PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -tA -c \"SELECT last_value FROM hg_sys_cron_id_seq\"")
note "pg cron sequence last_value=$SEQ (期望>=11)"
[ "$SEQ" -ge 11 ] 2>/dev/null || bad "pg sequence too low: $SEQ"
note "pg: upgrade idempotent (run twice)"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -v ON_ERROR_STOP=1 -q -f '$DATA/upgrade/pay_reconcile_alert_pgsql.sql'" || bad "pg upgrade run1"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -v ON_ERROR_STOP=1 -q -f '$DATA/upgrade/pay_reconcile_alert_pgsql.sql'" || bad "pg upgrade run2"
C=$($PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -tA -c \"SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert'\"")
[ "$C" = "1" ] && note "pg idempotent count=1" || bad "pg idempotent count=$C"
note "pg: sequence-safe insert after seed (id 自动分配不冲突)"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -v ON_ERROR_STOP=1 -q -c \"INSERT INTO hg_sys_cron (group_id,title,name,params,pattern,policy,count,sort,status,created_at,updated_at) VALUES (1,'seq测试','seq_probe','', '* * * * * *',1,0,1,2,NOW(),NOW())\"" || bad "pg seq insert conflict"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -q -c \"DELETE FROM hg_sys_cron WHERE name='seq_probe'\""
note "pg: reconcile query (期望仅 RV-PAID 一行，OUT-1)"
$PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -q" <<'SQL'
INSERT INTO hg_admin_order (order_sn, order_type, money, status, created_at) VALUES
 ('RV-PAID',   'recharge', 10.50, 1, NOW()),
 ('RV-UNPAID', 'recharge', 20.00, 1, NOW()),
 ('RV-DONE',   'recharge', 30.00, 2, NOW()),
 ('RV-FAILPAY','recharge', 40.00, 1, NOW()),
 ('RV-NEWER-UNPAID','recharge', 50.00, 1, NOW());
INSERT INTO hg_pay_log (order_sn, out_trade_no, pay_type, pay_status, actual_amount, created_at) VALUES
 ('RV-PAID',    'OUT-1', 'wxpay',  2, 10.50, NOW()),
 ('RV-DONE',    'OUT-3', 'alipay', 2, 30.00, NOW()),
 ('RV-FAILPAY', 'OUT-4', 'qqpay',  1, NULL,  NOW());
SQL
RESULT=$($PSQL "psql -h $R/pgsock -p 45892 -U pgverify -d hotgo_verify -tA -F '|' -c \"SELECT o.id, o.order_sn, p.out_trade_no FROM hg_admin_order o JOIN hg_pay_log p ON p.order_sn=o.order_sn AND p.pay_status=2 WHERE o.status=1 AND o.order_sn IN (SELECT order_sn FROM hg_pay_log WHERE pay_status=2) ORDER BY o.id DESC LIMIT 1\"")
ORDER_SN=$(printf '%s\n' "$RESULT" | cut -d'|' -f2)
[ "$ORDER_SN" = "RV-PAID" ] && note "pg reconcile selected $ORDER_SN" || bad "pg reconcile result=$RESULT"

########## cleanup ##########
su pgverify -c "/usr/lib/postgresql/18/bin/pg_ctl -D $R/pgdata stop -m fast" >/dev/null 2>&1
mysqladmin --no-defaults -uroot --socket="$R/my.sock" shutdown >/dev/null 2>&1
sleep 2; kill $MYPID 2>/dev/null
echo "=================================="
[ $FAIL = 0 ] && echo "ALL CHECKS PASSED" || echo "SOME CHECKS FAILED"
echo "logs kept at $R"
exit "$FAIL"
