// Package pay
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
// @AutoGenerate Version 2.5.3
// @AutoGenerate Date 2023-04-15 15:59:58
package pay

import (
	"context"
	"fmt"
	"hotgo/internal/consts"
	"hotgo/internal/dao"
	"hotgo/internal/library/hgorm/handler"
	"hotgo/internal/library/location"
	"hotgo/internal/library/payment"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/form"
	"hotgo/internal/model/input/payin"
	"hotgo/internal/service"
	"hotgo/utility/convert"
	"hotgo/utility/excel"
	"hotgo/utility/validate"
	"math"

	"github.com/gogf/gf/v2/encoding/gjson"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/os/gctx"
	"github.com/gogf/gf/v2/util/gconv"
)

// 订单退款.

type sPayRefund struct{}

func NewPayRefund() *sPayRefund {
	return &sPayRefund{}
}

func init() {
	service.RegisterPayRefund(NewPayRefund())
}

// Model 交易退款ORM模型
func (s *sPayRefund) Model(ctx context.Context, option ...*handler.Option) *gdb.Model {
	return handler.Model(dao.PayRefund.Ctx(ctx), option...)
}

// Refund 订单退款
func (s *sPayRefund) Refund(ctx context.Context, in *payin.PayRefundInp) (res *payin.PayRefundModel, err error) {
	return s.refund(ctx, in, payment.New)
}

func (s *sPayRefund) refund(ctx context.Context, in *payin.PayRefundInp, newClient func(...string) payment.PayClient) (res *payin.PayRefundModel, err error) {
	res = &payin.PayRefundModel{Rejected: true}
	if err = validate.PreFilter(ctx, in); err != nil {
		return
	}
	var models *entity.PayLog
	if err = service.Pay().Model(ctx).Where(dao.PayLog.Columns().OrderSn, in.OrderSn).Scan(&models); err != nil {
		return
	}

	if models == nil {
		err = gerror.Newf("业务订单号[%v]不存在支付记录，请检查", in.OrderSn)
		return
	}

	if models.PayStatus != consts.PayStatusOk {
		err = gerror.Newf("业务订单号[%v]未支付，无需退款", in.OrderSn)
		return
	}

	if models.IsRefund != consts.RefundStatusNo {
		res.Rejected = false
		err = gerror.Newf("业务订单号[%v]退款已被处理或结果待核对，请勿重复操作", in.OrderSn)
		return
	}

	// 退款上限取渠道可退资金金额，并扣除已经成功退款的部分。
	// 历史记录缺少 refundable_amount 时回退到旧 actual_amount；绝不回退到订单总额。
	refundableAmount := payment.RefundableFunds(models)
	refundLimit := refundableAmount
	var refunded float64
	var refundRows []*entity.PayRefund
	if err = dao.PayRefund.Ctx(ctx).Where(dao.PayRefund.Columns().OrderSn, in.OrderSn).
		Where(dao.PayRefund.Columns().Status, consts.RefundStatusAgree).Scan(&refundRows); err != nil {
		return
	}
	for _, row := range refundRows {
		if row != nil && !math.IsNaN(row.RefundMoney) && !math.IsInf(row.RefundMoney, 0) && row.RefundMoney > 0 {
			refunded += row.RefundMoney
		}
	}
	refundLimit -= refunded
	if math.IsNaN(refundLimit) || math.IsInf(refundLimit, 0) || refundLimit <= 0 ||
		math.IsNaN(in.RefundMoney) || math.IsInf(in.RefundMoney, 0) || in.RefundMoney <= 0 || in.RefundMoney > refundLimit {
		err = gerror.Newf("退款金额[%v]不合法，应大于0且不超过剩余可退金额[%v]（买家实付[%v]渠道可退[%v]已退[%v]）",
			in.RefundMoney, refundLimit, models.ActualAmount, refundableAmount, refunded)
		return
	}

	var traceIds []string
	if err = models.TraceIds.Scan(&traceIds); err != nil {
		return
	}
	traceIds = append(traceIds, gctx.CtxId(ctx))

	refundSn := payment.GenRefundSn(ctx)

	// 从占位开始，写入结果或三方响应不明确时都不能自动恢复余额。
	res.Rejected = false
	result, err := dao.PayLog.Ctx(ctx).
		Where(dao.PayLog.Columns().Id, models.Id).
		Where(dao.PayLog.Columns().IsRefund, consts.RefundStatusNo).
		Data(g.Map{
			dao.PayLog.Columns().RefundSn: refundSn,
			dao.PayLog.Columns().IsRefund: consts.RefundStatusApply,
			dao.PayLog.Columns().TraceIds: gjson.New(traceIds),
		}).
		Update()
	if err != nil {
		return
	}

	ret, err := result.RowsAffected()
	if err != nil {
		return
	}
	if ret == 0 {
		err = gerror.Newf("业务订单号[%v]退款已被处理，请勿重复操作", in.OrderSn)
		return
	}

	// 创建第三方平台退款，失败则回退占位标记
	req := payin.RefundInp{
		Pay:         models,
		RefundMoney: in.RefundMoney,
		Reason:      in.Reason,
		Remark:      in.Remark,
		RefundSn:    refundSn,
	}

	outcome, refundErr := newClient(models.PayType).Refund(ctx, req)
	if refundErr == nil && (outcome == nil || outcome.Rejected) {
		err = gerror.New("支付平台未返回明确的退款成功结果，已保留退款中状态，请核对后处理")
		return
	}
	if refundErr != nil {
		if outcome == nil || !outcome.Rejected {
			err = gerror.Wrap(refundErr, "退款结果未确认，已保留退款中状态，请核对支付平台后处理")
			return
		}
		rollback, rollbackErr := dao.PayLog.Ctx(ctx).
			WherePri(models.Id).
			Where(dao.PayLog.Columns().RefundSn, refundSn).
			Where(dao.PayLog.Columns().IsRefund, consts.RefundStatusApply).
			Data(g.Map{
				dao.PayLog.Columns().IsRefund: consts.RefundStatusNo,
				dao.PayLog.Columns().RefundSn: "",
			}).Update()
		if rollbackErr != nil {
			err = gerror.Wrap(rollbackErr, "退款未提交，但本地退款标记恢复失败，请人工核对")
			return
		}
		affected, rollbackErr := rollback.RowsAffected()
		if rollbackErr != nil || affected != 1 {
			err = gerror.New("退款标记已变化，请人工核对后处理")
			return
		}
		res.Rejected = true
		err = refundErr
		return
	}

	data := &entity.PayRefund{
		Id:            0,
		MemberId:      models.MemberId,
		AppId:         models.AppId,
		OrderSn:       models.OrderSn,
		RefundTradeNo: "",
		RefundMoney:   in.RefundMoney,
		RefundWay:     1,
		Ip:            location.GetClientIp(ghttp.RequestFromCtx(ctx)),
		Reason:        in.Reason,
		Remark:        in.Remark,
		Status:        consts.RefundStatusAgree,
	}

	// 平台受理后，本地退款记录与完成标记一起提交；失败时保留占位，不能返还余额。
	err = dao.PayLog.Transaction(ctx, func(ctx context.Context, _ gdb.TX) error {
		result, updateErr := dao.PayLog.Ctx(ctx).
			WherePri(models.Id).
			Where(dao.PayLog.Columns().RefundSn, refundSn).
			Where(dao.PayLog.Columns().IsRefund, consts.RefundStatusApply).
			Data(g.Map{dao.PayLog.Columns().IsRefund: consts.RefundStatusAgree}).Update()
		if updateErr != nil {
			return updateErr
		}
		affected, updateErr := result.RowsAffected()
		if updateErr != nil {
			return updateErr
		}
		if affected != 1 {
			return gerror.New("退款标记已变化，无法确认本地退款记录")
		}
		_, insertErr := s.Model(ctx).Data(data).OmitEmptyData().Insert()
		return insertErr
	})
	if err != nil {
		err = gerror.Wrap(err, "支付平台已受理退款，但本地记录未完成，请人工核对，勿重复退款")
		return
	}
	res.PayRefund = *data
	return
}

