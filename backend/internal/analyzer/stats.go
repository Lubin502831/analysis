package analyzer

import (
	"fmt"
	"sort"
	"strings"

	"fund-analysis/internal/store"
)

// Stats 公安实战资金统计指标(全部由程序精确计算,供图表与 AI 研判引用)
type Stats struct {
	// 基础概况
	TotalIn     float64 `json:"total_in"`
	TotalOut    float64 `json:"total_out"`
	InCount     int     `json:"in_count"`
	OutCount    int     `json:"out_count"`
	TotalCount  int     `json:"total_count"`
	Net         float64 `json:"net"`
	StartTime   string  `json:"start_time"`
	EndTime     string  `json:"end_time"`
	Days        int     `json:"days"`
	AvgDailyIn  float64 `json:"avg_daily_in"`
	AvgDailyOut float64 `json:"avg_daily_out"`
	EndBalance  float64 `json:"end_balance"`
	MaxBalance  float64 `json:"max_balance"`
	MinBalance  float64 `json:"min_balance"`

	// 时段特征
	NightCount      int         `json:"night_count"` // 22:00-06:00 笔数
	NightAmount     float64     `json:"night_amount"`
	NightCountRatio float64     `json:"night_count_ratio"` // 0~1
	Hourly          []HourStat  `json:"hourly"`            // 24 桶
	Monthly         []MonthStat `json:"monthly"`

	// 可疑模式
	FastFlows    []FastFlow          `json:"fast_flows"`    // 快进快出配对
	FastFlowSum  float64             `json:"fast_flow_sum"` // 快进快出涉及转入总额
	EvadeTxns    []store.Transaction `json:"evade_txns"`    // 规避性金额
	RoundRatio   float64             `json:"round_ratio"`   // 整百整数金额占比
	KeywordHits  []KeywordHit        `json:"keyword_hits"`
	SameNameTxns []store.Transaction `json:"same_name_txns"` // 与户主同名互转

	// 对手方
	Counterparts        []CounterStat `json:"counterparts"`          // 按总金额 TOP
	CounterTopByCount   []CounterStat `json:"counter_top_by_count"`  // 对手按笔数 TOP10
	AccountSummary      []AccountStat `json:"account_summary"`       // 本方各账户(卡号)概览
	CounterpartsByCount []CounterStat `json:"counterparts_by_count"` // 按交易笔数 TOP
	InCounterN          int           `json:"in_counter_n"`
	OutCounterN         int           `json:"out_counter_n"`
	ScatterIn           bool          `json:"scatter_in"`      // 分散转入集中转出特征
	ConcentrateOut      bool          `json:"concentrate_out"` // 集中转入分散转出特征

	// 大额交易
	TopIn  []store.Transaction `json:"top_in"`
	TopOut []store.Transaction `json:"top_out"`
	MaxIn  TxnBrief            `json:"max_in"`
	MaxOut TxnBrief            `json:"max_out"`

	// 数据清洗(开关开启时的剔除说明)
	CleanRemovals []Removal `json:"clean_removals"`
	CleanNote     string    `json:"clean_note"`

	// 原始
	Owner string `json:"owner"`
}

// HourStat 24 小时分布桶
type HourStat struct {
	Hour   int     `json:"hour"`
	Count  int     `json:"count"`
	InAmt  float64 `json:"in_amt"`
	OutAmt float64 `json:"out_amt"`
}

// MonthStat 月度收支
type MonthStat struct {
	Month  string  `json:"month"`
	InAmt  float64 `json:"in_amt"`
	OutAmt float64 `json:"out_amt"`
	Count  int     `json:"count"`
}

// CounterStat 对手方画像
type CounterStat struct {
	noCounter bool `json:"-"` // 现金类(无对手信息)聚合桶标记
	Name     string  `json:"name"`
	Account  string  `json:"account"`
	InCount  int     `json:"in_count"`
	OutCount int     `json:"out_count"`
	InAmt    float64 `json:"in_amt"`
	OutAmt   float64 `json:"out_amt"`
}

// AccountStat 本方账户(卡号)概览
type AccountStat struct {
	Account string  `json:"account"`
	Count   int     `json:"count"`
	InAmt   float64 `json:"in_amt"`
	OutAmt  float64 `json:"out_amt"`
	Net     float64 `json:"net"`
}

// FastFlow 快进快出配对
type FastFlow struct {
	In         TxnBrief `json:"in"`
	Out        TxnBrief `json:"out"`
	GapMinutes float64  `json:"gap_minutes"`
}

