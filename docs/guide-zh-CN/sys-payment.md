## 支付网关

目录

- 介绍
- 一个简单的支付流程
- 支付配置
- 创建支付订单
- 注册支付回调
- 订单退款
- 当前接口能力边界
- 其他


### 介绍
> 在web应用开发中，支付功能可以做为不可或缺的一部分，HotGo提供了相对通用的支付网关，目前已支持支付宝、微信支付、QQ支付，包含创建支付订单、支付回调、订单退款等功能，开发者几乎只需关注订单业务处理即可。

#### 一个简单的支付流程

```mermaid

graph TD
   A(用户下单) --> B(创建订单<br> 创建成功后,将订单支付信息提交到支付网关处理)
   B -->|网关返回失败| H(提示错误)
   B -->|网关返回成功| G(拿到支付链接,用户侧跳转支付页面)
   G -->|支付完成| C(支付平台通知支付网关<br> 支付网关进行验签和效验支付处理状态) -->|验证通过,回调订单业务| E(订单更新状态,发放业务产品)
   G -->|支付取消| D(订单支付超时关闭) 
   
  
```


### 支付配置
> 请到 系统设置 -> 配置管理 -> 支付配置 -> 找到你需要的支付方式，进行配置即可



### 创建支付订单

```go
package main

func main()  {
	// 创建支付网关订单
	create, err := service.Pay().Create(ctx, payin.PayCreateInp{
		Subject:    "充值100元",
		OrderSn:    "唯一业务订单编号",
		OrderGroup: "admin_order", // 订单分组，用于订单分类和绑定支付成功的回调方法
		PayType:    "wxpay",       // 微信支付
		TradeType:  "scan",        // 二维码扫码
		PayAmount:  "100",         // 100元
	})
}
```


### 注册支付回调
- 在文件`server/internal/logic/pay/notify.go` 加入你的业务订单分组回调方法，当订单支付成功验签通过后会自动进行回调，参考以下：

```go
package global

import (
	"hotgo/internal/consts"
	"hotgo/internal/library/payment"
	"hotgo/internal/service"
)

// RegisterNotifyCall 注册支付成功回调方法
func (s *sPay) RegisterNotifyCall() {
	payment.RegisterNotifyCallMap(map[string]payment.NotifyCallFunc{
		consts.OrderGroupAdminOrder: service.AdminOrder().PayNotify, // 后台充值订单
		// ...
	})
}
```

### 订单退款


```go
package main

func main()  {
	refund, err := service.PayRefund().Refund(ctx, payin.PayRefundInp{
		OrderSn:     "唯一业务订单编号",
		RefundMoney: "退款金额",
		Reason:      "买家申请退款原因",
		Remark:      "商家同意退款备注",
	})
}
```


### 金额口径与资金安全

- **订单金额**来自本地充值订单；**渠道订单总金额**来自验签通知，必须和本地下单额匹配。
- **买家实付金额**用于充值是否覆盖订单金额；**商家可退款金额**独立保存用于退款上限：支付宝分别取 `buyer_pay_amount` 与 `receipt_amount`，微信取 `amount.payer_total`，QQ 取 `cash_fee`。支付宝成功通知缺少 `buyer_pay_amount` 时按零实付记录并转待核对，不自动入账；显式 `0.00` 也是有效零实付。支付宝未提供 `receipt_amount` 或历史行尚无可退金额列时沿用旧实付金额兼容；绝不回退到订单总额。
- 优惠或折扣可能导致实付低于订单金额。充值入账要求实付覆盖订单金额；不足时订单保留待付款、记录支付日志供人工核对，不会凭通知补款或改单。
- 退款上限是 `refundable_amount` 减去已成功退款金额；买家实付保存在 `actual_amount`，供充值覆盖判断。历史折扣订单不会“先按订单金额扣、再补差额”，避免死循环。存量库发布前先执行对应方言的 `pay_refundable_amount_*.sql`，SQLite 脚本只对未升级库执行一次。
- 渠道结果超时、微信 `PROCESSING`、支付宝 `fund_change=N`、平台已成功但本地记录落库失败时，一律保留退款中状态和占位，不自动恢复余额或重发退款；只有明确未提交或平台明确拒绝时才允许本地补偿。
- 重复回调以渠道交易号、支付记录与本地退款记录为幂等依据，不会重复入账或多退。
- 支付回调 panic 被恢复为业务错误；日志和响应只包含订单号等定位信息，不输出原始回调报文或异常内容。

### 管理端补跑（已支付未入账）

渠道已确认收款但业务回调失败时，管理端「充值订单」列表对有商户单号且仍待付款的订单显示“补跑入账”按钮（权限 `/order/reconcileNotify`）。该操作：

- 只读取已验签落库的支付记录，按订单归属、渠道交易号和实付金额校验，复用同一幂等入账逻辑；不访问支付渠道、不修改支付状态、不猜测未确认结果。
- 实付不足、交易号缺失、订单状态不符时返回可见错误，订单保持待核对；管理员须先到支付平台按业务单号/商户单号/渠道交易号核对。
- 已入账或已完成退款的订单不会再次改变资金。

### 当前接口能力边界

当前 `server/internal/library/payment/payment.go` 的 `PayClient` 接口提供 `CreateOrder`、`Notify`、`NotifyBindings` 和 `Refund`。内置客户端包含支付宝、微信支付和 QQ 支付实现，覆盖支付下单、异步支付通知与退款流程；QQ 支付当前不支持申请退款。

当前支付接口没有单笔转账方法；本项目代码也没有形成与上述支付订单同等的单笔转账调用链。因此本指南不把转账描述为已支持功能，也不提供未经实现核实的转账示例。若业务需要该能力，应先按目标支付平台和本项目支付业务边界设计接口、状态及回调，再新增实现。

### 其他
- 由于各个支付平台中交易方式较多，如果目前已有的交易方式不满足你的支付场景需求，请自行参考gopay文档对文件`server/internal/library/payment/payment.go`中的`PayClient`接口实现进行扩展
- gopay文档地址：https://github.com/go-pay/gopay

