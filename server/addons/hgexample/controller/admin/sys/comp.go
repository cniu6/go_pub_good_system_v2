// Package sys
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sys

import (
	"context"

	"github.com/gogf/gf/v2/errors/gerror"
	"hotgo/addons/hgexample/api/admin/comp"
	"hotgo/addons/hgexample/service"
	"hotgo/utility/excel"
)

var (
	Comp = cComp{}
)

type cComp struct{}

// ImportExcel 导入Excel
func (c *cComp) ImportExcel(ctx context.Context, req *comp.ImportExcelReq) (res *comp.ImportExcelRes, err error) {
	if req.File == nil || req.File.FileHeader == nil {
		err = gerror.New("上传文件不能为空")
		return
	}
	if req.File.Size > excel.DefaultImportLimits().MaxCompressedBytes {
		err = gerror.Newf("上传文件超过限制，最多允许%d字节", excel.DefaultImportLimits().MaxCompressedBytes)
		return
	}

	file, err := req.File.Open()
	if err != nil {
		return
	}
	defer file.Close()

	data, err := service.SysComp().ImportExcel(ctx, file)
	if err != nil {
		return
	}

	res = new(comp.ImportExcelRes)
	for _, sheet := range data.Sheets {
		res.Sheets = append(res.Sheets, &comp.ImportExcelSheet{
			Sheet: sheet.Sheet,
			Rows:  sheet.Rows,
		})
	}
	return
}