// TxnBrief 交易摘要(报告/研判注入用,避免 Raw 噪音)
type TxnBrief struct {
	Time      string  `json:"time"`
	Direction string  `json:"direction"`
	Amount    float64 `json:"amount"`
	Counter   string  `json:"counter"`
	Summary   string  `json:"summary"`
}

// KeywordHit 黑话/敏感词命中
type KeywordHit struct {
	Keyword string     `json:"keyword"`
	Count   int        `json:"count"`
	Amount  float64    `json:"amount"`
	Txns    []TxnBrief `json:"txns"`
}

// 黑话词库:涉赌、涉诈、跑分、虚拟币等典型特征词
var crimeKeywords = []string{
	"赌博", "博彩", "澳门", "威尼斯人", "金沙", "太阳城", "皇冠", "威廉希尔", "bet",
	"彩票", "六合彩", "时时彩", "福利彩", "六合", "足彩", "竞彩",
	"USDT", "泰达", "虚拟币", "数字货币", "比特币", "以太坊", "okex", "币安",
	"跑分", "水房", "水鱼", "接单", "码商", "四件套", "银行卡四件套",
	"代付", "刷单", "返利", "佣金", "点赞", "垫付",
	"洗钱", "黑钱", "洗白", "漂白",
	"客服", "上分", "下分", "分红", "押注", "投注", "买分", "卖分",
	"贷款", "办理额度", "包装", "社保卡", "公积金提现",
}

