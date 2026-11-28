// Package apiratelimit declares the administrative API rate-limit endpoints.
package apiratelimit

import (
	"github.com/gogf/gf/v2/frame/g"
	"hotgo/internal/model"
)

// GetReq retrieves the active API rate-limit snapshot.
type GetReq struct {
	g.Meta `path:"/apiRateLimit/get" method:"get" tags:"访问限速" summary:"获取访问限速策略"`
}

type GetRes struct {
	*model.ApiRateLimitSnapshot
}

// SaveReq replaces the editable API rate-limit policy snapshot.
type SaveReq struct {
	g.Meta `path:"/apiRateLimit/save" method:"post" tags:"访问限速" summary:"保存访问限速策略"`
	model.ApiRateLimitOverrides
}

type SaveRes struct {
	Revision uint64 `json:"revision"`
}
