// Package sys
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sys

import (
	"context"
	"io"

	"hotgo/addons/hgexample/model/input/sysin"
	"hotgo/addons/hgexample/service"
	"hotgo/utility/excel"
)

type sSysComp struct{}

func NewSysComp() *sSysComp {
	return &sSysComp{}
}

func init() {
	service.RegisterSysComp(NewSysComp())
}

// ImportExcel 读取并限制Excel导入内容
func (s *sSysComp) ImportExcel(ctx context.Context, r io.Reader) (res *sysin.ImportExcelModel, err error) {
	sheets, err := excel.ReadSheets(r, excel.DefaultImportLimits())
	if err != nil {
		return nil, err
	}

	res = new(sysin.ImportExcelModel)
	for _, sheet := range sheets {
		res.Sheets = append(res.Sheets, &sysin.ImportExcelSheet{
			Sheet: sheet.Sheet,
			Rows:  sheet.Rows,
		})
	}
	return
}
