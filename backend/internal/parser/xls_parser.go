package parser

import (
	"bytes"
	"strings"

	xls "github.com/shakinm/xlsReader/xls"
)

// readXLS 解析旧版二进制 .xls(OLE2/BIFF)为二维表格:取行数最多的 Sheet。
// 使用 xlsReader 按真实列号对齐单元格(空列占位),避免行间错位。
func readXLS(data []byte) ([][]string, error) {
	wb, err := xls.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var best [][]string
	for i := 0; i < wb.GetNumberSheets(); i++ {
		sh, err := wb.GetSheet(i)
		if err != nil || sh == nil {
			continue
		}
		var rows [][]string
		for _, row := range sh.GetRows() {
			if row == nil {
				continue
			}
			cols := row.GetCols()
			if len(cols) == 0 {
				continue
			}
			cells := make([]string, len(cols))
			for c, cd := range cols {
				if cd == nil {
					continue
				}
				cells[c] = strings.Trim(cd.GetString(), "\t")
			}
			rows = append(rows, cells)
		}
		if len(rows) > len(best) {
			best = rows
		}
	}
	if best == nil {
		best = [][]string{}
	}
	return best, nil
}
