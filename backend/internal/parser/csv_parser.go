package parser

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// decodeText 自动识别编码并解码为 UTF-8:UTF-8/GBK/GB18030/UTF-16(BOM)
func decodeText(data []byte) string {
	// BOM 检测
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}): // UTF-16LE
		return decodeUTF16(data[2:], true)
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}): // UTF-16BE
		return decodeUTF16(data[2:], false)
	}
	if utf8.Valid(data) {
		return string(data)
	}
	// 国内银行导出 CSV 常见 GBK/GB18030
	if out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data); err == nil {
		return string(out)
	}
	return string(data)
}

func decodeUTF16(data []byte, little bool) string {
	u16 := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		if little {
			u16 = append(u16, uint16(data[i])|uint16(data[i+1])<<8)
		} else {
			u16 = append(u16, uint16(data[i])<<8|uint16(data[i+1]))
		}
	}
	return string(utf16.Decode(u16))
}

// detectDelimiter 分隔符检测:只统计"引号外"的分隔符(银行导出常见 "字段值\t" 形式,
// 字段内 \t 数量会超过字段间逗号导致误判),并仅扫描前若干行避免大文件全量计数
func detectDelimiter(text string) rune {
	scan := text
	if idx := strings.LastIndex(scan[:min(400000, len(scan))], "\n"); len(scan) > 400000 && idx > 0 {
		scan = scan[:idx]
	}
	comma, tab, semi := 0, 0, 0
	inQuote := false
	for _, r := range scan {
		switch r {
		case '"':
			inQuote = !inQuote
		case ',':
			if !inQuote {
				comma++
			}
		case '\t':
			if !inQuote {
				tab++
			}
		case ';':
			if !inQuote {
				semi++
			}
		}
	}
	if comma == 0 && tab == 0 && semi == 0 {
		return ','
	}
	if tab > comma && tab > semi {
		return '\t'
	}
	if semi > comma && semi > tab {
		return ';'
	}
	return ','
}


// readCSV 解析 CSV/TXT 文本为二维表格
func readCSV(r io.Reader) ([][]string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	text := decodeText(data)
	sep := detectDelimiter(text)
	cr := csv.NewReader(strings.NewReader(text))
	cr.Comma = sep
	cr.LazyQuotes = true
	cr.FieldsPerRecord = -1 // 各行列数可不同
	return cr.ReadAll()
}

// jsonNumber.Marshal 兼容:AI 返回的金额可能是字符串或数字
func jsonFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		return CleanAmount(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f, true
		}
	}
	return 0, false
}

// DecodeText 导出编码自动识别解码(预览原件用)
func DecodeText(data []byte) string { return decodeText(data) }
