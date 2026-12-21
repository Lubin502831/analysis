package parser

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"fund-analysis/internal/store"
)

// Result 单文件解析结果
type Result struct {
	Txns       []store.Transaction
	Confidence float64
	Method     string // rule / ai
	Owner      string
	TimeRange  string
	Message    string
}

// sniffRows 按扩展名+内容嗅探,把文件还原为二维表格(供 Parse 与调试共用)
func sniffRows(filename string, data []byte) ([][]string, string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	var rows [][]string
	var rawText string
	var err error

	switch ext {
	case ".csv", ".txt":
		rows, err = readCSV(strings.NewReader(string(data)))
		rawText = decodeText(data)
	case ".xlsx":
		rows, err = readExcel(data)
	case ".xls":
		// .xls 可能是真 BIFF,也可能是 HTML 表格伪装(部分网银导出)
		if isHTMLBytes(data) {
			rows, err = readHTMLTable(data)
			rawText = decodeText(data)
		} else {
			rows, err = readXLS(data)
		}
	case ".pdf":
		rows, rawText, err = readPDF(data)
	default:
		// 未知扩展名:按内容嗅探(HTML 表格 / zip+xlsx / 二进制 xls / 纯文本)
		switch {
		case isHTMLBytes(data):
			rows, err = readHTMLTable(data)
			rawText = decodeText(data)
		case isZipBytes(data):
			rows, err = readExcel(data)
		case isOLE2Bytes(data):
			rows, err = readXLS(data)
		default:
			rows, err = readCSV(strings.NewReader(string(data)))
			rawText = decodeText(data)
		}
	}
	return rows, rawText, err
}

// Parse 解析任意流水文件:规则解析优先,置信度不足时 AI 兜底
func Parse(filename string, data []byte, fb *AIFallback) (*Result, error) {
	res := &Result{Method: "rule"}

	rows, rawText, err := sniffRows(filename, data)
	if err != nil {
		return nil, fmt.Errorf("读取文件失败: %w", err)
	}

	rr := parseRows(rows)
	res.Txns = rr.Txns
	res.Owner = rr.Owner
	res.Confidence = rr.Confidence

	needAI := rr.FieldHit < 2 || rr.OKRows < 3 || rr.Confidence < 0.45
	if needAI && fb != nil && rawText != "" {
		aiTxns, aiErr := fb.ParseText(rawText, fb.OnProgress)
		if aiErr == nil && len(aiTxns) > len(rr.Txns) {
			res.Txns = aiTxns
			res.Method = "ai"
			res.Confidence = 0.75
			res.Message = fmt.Sprintf("规则解析置信度低(%.0f%%),已使用 AI 兜底解析,请人工核验", rr.Confidence*100)
		} else if rr.OKRows == 0 {
			if aiErr != nil {
				return nil, fmt.Errorf("规则与 AI 解析均失败:%v", aiErr)
			}
			return nil, fmt.Errorf("未能识别出流水数据,请确认文件为账单/流水导出件")
		}
	}

	if len(res.Txns) == 0 {
		return nil, fmt.Errorf("未能识别出流水数据,请确认文件为账单/流水导出件")
	}

	// 时间范围与主体补全
	sort.Slice(res.Txns, func(i, j int) bool { return res.Txns[i].TradeTime.Before(res.Txns[j].TradeTime) })
	res.TimeRange = FmtRange(res.Txns[0].TradeTime, res.Txns[len(res.Txns)-1].TradeTime)
	// 户主列无值时,用主卡号(占比≥50%的本方账户)兜底,便于按人/卡分组
	if res.Owner == "" {
		if main := mainOwnAccount(res.Txns); main != "" {
			tail := main
			if len(tail) > 4 {
				tail = tail[len(tail)-4:]
			}
			res.Owner = "卡主(尾号" + tail + ")"
		}
	}
	return res, nil
}

// mainOwnAccount 统计本方账户众数,占比过半才认定为主卡
func mainOwnAccount(txns []store.Transaction) string {
	freq := map[string]int{}
	total := 0
	for i := range txns {
		a := strings.TrimSpace(txns[i].OwnAccount)
		if a == "" {
			continue
		}
		freq[a]++
		total++
	}
	for a, n := range freq {
		if n*2 >= total {
			return a
		}
	}
	return ""
}
