package excel

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func newTestWorkbook(t *testing.T, sheets map[string][][]string) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	first := true
	for name, rows := range sheets {
		if first {
			if err := f.SetSheetName("Sheet1", name); err != nil {
				t.Fatal(err)
			}
			first = false
		} else {
			if _, err := f.NewSheet(name); err != nil {
				t.Fatal(err)
			}
		}
		for r, row := range rows {
			cell, err := excelize.CoordinatesToCellName(1, r+1)
			if err != nil {
				t.Fatal(err)
			}
			values := make([]interface{}, len(row))
			for i, v := range row {
				values[i] = v
			}
			if err := f.SetSheetRow(name, cell, &values); err != nil {
				t.Fatal(err)
			}
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadSheetsNormal(t *testing.T) {
	data := newTestWorkbook(t, map[string][][]string{
		"Data": {{"name", "age"}, {"alice", "20"}},
	})
	limits := DefaultImportLimits()
	limits.MaxUncompressedBytes = 1 << 20

	sheets, err := ReadSheets(bytes.NewReader(data), limits)
	if err != nil {
		t.Fatal(err)
	}
	if len(sheets) != 1 || sheets[0].Sheet != "Data" {
		t.Fatalf("unexpected sheets: %+v", sheets)
	}
	if len(sheets[0].Rows) != 2 || sheets[0].Rows[1][0] != "alice" {
		t.Fatalf("unexpected rows: %+v", sheets[0].Rows)
	}
}

func TestReadSheetsEnforcesLimits(t *testing.T) {
	data := newTestWorkbook(t, map[string][][]string{
		"Data": {{"a", "b"}, {"c", "d"}},
	})
	limits := DefaultImportLimits()
	limits.MaxUncompressedBytes = 1 << 20

	cases := []struct {
		name   string
		change func(*ImportLimits)
		want   string
	}{
		{"bytes", func(l *ImportLimits) { l.MaxCompressedBytes = 10 }, "上传文件超过限制"},
		{"uncompressed-bytes", func(l *ImportLimits) { l.MaxUncompressedBytes = 100 }, "读取Excel文件失败"},
		{"sheets", func(l *ImportLimits) { l.MaxSheets = 0 }, "导入限制参数不合法"},
		{"rows", func(l *ImportLimits) { l.MaxRows = 1 }, "Excel行数超过限制"},
		{"columns", func(l *ImportLimits) { l.MaxColumns = 1 }, "Excel列数超过限制"},
		{"cells", func(l *ImportLimits) { l.MaxCells = 3 }, "Excel单元格数量超过限制"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lim := limits
			c.change(&lim)
			_, err := ReadSheets(bytes.NewReader(data), lim)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}
