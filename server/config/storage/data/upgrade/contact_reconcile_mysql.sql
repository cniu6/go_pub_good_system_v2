START TRANSACTION;
-- 仅为原生换绑菜单补齐发送权限。自定义权限集合由管理员按需合入。
UPDATE hg_admin_menu SET permissions = CONCAT(permissions, ',/sms/sendBind')
WHERE type = 3 AND name = '/member/updateMobile' AND permissions = '/member/updateMobile';
UPDATE hg_admin_menu SET permissions = CONCAT(permissions, ',/ems/sendBind')
WHERE type = 3 AND name = '/member/updateEmail' AND permissions = '/member/updateEmail';

-- 补入账权限单独授权，不继承现有充值、退款角色。
INSERT INTO `hg_admin_menu` (`pid`, `level`, `tree`, `title`, `name`, `path`, `icon`, `type`, `redirect`, `permissions`, `permission_name`, `component`, `always_show`, `active_menu`, `is_root`, `is_frame`, `frame_src`, `keep_alive`, `hidden`, `affix`, `sort`, `remark`, `status`, `updated_at`, `created_at`)
SELECT parent.`id`, parent.`level` + 1, CONCAT(COALESCE(parent.`tree`, ''), 'tr_', parent.`id`, ' '), '核对充值入账', 'asset_recharge_reconcile', '', '', 3, '', '/order/reconcileNotify', '', '', 1, '', 0, 2, '', 0, 0, 0, 50, '', 1, NOW(), NOW()
FROM `hg_admin_menu` AS parent
WHERE parent.`name` = 'asset_recharge'
  AND NOT EXISTS (SELECT 1 FROM `hg_admin_menu` WHERE `name` = 'asset_recharge_reconcile');
COMMIT;
