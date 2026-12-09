// Package service
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE

package service

import (
	"context"
	"io"

	"hotgo/addons/hgexample/model/input/sysin"
)

type (
	ISysComp interface {
		// ImportExcel 读取并限制Excel导入内容
		ImportExcel(ctx context.Context, r io.Reader) (res *sysin.ImportExcelModel, err error)
	}
)

var (
	localSysComp ISysComp
)

func SysComp() ISysComp {
	if localSysComp == nil {
		panic("implement not found for interface ISysComp, forgot register?")
	}
	return localSysComp
}

func RegisterSysComp(i ISysComp) {
	localSysComp = i
}
