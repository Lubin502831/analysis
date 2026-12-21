package parser

import (
	"bytes"

	"github.com/xuri/excelize/v2"
)

// readExcel 解析 xlsx 为二维表格:自动选取行数最多的 Sheet(流水不一定在第一个页签)
func readExcel(data []byte) ([][]string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var best [][]string
	for _, name := range f.GetSheetList() {
		rows, err := f.GetRows(name)
		if err != nil {
			continue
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
