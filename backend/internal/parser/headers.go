package parser

import "strings"

// 逻辑字段名 → 表头关键词(包含匹配,越靠前优先级越高)。
// 覆盖:工农中建交等国有行、主要股份行、支付宝、微信、银联通道常见导出格式。
var fieldKeywords = map[string][]string{
	"date": {
		"交易日期", "转账日期", "记账日期", "发生日期", "交易日期时间", "交易时间", "发起时间",
		"付款时间", "创建时间", "成交时间", "日期", "时间", "transdate", "date",
	},
	"time": {"交易时分秒", "时分秒", "时刻"}, // 部分行日期与时间分列
	"direction": {
		"收/支", "收支标志", "收付标志", "收/付", "收支", "借贷标志", "借/贷", "资金方向",
		"收支方向", "借贷方向", "方向",
	},
	"income": {
		"收入金额", "收入(元)", "金额(收入)", "收入", "贷方发生额", "贷方金额", "存入金额", "转入金额",
	},
	"expense": {
		"支出金额", "支出(元)", "金额(支出)", "支出", "借方发生额", "借方金额", "取出金额", "转出金额",
	},
	"amount": {
		"交易金额", "发生金额", "转账金额", "金额(元)", "人民币金额", "金额", "amount",
	},
	"balance": {"账户余额", "可用余额", "联机余额", "交易余额", "余额(元)", "余额", "balance"},
	"ownerName": {
		"交易户名", "本方户名", "客户姓名", "账户名称", "账户名", "客户名称", "本方名称", "持卡人姓名",
	},
	"counterName": {
		"对方户名", "对方账户名", "对方名称", "交易对方", "收/付款人名称", "付款人名称", "收款人名称",
		"付款方名称", "收款方名称", "对手户名", "交易对手方", "对方姓名", "对手名称", "对方",
	},
	"counterAccount": {
		"对方账号", "对方账户", "对方卡号", "收/付款人账号", "付款人账号", "收款人账号", "付款方账号",
		"收款方账号", "对方账(卡)号", "对手账号", "对手账卡号", "对手账/卡号", "交易对手账号",
	},
	// 本方操作卡号/账号:多账户批量流水中区分每笔交易的主体卡。注意顺序在 counterAccount 之后,
	// "对方账号"类表头先被对手字段认领,剩余的裸"账号/卡号"才归本方
	"ref": {"交易流水号", "流水号", "凭证号", "交易流水", "参考号", "日志号"},
	"ownAccount": {
		"交易卡号", "交易账号", "本方账号", "本方卡号", "账户卡号", "客户账号", "银行卡号",
		"主账号", "卡号", "账号",
	},
	"counterBank": {
		"对方开户行", "对方行名", "对方银行", "收/付款人开户行", "付款行", "收款行", "对方网点", "开户行",
	},
	"summary": {
		"交易摘要", "摘要", "备注", "附言", "用途", "交易说明", "交易信息", "业务摘要", "传票摘要",
		"商品说明", "商品名称", "摘要说明", "交易类型", "业务类型", "备注信息",
	},
	"channel": {
		"交易渠道", "渠道", "交易方式", "支付方式", "交易场景", "业务渠道",
	},
}

// 表头识别:在前 maxScan 行里找命中逻辑字段最多的行。
// 返回表头行号(-1 未找到)及 列下标→逻辑字段 映射。
func detectHeader(rows [][]string, maxScan int) (int, map[int]string) {
	bestRow, bestScore := -1, 0
	bestMap := map[int]string{}
	for i := 0; i < len(rows) && i < maxScan; i++ {
		m, score := matchRow(rows[i])
		if score > bestScore {
			bestRow, bestScore, bestMap = i, score, m
		}
	}
	if bestScore < 3 { // 至少命中 3 个不同字段才认为是表头
		return -1, nil
	}
	return bestRow, bestMap
}

// matchRow 对单行做关键词匹配,一列只映射一个字段、一个字段只占一列
func matchRow(row []string) (map[int]string, int) {
	used := map[string]bool{}
	m := map[int]string{}
	for col, cell := range row {
		h := strings.TrimSpace(cell)
		if h == "" {
			continue
		}
		low := strings.ToLower(h)
		for _, field := range orderedFields {
			if used[field] {
				continue
			}
			hit := false
			for _, kw := range fieldKeywords[field] {
				if strings.Contains(low, strings.ToLower(kw)) {
					hit = true
					break
				}
			}
			if hit {
				m[col] = field
				used[field] = true
				break
			}
		}
	}
	return m, len(used)
}

// orderedFields 匹配顺序:决定同列命中多字段时的归属(如"金额(收入)"先试 income 再试 amount)
var orderedFields = []string{
	"date", "time", "income", "expense", "direction", "amount", "balance",
	"ownerName", "counterName", "counterAccount", "counterBank", "ownAccount", "ref", "summary", "channel",
}

// findDirectionByValues 值集探测兜底:数据区中某未映射列的非空值全部是已知收/付标志词,
// 且取值不超过 4 种 → 该列即方向列(对关键词库未覆盖的银行格式同样有效)
func findDirectionByValues(rows [][]string, start, end int, colMap map[int]string) (int, bool) {
	for c := 0; c < 48; c++ {
		if _, used := colMap[c]; used {
			continue
		}
		hits, nonEmpty := 0, 0
		uniq := map[string]bool{}
		for i := start; i < end && i < len(rows); i++ {
			if c >= len(rows[i]) {
				continue
			}
			v := strings.TrimSpace(ToHalfWidth(rows[i][c]))
			if v == "" {
				continue
			}
			nonEmpty++
			if d := ParseDirection(v); d != "" {
				hits++
				uniq[v] = true
			}
		}
		if nonEmpty >= 5 && hits == nonEmpty && len(uniq) <= 4 {
			return c, true
		}
	}
	return 0, false
}

// ownerPatterns 从文件前部杂行中提取账户主体户名
var ownerPatterns = []string{
	"账户名称", "账户名", "客户名称", "客户名", "户名", "账户主体", "持卡人", "用户名",
}

// guessOwner 从表头上方的杂行中提取账户主体("户名:xxx"类信息行)
func guessOwner(rows [][]string, headerRow int) string {
	for i := 0; i < len(rows) && i < headerRow; i++ {
		line := strings.Join(rows[i], " ")
		for _, p := range ownerPatterns {
			idx := strings.Index(line, p)
			if idx < 0 {
				continue
			}
			rest := line[idx+len(p):]
			rest = strings.TrimLeft(rest, " :::\t")
			name := rest
			if j := strings.IndexAny(rest, " \t,，;；|/"); j > 0 {
				name = rest[:j]
			}
			name = strings.TrimSpace(name)
			// 排除表头词误报(如"交易证件号码")与含数字的杂值
			if len(name) >= 2 && len(name) <= 30 && !HasDigit(name) && !isHeaderWord(name) {
				return name
			}
		}
	}
	return ""
}

// isHeaderWord 形似表头的词(含这些字样的一般不是人名)
func isHeaderWord(s string) bool {
	for _, w := range []string{"号码", "标志", "时间", "金额", "户名", "日期", "余额", "账卡", "流水"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}
