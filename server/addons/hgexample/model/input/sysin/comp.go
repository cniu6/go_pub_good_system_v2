// Package sysin
// @Link  https://github.com/bufanyun/hotgo
// @Copyright  Copyright (c) 2023 HotGo CLI
// @Author  Ms <133814250@qq.com>
// @License  https://github.com/bufanyun/hotgo/blob/master/LICENSE
package sysin

// ImportExcelSheet Excel导入工作表数据
type ImportExcelSheet struct {
	Sheet string     `json:"sheet" dc:"工作表"`
	Rows  [][]string `json:"rows" dc:"行数据"`
}

// ImportExcelModel Excel导入结果
type ImportExcelModel struct {
	Sheets []*ImportExcelSheet `json:"sheets" dc:"工作表"`
}
