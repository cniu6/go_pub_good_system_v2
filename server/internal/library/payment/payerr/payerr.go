// Package payerr 定义支付渠道可返回的本地确定性失败标记。
// 它与支付业务层分离，供各渠道实现与 payment 包共同引用，避免循环依赖。
package payerr

// Local 表示能够确定尚未向渠道提交下单请求的失败（本地校验、配置或下单前准备失败）。
// 只有此类错误才允许业务清理本地占位；渠道下单结果未知时绝不返回该类型。
type Local struct{ Err error }

func (e *Local) Error() string {
	if e == nil || e.Err == nil {
		return "本地下单失败"
	}
	return e.Err.Error()
}

func (e *Local) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Unsupported 表示支付方式或交易方式不受支持，属于本地确定性失败。
type Unsupported struct{ Reason string }

func (e *Unsupported) Error() string {
	if e == nil {
		return "不支持的支付请求"
	}
	return e.Reason
}

// WrapLocal 把错误包装为本地确定性失败；nil 返回 nil。
func WrapLocal(err error) error {
	if err == nil {
		return nil
	}
	return &Local{Err: err}
}

// NewUnsupported 构造不支持的支付请求错误。
func NewUnsupported(reason string) error {
	return &Unsupported{Reason: reason}
}
