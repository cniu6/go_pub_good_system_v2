package sys

import (
	"context"
	"hotgo/api/admin/apiratelimit"
	"hotgo/internal/service"
)

var ApiRateLimit = cApiRateLimit{}

type cApiRateLimit struct{}

func (c *cApiRateLimit) Get(ctx context.Context, _ *apiratelimit.GetReq) (res *apiratelimit.GetRes, err error) {
	res = new(apiratelimit.GetRes)
	res.ApiRateLimitSnapshot, err = service.SysApiRateLimit().GetSnapshot(ctx)
	return
}

func (c *cApiRateLimit) Save(ctx context.Context, req *apiratelimit.SaveReq) (res *apiratelimit.SaveRes, err error) {
	if err = service.SysApiRateLimit().SaveSnapshot(ctx, &req.ApiRateLimitOverrides); err != nil {
		return
	}
	res = &apiratelimit.SaveRes{Revision: req.Revision + 1}
	return
}
