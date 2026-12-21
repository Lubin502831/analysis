package parser

import (
	"strings"

	"fund-analysis/internal/store"
)

// rowsResult 规则解析结果
type rowsResult struct {
	Txns       []store.Transaction
	Confidence float64
	Owner      string
	TotalRows  int // 表头之后的有效数据行
	OKRows     int // 成功解析行
	FieldHit   int // 核心字段命中数(date + 金额类)
}

// parseRows 通用规则解析:任意来源的二维表格 → 流水
func parseRows(rows [][]string) *rowsResult {
	res := &rowsResult{}
	headerRow, colMap := detectHeader(rows, 40)
	if headerRow < 0 {
		return res
	}

	// 方向列兜底:关键词未命中时,用值集探测(数据值全为 收/付/出/进 类的列)
	if _, hasDir := firstColOf(colMap, "direction"); !hasDir {
		if c, ok := findDirectionByValues(rows, headerRow+1, headerRow+101, colMap); ok {
			colMap[c] = "direction"
		}
	}

	// 账户主体:优先取"交易户名/本方户名"列的高频非空值,其次表头上方杂行
	res.Owner = ownerFromColumn(rows, headerRow+1, headerRow+201, colMap)
	if res.Owner == "" {
		res.Owner = guessOwner(rows, headerRow)
	}

	// 核心字段评分:日期 + 任一金额表达
	hasAmount := false
	for _, f := range colMap {
		if f == "income" || f == "expense" || f == "amount" {
			hasAmount = true
		}
	}
	if _, ok := firstColOf(colMap, "date"); ok {
		res.FieldHit++
	}
	if hasAmount {
		res.FieldHit++
	}

	col := func(field string) (int, bool) { return firstColOf(colMap, field) }

	dateC, hasDate := col("date")
	timeC, hasTimeC := col("time")
	dirC, hasDir := col("direction")
	inC, hasIn := col("income")
	outC, hasOut := col("expense")
	amtC, hasAmt := col("amount")
	balC, hasBal := col("balance")
	nameC, hasName := col("counterName")
	acctC, hasAcct := col("counterAccount")
	bankC, hasBank := col("counterBank")
	ownC, hasOwn := col("ownAccount")
	refC, hasRef := col("ref")
	sumC, hasSum := col("summary")
	chanC, hasChan := col("channel")

	for i := headerRow + 1; i < len(rows); i++ {
		r := rows[i]
		get := func(idx int, ok bool) string {
			if !ok || idx >= len(r) {
				return ""
			}
			return strings.TrimSpace(ToHalfWidth(r[idx]))
		}
		// 行内没有任何数字(日期/金额必然含数字)→ 杂行,跳过
		if !HasDigit(strings.Join(r, "")) {
			continue
		}
		res.TotalRows++

		// 时间
		var tt, tok = ParseTime2(get(dateC, hasDate), get(timeC, hasTimeC))
		if !tok {
			continue
		}
		// 方向与金额
		dir, amount := "", 0.0
		switch {
		case hasIn || hasOut:
			if v, ok := CleanAmount(get(inC, hasIn)); ok && v != 0 {
				dir, amount = "in", v
			} else if v, ok := CleanAmount(get(outC, hasOut)); ok && v != 0 {
				dir, amount = "out", v
			} else {
				continue
			}
		case hasAmt:
			v, ok := CleanAmount(get(amtC, true))
			if !ok {
				continue
			}
			amount = v
			if hasDir {
				dir = ParseDirection(get(dirC, true))
			}
			if dir == "" && v > 0 {
				dir = "in" // 银行流水约定:正数=贷方(收入),负数=借方(支出)
			} else if dir == "" && v < 0 {
				dir = "out"
			}
			if dir == "out" && v < 0 {
				amount = -v
			}
		default:
			continue
		}

		t := store.Transaction{
			TradeTime:      tt,
			Direction:      dir,
			Amount:         amount,
			Balance:        parseAmountOrZero(get(balC, hasBal)),
			OwnAccount:     get(ownC, hasOwn),
			Ref:            get(refC, hasRef),
			CounterName:    get(nameC, hasName),
			CounterAccount: get(acctC, hasAcct),
			CounterBank:    get(bankC, hasBank),
			Summary:        get(sumC, hasSum),
			Channel:        get(chanC, hasChan),
			Raw:            strings.Join(r, " | "),
		}
		res.Txns = append(res.Txns, t)
		res.OKRows++
	}

	// 置信度 = 字段命中(60%) + 行成功率(40%)
	conf := float64(res.FieldHit) / 2.0 * 0.6
	if res.TotalRows > 0 {
		conf += float64(res.OKRows) / float64(res.TotalRows) * 0.4
	}
	res.Confidence = conf
	return res
}

func firstColOf(colMap map[int]string, field string) (int, bool) {
	for c, f := range colMap {
		if f == field {
			return c, true
		}
	}
	return 0, false
}

// ownerFromColumn 数据区"交易户名/本方户名"列高频非空值(≥30%行出现)作为账户主体
func ownerFromColumn(rows [][]string, start, end int, colMap map[int]string) string {
	c, ok := firstColOf(colMap, "ownerName")
	if !ok {
		return ""
	}
	freq := map[string]int{}
	total := 0
	for i := start; i < end && i < len(rows); i++ {
		if c >= len(rows[i]) {
			continue
		}
		v := strings.TrimSpace(ToHalfWidth(rows[i][c]))
		if v == "" || HasDigit(v) || isHeaderWord(v) {
			continue
		}
		freq[v]++
		total++
	}
	for name, n := range freq {
		if total > 0 && n*10 >= total*3 {
			return name
		}
	}
	return ""
}

func parseAmountOrZero(s string) float64 {
	v, ok := CleanAmount(s)
	if !ok {
		return 0
	}
	return v
}