// List 获取交易退款列表
func (s *sPayRefund) List(ctx context.Context, in *payin.PayRefundListInp) (list []*payin.PayRefundListModel, totalCount int, err error) {
	mod := s.Model(ctx)

	// 查询变动ID
	if in.Id > 0 {
		mod = mod.Where(dao.PayRefund.Columns().Id, in.Id)
	}

	// 查询管理员ID
	if in.MemberId > 0 {
		mod = mod.Where(dao.PayRefund.Columns().MemberId, in.MemberId)
	}

	// 查询应用id
	if in.AppId != "" {
		mod = mod.WhereLike(dao.PayRefund.Columns().AppId, in.AppId)
	}

	// 查询备注
	if in.Remark != "" {
		mod = mod.WhereLike(dao.PayRefund.Columns().Remark, in.Remark)
	}

	// 查询操作人IP
	if in.Ip != "" {
		mod = mod.WhereLike(dao.PayRefund.Columns().Ip, in.Ip)
	}

	// 查询状态
	if in.Status > 0 {
		mod = mod.Where(dao.PayRefund.Columns().Status, in.Status)
	}

	// 查询创建时间
	if len(in.CreatedAt) == 2 {
		mod = mod.WhereBetween(dao.PayRefund.Columns().CreatedAt, in.CreatedAt[0], in.CreatedAt[1])
	}

	totalCount, err = mod.Clone().Count()
	if err != nil {
		return
	}

	if totalCount == 0 {
		return
	}

	err = mod.Fields(payin.PayRefundListModel{}).Page(in.Page, in.PerPage).OrderDesc(dao.PayRefund.Columns().Id).Scan(&list)
	return
}

// Export 导出交易退款
func (s *sPayRefund) Export(ctx context.Context, in *payin.PayRefundListInp) (err error) {
	list, totalCount, err := s.List(ctx, in)
	if err != nil {
		return
	}

	// 字段的排序是依据tags的字段顺序，如果你不想使用默认的排序方式，可以直接定义 tags = []string{"字段名称", "字段名称2", ...}
	tags, err := convert.GetEntityDescTags(payin.PayRefundExportModel{})
	if err != nil {
		return
	}

	var (
		fileName  = "导出交易退款-" + gctx.CtxId(ctx)
		sheetName = fmt.Sprintf("索引条件共%v行,共%v页,当前导出是第%v页,本页共%v行", totalCount, form.CalPageCount(totalCount, in.PerPage), in.Page, len(list))
		exports   []payin.PayRefundExportModel
	)

	if err = gconv.Scan(list, &exports); err != nil {
		return
	}

	err = excel.ExportByStructs(ctx, tags, exports, fileName, sheetName)
	return
}
