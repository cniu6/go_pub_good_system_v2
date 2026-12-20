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
note "sqlite: upgrade idempotent (run twice)"
sqlite3 "$R/fresh.db" < "$DATA/upgrade/pay_reconcile_alert_sqlite.sql" || bad "sqlite upgrade run1"
sqlite3 "$R/fresh.db" < "$DATA/upgrade/pay_reconcile_alert_sqlite.sql" || bad "sqlite upgrade run2"
C=$(sqlite3 "$R/fresh.db" "SELECT count(*) FROM hg_sys_cron WHERE name='pay_reconcile_alert';")
[ "$C" = "1" ] && note "sqlite idempotent count=1" || bad "sqlite idempotent count=$C"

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
 ('RV-FAILPAY','recharge', 40.00, 1, NOW());
INSERT INTO hg_pay_log (order_sn, out_trade_no, pay_type, pay_status, actual_amount, created_at) VALUES
 ('RV-PAID',    'OUT-1', 'wxpay',  2, 10.50, NOW()),
 ('RV-DONE',    'OUT-3', 'alipay', 2, 30.00, NOW()),
 ('RV-FAILPAY', 'OUT-4', 'qqpay',  1, NULL,  NOW());
SQL
[ $? = 0 ] || bad "mysql fixture insert (schema mismatch?)"
note "mysql: reconcile query (期望仅 RV-PAID 一行，OUT-1)"
$MY -N hotgo_verify <<'SQL'
SELECT o.id, o.order_sn, o.money, p.actual_amount, p.out_trade_no, p.pay_type
FROM hg_admin_order o
JOIN hg_pay_log p ON p.id = (
  SELECT MIN(p2.id) FROM hg_pay_log p2 WHERE p2.order_sn = o.order_sn AND p2.pay_status = 2
)
WHERE o.status = 1
ORDER BY o.id DESC LIMIT 100;
SQL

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
 ('RV-FAILPAY','recharge', 40.00, 1, NOW());
INSERT INTO hg_pay_log (order_sn, out_trade_no, pay_type, pay_status, actual_amount, created_at) VALUES
 ('RV-PAID',    'OUT-1', 'wxpay',  2, 10.50, NOW()),
 ('RV-DONE',    'OUT-3', 'alipay', 2, 30.00, NOW()),
 ('RV-FAILPAY', 'OUT-4', 'qqpay',  1, NULL,  NOW());
SELECT o.id, o.order_sn, o.money, p.actual_amount, p.out_trade_no, p.pay_type
FROM hg_admin_order o
JOIN hg_pay_log p ON p.id = (
  SELECT MIN(p2.id) FROM hg_pay_log p2 WHERE p2.order_sn = o.order_sn AND p2.pay_status = 2
)
WHERE o.status = 1
ORDER BY o.id DESC LIMIT 100;
SQL

########## cleanup ##########
su pgverify -c "/usr/lib/postgresql/18/bin/pg_ctl -D $R/pgdata stop -m fast" >/dev/null 2>&1
mysqladmin --no-defaults -uroot --socket="$R/my.sock" shutdown >/dev/null 2>&1
sleep 2; kill $MYPID 2>/dev/null
echo "=================================="
[ $FAIL = 0 ] && echo "ALL CHECKS PASSED" || echo "SOME CHECKS FAILED"
echo "logs kept at $R"
