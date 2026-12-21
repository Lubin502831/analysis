package parser

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// CleanAmount 清洗金额字符串:去货币符/千分位/全角字符,支持括号负数。失败返回 false。
func CleanAmount(s string) (float64, bool) {
	s = ToHalfWidth(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "¥", "")
	s = strings.ReplaceAll(s, "￥", "")
	s = strings.ReplaceAll(s, "$", "")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, ", ", "")
	s = strings.ReplaceAll(s, "元", "")
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg = true
		s = s[1 : len(s)-1]
	}
	if s == "" || s == "-" || s == "+" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		v = -v
	}
	return v, true
}

// timeLayouts 常见流水时间格式
var timeLayouts = []string{
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02 15:04",
	"2006/01/02",
	"2006.01.02 15:04:05",
	"2006.01.02 15:04",
	"2006.01.02",
	"2006年01月02日 15:04:05",
	"2006年01月02日 15:04",
	"2006年01月02日",
	"20060102150405",
	"200601021504",
	"20060102",
}

// excelEpoch Excel 日期序列起点(1900 日期系统)
var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.Local)

// ParseTime 解析时间字符串,支持 Excel 序列数(数字 2 万~9 万)
func ParseTime(s string) (time.Time, bool) {
	s = ToHalfWidth(strings.TrimSpace(s))
	if s == "" {
		return time.Time{}, false
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		if v > 20000 && v < 90000 {
			return excelEpoch.Add(time.Duration(v * float64(24) * float64(time.Hour))), true
		}
		return time.Time{}, false
	}
	for _, l := range timeLayouts {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ParseTime2 拼接日期列+时间列解析
func ParseTime2(dateStr, timeStr string) (time.Time, bool) {
	dateStr = ToHalfWidth(strings.TrimSpace(dateStr))
	timeStr = ToHalfWidth(strings.TrimSpace(timeStr))
	if timeStr == "" {
		return ParseTime(dateStr)
	}
	// 规范时间为 HH:MM[:SS]
	parts := strings.Split(timeStr, ":")
	if len(parts) >= 2 {
		hh, e1 := strconv.Atoi(parts[0])
		mm, e2 := strconv.Atoi(parts[1])
		ss := 0
		if len(parts) >= 3 {
			if p, err := strconv.Atoi(strings.SplitN(parts[2], ".", 2)[0]); err == nil {
				ss = p
			}
		}
		if e1 == nil && e2 == nil && hh >= 0 && hh < 24 && mm >= 0 && mm < 60 {
			layouts := []string{
				"2006-01-02", "2006/01/02", "2006.01.02", "2006年01月02日", "20060102",
			}
			for _, l := range layouts {
				if d, err := time.ParseInLocation(l, dateStr, time.Local); err == nil {
					return time.Date(d.Year(), d.Month(), d.Day(), hh, mm, ss, 0, time.Local), true
				}
			}
		}
	}
	return ParseTime(dateStr + " " + timeStr)
}

// directionValues 收/支标志取值映射
var directionValues = map[string]string{
	// 收入
	"收": "in", "收入": "in", "入": "in", "转入": "in", "贷": "in", "贷方": "in",
	"存入": "in", "存": "in", "i": "in", "income": "in", "贷方发生": "in", "退款": "in",
	"进": "in", "收入方向": "in",
	// 支出
	"支": "out", "支出": "out", "出": "out", "转出": "out", "借": "out", "借方": "out",
	"取出": "out", "取": "out", "o": "out", "消费": "out", "借方发生": "out",
	"付": "out", "付出": "out",
}

// ParseDirection 解析收/支标志列取值;中性值(如微信"/"、支付宝"不计收支")返回 ""。
// 文件里的写法五花八门,认不出的再看里面有没有"收/支/借"字
func ParseDirection(s string) string {
	if dir := ExactDirection(s); dir != "" {
		return dir
	}
	s = ToHalfWidth(strings.TrimSpace(s))
	if strings.Contains(s, "收") && !strings.Contains(s, "支") {
		return "in"
	}
	if strings.Contains(s, "支") || strings.Contains(s, "借") {
		return "out"
	}
	return ""
}

// ExactDirection 只认明确的收支写法:in/out,或 收、支、收入、支出、贷、借 等常见取值(不分大小写、全半角)。
// 认不出返回 ""。
//
// 主程序直接提供的流水是结构化数据,只应该用它:认不出的写法让调用方报出来,
// 好过按"含借字算支出"去猜,把收支记反。
func ExactDirection(s string) string {
	s = ToHalfWidth(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, "。")
	if s == "" {
		return ""
	}
	if v, ok := directionValues[s]; ok {
		return v
	}
	low := strings.ToLower(s)
	if low == "in" || low == "out" {
		return low
	}
	return directionValues[low]
}

// ToHalfWidth 全角转半角(金额/时间列常见全角字符)
func ToHalfWidth(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == 0x3000: // 全角空格
			b.WriteRune(' ')
		case r >= 0xFF01 && r <= 0xFF5E: // ！~ ～
			b.WriteRune(r - 0xFEE0)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// HasDigit 判断是否含数字(过滤杂行用)
func HasDigit(s string) bool {
	for _, r := range s {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// FmtRange 生成时间范围描述
func FmtRange(start, end time.Time) string {
	if start.IsZero() || end.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s ~ %s", start.Format("2006-01-02"), end.Format("2006-01-02"))
}