// Analyze 计算全部实战指标
// Analyze 计算全部实战指标;fastFlowMinutes 为快进快出配对时间窗(分钟),<=0 时取 60
func Analyze(txns []store.Transaction, owner string, fastFlowMinutes int) *Stats {
	if fastFlowMinutes <= 0 {
		fastFlowMinutes = 60
	}
	s := &Stats{Owner: owner}
	if len(txns) == 0 {
		return s
	}
	// txns 需时间升序;入库即有序(ORDER BY trade_time),有序时免整份拷贝重排
	sorted := txns
	if !sort.SliceIsSorted(txns, func(i, j int) bool { return txns[i].TradeTime.Before(txns[j].TradeTime) }) {
		sorted = make([]store.Transaction, len(txns))
		copy(sorted, txns)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].TradeTime.Before(sorted[j].TradeTime) })
	}

	s.StartTime = sorted[0].TradeTime.Format("2006-01-02")
	s.EndTime = sorted[len(sorted)-1].TradeTime.Format("2006-01-02")
	days := int(sorted[len(sorted)-1].TradeTime.Sub(sorted[0].TradeTime).Hours()/24) + 1
	s.Days = days

	hourly := make([]HourStat, 24)
	for i := range hourly {
		hourly[i].Hour = i
	}
	monthMap := map[string]*MonthStat{}
	counterMap := map[string]*CounterStat{}
	roundCount := 0
	balanceSet := false

	for i := range sorted {
		t := &sorted[i]
		s.TotalCount++
		if t.Amount > 0 && t.Amount >= 100 && t.Amount == float64(int64(t.Amount)) && int64(t.Amount)%100 == 0 {
			roundCount++
		}
		h := t.TradeTime.Hour()
		hourly[h].Count++
		if t.Direction == "in" {
			s.TotalIn += t.Amount
			s.InCount++
			hourly[h].InAmt += t.Amount
		} else {
			s.TotalOut += t.Amount
			s.OutCount++
			hourly[h].OutAmt += t.Amount
		}
		if h >= 22 || h < 6 {
			s.NightCount++
			s.NightAmount += t.Amount
		}
		mk := t.TradeTime.Format("2006-01")
		ms := monthMap[mk]
		if ms == nil {
			ms = &MonthStat{Month: mk}
			monthMap[mk] = ms
		}
		ms.Count++
		if t.Direction == "in" {
			ms.InAmt += t.Amount
		} else {
			ms.OutAmt += t.Amount
		}
		// 对手方聚合(以 户名+账号 为主键);现金类无对手信息统一归入单桶,
		// 不再逐笔生成唯一键(百万笔时 map 膨胀 + 三次全量排序是统计热点)
		key := t.CounterName + "|" + t.CounterAccount
		if strings.TrimSpace(key) == "|" {
			key = "|"
		}
		cs := counterMap[key]
		if cs == nil {
			cs = &CounterStat{Name: t.CounterName, Account: t.CounterAccount, noCounter: strings.TrimSpace(key) == "|"}
			counterMap[key] = cs
		}
		if t.Direction == "in" {
			cs.InCount++
			cs.InAmt += t.Amount
		} else {
			cs.OutCount++
			cs.OutAmt += t.Amount
		}
		// 余额曲线
		if t.Balance != 0 {
			if !balanceSet {
				s.MaxBalance, s.MinBalance = t.Balance, t.Balance
				balanceSet = true
			}
			s.EndBalance = t.Balance
			if t.Balance > s.MaxBalance {
				s.MaxBalance = t.Balance
			}
			if t.Balance < s.MinBalance {
				s.MinBalance = t.Balance
			}
		}
		// 同名互转(与账户主体同名;封顶 200 条,仅作研判样例)
		if owner != "" && t.CounterName != "" && len(s.SameNameTxns) < 200 && strings.Contains(t.CounterName, owner) {
			s.SameNameTxns = append(s.SameNameTxns, *t)
		}
	}
	s.Hourly = hourly
	for _, m := range monthMap {
		s.Monthly = append(s.Monthly, *m)
	}
	sort.Slice(s.Monthly, func(i, j int) bool { return s.Monthly[i].Month < s.Monthly[j].Month })

	s.Net = s.TotalIn - s.TotalOut
	s.AvgDailyIn = s.TotalIn / float64(days)
	s.AvgDailyOut = s.TotalOut / float64(days)
	if s.TotalCount > 0 {
		s.NightCountRatio = float64(s.NightCount) / float64(s.TotalCount)
		s.RoundRatio = float64(roundCount) / float64(s.TotalCount)
	}

	// 对手统计:单份切片复用,先按流水额排出 TOP20,再复用同一切片按笔数排 TOP10
	// (旧实现对全量对手做三次拷贝+排序,百万笔现金键时是统计热点)
	all := make([]CounterStat, 0, len(counterMap))
	for _, cs := range counterMap {
		if cs.noCounter {
			continue // 现金桶不计入对手数与榜单
		}
		all = append(all, *cs)
		if cs.InCount > 0 {
			s.InCounterN++
		}
		if cs.OutCount > 0 {
			s.OutCounterN++
		}
	}
	sort.Slice(all, func(i, j int) bool {
		a := all[i].InAmt + all[i].OutAmt
		b := all[j].InAmt + all[j].OutAmt
		if a != b {
			return a > b
		}
		return all[i].InCount+all[i].OutCount > all[j].InCount+all[j].OutCount
	})
	if len(all) > 20 {
		s.Counterparts = append(s.Counterparts, all[:20]...)
	} else {
		s.Counterparts = append(s.Counterparts, all...)
	}
	s.CounterTopByCount = append(s.CounterTopByCount, all...) // 复用,下面按笔数重排
	sort.SliceStable(s.CounterTopByCount, func(i, j int) bool {
		return s.CounterTopByCount[i].InCount+s.CounterTopByCount[i].OutCount > s.CounterTopByCount[j].InCount+s.CounterTopByCount[j].OutCount
	})
	if len(s.CounterTopByCount) > 10 {
		s.CounterTopByCount = s.CounterTopByCount[:10]
	}
	s.CounterpartsByCount = s.CounterTopByCount
	// 本方账户概览(按卡号聚合)
	accMap := map[string]*AccountStat{}
	var accOrder []string
	for i := range sorted {
		t := &sorted[i]
		acc := t.OwnAccount
		if acc == "" {
			acc = "(未识别账户)"
		}
		a := accMap[acc]
		if a == nil {
			a = &AccountStat{Account: acc}
			accMap[acc] = a
			accOrder = append(accOrder, acc)
		}
		a.Count++
		if t.Direction == "in" {
			a.InAmt += t.Amount
		} else {
			a.OutAmt += t.Amount
		}
	}
	for _, k := range accOrder {
		a := accMap[k]
		a.Net = a.InAmt - a.OutAmt
		s.AccountSummary = append(s.AccountSummary, *a)
	}

	// 分散转入集中转出:收入来源多、支出去向集中(涉诈归集/赌博上分特征)
	s.ScatterIn = s.InCounterN >= 10 && s.OutCounterN <= 3 && s.TotalOut > s.TotalIn*0.5
	// 集中转入分散转出:来源集中、去向多(跑分/水房下分特征)
	s.ConcentrateOut = s.OutCounterN >= 10 && s.InCounterN <= 3 && s.TotalIn > s.TotalOut*0.5

	// 大额 TOP10:单遍扫描 + 有序插入(免百万笔全量排序拷贝)
	topInsert := func(list *[]store.Transaction, t store.Transaction) {
		*list = append(*list, t)
		for k := len(*list) - 1; k > 0 && (*list)[k].Amount > (*list)[k-1].Amount; k-- {
			(*list)[k], (*list)[k-1] = (*list)[k-1], (*list)[k]
		}
		if len(*list) > 10 {
			*list = (*list)[:10]
		}
	}
	for i := range sorted {
		t := sorted[i]
		if t.Direction == "in" {
			topInsert(&s.TopIn, t)
		} else {
			topInsert(&s.TopOut, t)
		}
	}
	if len(s.TopIn) > 0 {
		s.MaxIn = brief(s.TopIn[0])
	}
	if len(s.TopOut) > 0 {
		s.MaxOut = brief(s.TopOut[0])
	}

	// 快进快出:入账(≥1000)后 60 分钟内出现金额接近(±10%)的转出
	usedOut := make([]bool, len(sorted))
	for i := 0; i < len(sorted); i++ {
		in := &sorted[i]
		if in.Direction != "in" || in.Amount < 1000 {
			continue
		}
		for j := i + 1; j < len(sorted); j++ {
			out := &sorted[j]
			if usedOut[j] || out.Direction != "out" {
				continue
			}
			gap := out.TradeTime.Sub(in.TradeTime).Minutes()
			if gap > float64(fastFlowMinutes) {
				break
			}
			if out.Amount >= in.Amount*0.9 && out.Amount <= in.Amount*1.1 {
				usedOut[j] = true
				s.FastFlows = append(s.FastFlows, FastFlow{
					In: brief(*in), Out: brief(*out), GapMinutes: gap,
				})
				s.FastFlowSum += in.Amount
				break
			}
		}
		if len(s.FastFlows) >= 50 {
			break
		}
	}

	// 规避性金额:贴近大额报告阈值(5万/10万/20万/50万/100万)但刻意不超过
	thresholds := []float64{50000, 100000, 200000, 500000, 1000000}
	for i := range sorted {
		t := &sorted[i]
		for _, th := range thresholds {
			if t.Amount >= th-2000 && t.Amount < th {
				s.EvadeTxns = append(s.EvadeTxns, *t)
				break
			}
		}
		if len(s.EvadeTxns) >= 50 {
			break
		}
	}

	// 黑话命中:单遍扫描,关键词与正文各小写化一次
	// (旧实现 每笔×每词 拼接+两次 ToLower,百万笔×43词≈1.7亿次临时分配,是统计最大热点)
	kws := make([]string, len(crimeKeywords))
	for i, kw := range crimeKeywords {
		kws[i] = strings.ToLower(kw)
	}
	hits := make([]KeywordHit, len(crimeKeywords))
	for i := range sorted {
		t := &sorted[i]
		if t.Summary == "" && t.CounterName == "" && t.CounterBank == "" {
			continue
		}
		blob := strings.ToLower(t.Summary + " " + t.CounterName + " " + t.CounterBank)
		for k, kw := range kws {
			if !strings.Contains(blob, kw) {
				continue
			}
			hits[k].Count++
			hits[k].Amount += t.Amount
			if len(hits[k].Txns) < 5 {
				hits[k].Txns = append(hits[k].Txns, brief(*t))
			}
		}
	}
	for k, kw := range crimeKeywords {
		if hits[k].Count > 0 {
			hits[k].Keyword = kw
			s.KeywordHits = append(s.KeywordHits, hits[k])
		}
	}
	sort.Slice(s.KeywordHits, func(i, j int) bool { return s.KeywordHits[i].Count > s.KeywordHits[j].Count })

	// 同名互转截断
	if len(s.SameNameTxns) > 20 {
		s.SameNameTxns = s.SameNameTxns[:20]
	}
	return s
}

