package parser

import (
	"bytes"
	"io"
	"regexp"
	"strings"

	pdf "github.com/ledongthuc/pdf"
)

var multiSpace = regexp.MustCompile(`\s{2,}`)

// readPDF 提取 PDF 纯文本并按多空格切列,还原为二维表格(供规则解析;失败走 AI 兜底)
func readPDF(data []byte) ([][]string, string, error) {
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", err
	}
	tr, err := r.GetPlainText()
	if err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, tr); err != nil {
		return nil, "", err
	}
	text := buf.String()

	var rows [][]string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cells := multiSpace.Split(line, -1)
		for i, c := range cells {
			cells[i] = strings.TrimSpace(c)
		}
		rows = append(rows, cells)
	}
	return rows, text, nil
}
