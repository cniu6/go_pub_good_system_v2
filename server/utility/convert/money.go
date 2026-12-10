package convert

import (
	"math"

	"github.com/gogf/gf/v2/errors/gerror"
)

// YuanToFen 将正的两位小数金额换算为整数分。直接截断浮点乘积会把 0.29 元算成 28 分。
func YuanToFen(yuan float64) (int64, error) {
	fen := math.Round(yuan * 100)
	if !(fen > 0 && fen < 1<<53) || fen/100 != yuan {
		return 0, gerror.New("金额必须为可精确换算到分的正数，最多两位小数")
	}
	return int64(fen), nil
}