func brief(t store.Transaction) TxnBrief {
	return TxnBrief{
		Time:      t.TradeTime.Format("2006-01-02 15:04:05"),
		Direction: t.Direction,
		Amount:    t.Amount,
		Counter:   t.CounterName,
		Summary:   t.Summary,
	}
}

// ToPromptText 生成给大模型的指标摘要(紧凑中文,数字均为程序计算结果)
func (s *Stats) ToPromptText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "【账户主体】%s\n", s.Owner)
	fmt.Fprintf(&b, "【统计周期】%s 至 %s,共 %d 天,总交易 %d 笔\n", s.StartTime, s.EndTime, s.Days, s.TotalCount)
	fmt.Fprintf(&b, "【资金总览】总收入 %.2f 元(%d 笔),总支出 %.2f 元(%d 笔),净流入 %.2f 元;日均收入 %.2f,日均支出 %.2f\n",
		s.TotalIn, s.InCount, s.TotalOut, s.OutCount, s.Net, s.AvgDailyIn, s.AvgDailyOut)
	fmt.Fprintf(&b, "【余额特征】期末余额 %.2f,期间最高 %.2f,最低 %.2f\n", s.EndBalance, s.MaxBalance, s.MinBalance)
	fmt.Fprintf(&b, "【大额交易】最大单笔收入 %.2f 元(%s,对手:%s);最大单笔支出 %.2f 元(%s,对手:%s)\n",
		s.MaxIn.Amount, s.MaxIn.Time, s.MaxIn.Counter, s.MaxOut.Amount, s.MaxOut.Time, s.MaxOut.Counter)

	fmt.Fprintf(&b, "【时段特征】夜间(22:00-06:00)交易 %d 笔(占比 %.1f%%),金额合计 %.2f 元\n",
		s.NightCount, s.NightCountRatio*100, s.NightAmount)

	fmt.Fprintf(&b, "【对手方】收入来源对手 %d 个,支出去向对手 %d 个;分散转入集中转出特征=%v,集中转入分散转出特征=%v\n",
		s.InCounterN, s.OutCounterN, s.ScatterIn, s.ConcentrateOut)
	if len(s.Counterparts) > 0 {
		b.WriteString("对手方TOP10(按总金额):")
		for i, c := range s.Counterparts {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&b, "%d)%s 转入%.2f元/%d笔 转出%.2f元/%d笔; ", i+1, counterLabel(c), c.InAmt, c.InCount, c.OutAmt, c.OutCount)
		}
		b.WriteString("\n")
	}
	if len(s.CounterpartsByCount) > 0 {
		b.WriteString("对手方TOP10(按交易笔数):")
		for i, c := range s.CounterpartsByCount {
			fmt.Fprintf(&b, "%d)%s 共%d笔(收%d/支%d,合计%.2f元); ",
				i+1, counterLabel(c), c.InCount+c.OutCount, c.InCount, c.OutCount, c.InAmt+c.OutAmt)
		}
		b.WriteString("\n")
	}

	fmt.Fprintf(&b, "【快进快出】检测到 %d 组(入账后1小时内约等额转出),涉及转入金额 %.2f 元\n", len(s.FastFlows), s.FastFlowSum)
	for i, f := range s.FastFlows {
		if i >= 8 {
			fmt.Fprintf(&b, "…等共 %d 组\n", len(s.FastFlows))
			break
		}
		fmt.Fprintf(&b, "  第%d组: %s 收 %s 元 → %d分钟后 %s 转 %s 元(对手:%s)\n",
			i+1, f.In.Time, fmtAmount(f.In.Amount), int(f.GapMinutes), f.Out.Time, fmtAmount(f.Out.Amount), f.Out.Counter)
	}

	fmt.Fprintf(&b, "【整数金额】整百整数金额占比 %.1f%%\n", s.RoundRatio*100)
	fmt.Fprintf(&b, "【规避性金额】贴近大额阈值未超(如4.9万+/9.9万+)的交易 %d 笔\n", len(s.EvadeTxns))
	for i, t := range s.EvadeTxns {
		if i >= 5 {
			break
		}
		fmt.Fprintf(&b, "  %s %s %.2f 元(对手:%s %s)\n", brief(t).Time, dirCN(t.Direction), t.Amount, t.CounterName, t.Summary)
	}

	if len(s.KeywordHits) > 0 {
		b.WriteString("【关键词命中】")
		for i, h := range s.KeywordHits {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&b, "\"%s\"×%d(%.2f元) ", h.Keyword, h.Count, h.Amount)
		}
		b.WriteString("\n")
	}
	if len(s.SameNameTxns) > 0 {
		fmt.Fprintf(&b, "【同名互转】与户主同名账户互转 %d 笔\n", len(s.SameNameTxns))
	}
	if len(s.Monthly) > 0 {
		b.WriteString("【月度收支】")
		for _, m := range s.Monthly {
			fmt.Fprintf(&b, "%s:收%.0f/支%.0f(%d笔) ", m.Month, m.InAmt, m.OutAmt, m.Count)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func fmtAmount(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// counterLabel 对手方标签:户名[账号],账号缺失时仅户名
func counterLabel(c CounterStat) string {
	name := c.Name
	if name == "" {
		name = "(未提供户名)"
	}
	if c.Account == "" {
		return name
	}
	return name + "[" + c.Account + "]"
}

func dirCN(d string) string {
	if d == "in" {
		return "收入"
	}
	if d == "out" {
		return "支出"
	}
	return d
}

// TxnsToBrief 批量转摘要
func TxnsToBrief(txns []store.Transaction) []TxnBrief {
	out := make([]TxnBrief, 0, len(txns))
	for _, t := range txns {
		out = append(out, brief(t))
	}
	return out
}
