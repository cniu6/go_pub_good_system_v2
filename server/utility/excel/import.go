package excel

import (
	"bytes"
	"io"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/xuri/excelize/v2"
)

// ImportLimits 限制导入工作簿的压缩包大小、工作表数量和单元格总量，避免异常文件耗尽内存。
type ImportLimits struct {
	// MaxCompressedBytes 限制读入的压缩文件大小。
	MaxCompressedBytes int64
	// MaxUncompressedBytes 传给 excelize 的解压上限。
	MaxUncompressedBytes int64
	// MaxSheets 限制工作表数量。
	MaxSheets int
	// MaxRows 限制每个工作表的行数。
	MaxRows int
	// MaxColumns 限制每行的列数。
	MaxColumns int
	// MaxCells 限制所有工作表的单元格总数。
	MaxCells int
}

// DefaultImportLimits 返回常规导入的保守默认值。
func DefaultImportLimits() ImportLimits {
	return ImportLimits{
		MaxCompressedBytes:   16 << 20,
		MaxUncompressedBytes: 64 << 20,
		MaxSheets:            20,
		MaxRows:              10000,
		MaxColumns:           200,
		MaxCells:             200000,
	}
}

// ImportSheet 表示一个导入工作表及其行数据。
type ImportSheet struct {
	Sheet string
	Rows  [][]string
}

// ReadSheets 按限制读取工作簿中的所有工作表。
// 使用 readLimited 限制压缩输入，excelize 流式读取行，并在读取时累计单元格数量。
func ReadSheets(r io.Reader, limits ImportLimits) ([]*ImportSheet, error) {
	if limits.MaxCompressedBytes <= 0 || limits.MaxUncompressedBytes <= 0 ||
		limits.MaxSheets <= 0 || limits.MaxRows <= 0 || limits.MaxColumns <= 0 || limits.MaxCells <= 0 {
		return nil, gerror.New("导入限制参数不合法")
	}
	data, err := readLimited(r, limits.MaxCompressedBytes)
	if err != nil {
		return nil, err
	}
	file, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{
		UnzipSizeLimit: limits.MaxUncompressedBytes,
	})
	if err != nil {
		return nil, gerror.Wrap(err, "读取Excel文件失败")
	}
	defer file.Close()

	sheets := file.GetSheetList()
	if len(sheets) > limits.MaxSheets {
		return nil, gerror.Newf("Excel工作表数量超过限制，最多允许%d个", limits.MaxSheets)
	}

	result := make([]*ImportSheet, 0, len(sheets))
	totalCells := 0
	for _, sheet := range sheets {
		rows, err := file.Rows(sheet)
		if err != nil {
			return nil, gerror.Wrap(err, "读取Excel工作表失败")
		}
		item := &ImportSheet{Sheet: sheet}
		for rows.Next() {
			if len(item.Rows) >= limits.MaxRows {
				rows.Close()
				return nil, gerror.Newf("Excel行数超过限制，每个工作表最多允许%d行", limits.MaxRows)
			}
			cols, err := rows.Columns()
			if err != nil {
				rows.Close()
				return nil, gerror.Wrap(err, "读取Excel行失败")
			}
			if len(cols) > limits.MaxColumns {
				rows.Close()
				return nil, gerror.Newf("Excel列数超过限制，每行最多允许%d列", limits.MaxColumns)
			}
			totalCells += len(cols)
			if totalCells > limits.MaxCells {
				rows.Close()
				return nil, gerror.Newf("Excel单元格数量超过限制，最多允许%d个", limits.MaxCells)
			}
			item.Rows = append(item.Rows, cols)
		}
		if err := rows.Error(); err != nil {
			rows.Close()
			return nil, gerror.Wrap(err, "读取Excel行失败")
		}
		if err := rows.Close(); err != nil {
			return nil, gerror.Wrap(err, "关闭Excel行读取器失败")
		}
		result = append(result, item)
	}
	return result, nil
}

// readLimited 读取并校验压缩输入大小。
func readLimited(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, gerror.Wrap(err, "读取上传文件失败")
	}
	if int64(len(data)) > max {
		return nil, gerror.Newf("上传文件超过限制，最多允许%d字节", max)
	}
	return data, nil
}
