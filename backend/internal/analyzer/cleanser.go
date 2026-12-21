package analyzer

import (
	"fmt"
	"sort"
	"strings"

	"fund-analysis/internal/store"
)

// CleanConfig 数据清洗开关(全部默认关闭,按需开启)
type CleanConfig struct {
	DedupeByRef    bool // 换卡重复:按交易流水号去重(挂失换卡后两份流水中的同一笔)
	MergeInternal  bool // 内部互转:本案件内 A卡→B卡 的转出与到账只计一次,不虚增总账
	ExcludeHedge   bool // 对冲排除:同金额同对手一进一出(对倒/测试),不纳入统计
	ExcludeDaily   bool // 生活消费排除:小额日常消费不纳入统计
}

// Removal 一类剔除的记录(展示"去掉了哪些、为什么")
type Removal struct {
	Kind   string     `json:"kind"`
	Reason string     `json:"reason"`
	Count  int        `json:"count"`
	Amount float64    `json:"amount"`
	Sample []TxnBrief `json:"sample"` // 最多展示 30 条
}

// CleanResult 清洗结果
type CleanResult struct {
	Kept     []store.Transaction
	Removals []Removal

	removedByKind map[string][]store.Transaction // 全量剔除记录,供分页查询
}

// Removed 某类别被剔除的全部交易
func (r *CleanResult) Removed(kind string) []store.Transaction {
	if r.removedByKind == nil {
		return nil
	}
	return r.removedByKind[kind]
}

// dailyWords 生活消费关键词(命中 摘要/对手户名/对手账号 任一即认定)
var dailyWords = []string{
	"美团", "滴滴", "饿了么", "肯德基", "麦当劳", "星巴克", "瑞幸", "蜜雪",
	"淘宝", "京东", "拼多多", "天猫", "苏宁", "唯品会",
	"话费", "电费", "水费", "燃气费", "有线电视", "宽带",
	"加油", "中石化", "中石油", "充电桩", "停车",
	"超市", "便利店", "外卖", "买菜", "永辉", "沃尔玛",
	"12306", "铁路", "机票", "航空", "酒店", "滴滴出行",
	"收费", "手续费", "年费", "工本费", "短信费", "账户管理费",
	// 银行杂项:服务费/利息/冲正(明确标注的错账更正)不具资金分析价值
	"服务费", "利息存入", "利息支出", "利息", "冲正",
}

const (
	kindRefDup    = "ref_dup"
	kindInternal  = "internal"
	kindHedge     = "hedge"
	kindDaily     = "daily"
	refSampleMax  = 30
	internalWindow = 300 // 内部互转配对时间窗(秒)
	hedgeWindow    = 900 // 对冲配对时间窗(秒)
)

// Clean 按开关执行数据清洗,返回保留的交易与剔除报告
func Clean(txns []store.Transaction, cfg CleanConfig) *CleanResult {
	sorted := make([]store.Transaction, len(txns))
	copy(sorted, txns)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].TradeTime.Before(sorted[j].TradeTime) })

	res := &CleanResult{removedByKind: map[string][]store.Transaction{}}
	cur := sorted

	if cfg.DedupeByRef {
		var removed []store.Transaction
		cur, removed = dedupeByRef(cur)
		res.add(kindRefDup, "换卡重复账目:流水号相同的交易只保留一条(挂失换卡后两份流水重复入账)", removed)
	}
	if cfg.MergeInternal {
		var removed []store.Transaction
		cur, removed = mergeInternal(cur)
		res.add(kindInternal, "内部互转:本案件内 A卡→B卡 的转出与到账成对剔除,避免总账虚增(双方卡流水均已上传)", removed)
	}
	if cfg.ExcludeHedge {
		var removed []store.Transaction
		cur, removed = excludeHedge(cur)
		res.add(kindHedge, "对冲交易:同金额同对手一进一出(对倒/测试类),不纳入统计", removed)
	}
	if cfg.ExcludeDaily {
		var removed []store.Transaction
		cur, removed = excludeDaily(cur)
		res.add(kindDaily, "日常杂项:生活消费(餐饮/电商/缴费)与银行杂项(手续费/短信服务费/利息/冲正),不纳入资金分析", removed)
	}

	res.Kept = cur
	return res
}

func (r *CleanResult) add(kind, reason string, removed []store.Transaction) {
	if len(removed) == 0 {
		return
	}
	rm := Removal{Kind: kind, Reason: reason, Count: len(removed)}
	for i := range removed {
		rm.Amount += removed[i].Amount
		if len(rm.Sample) < refSampleMax {
			rm.Sample = append(rm.Sample, brief(removed[i]))
		}
	}
	r.Removals = append(r.Removals, rm)
	r.removedByKind[kind] = removed
}

// dedupeByRef 相同流水号只保留首条
func dedupeByRef(txns []store.Transaction) (kept, removed []store.Transaction) {
	seen := map[string]bool{}
	for i := range txns {
		ref := strings.TrimSpace(txns[i].Ref)
		if ref == "" {
			kept = append(kept, txns[i])
			continue
		}
		if seen[ref] {
			removed = append(removed, txns[i])
			continue
		}
		seen[ref] = true
		kept = append(kept, txns[i])
	}
	return
}

// mergeInternal A卡→B卡 的转出与 B卡的到账成对剔除
// 条件:一出一进、金额相等、时间窗内、双向账号互指(i.own=j.counter 且 j.own=i.counter)
func mergeInternal(txns []store.Transaction) (kept, removed []store.Transaction) {
	used := make([]bool, len(txns))
	for i := range txns {
		if used[i] || txns[i].Direction != "out" {
			continue
		}
		a := &txns[i]
		if a.OwnAccount == "" || a.CounterAccount == "" {
			continue
		}
		for j := i + 1; j < len(txns); j++ {
			if used[j] || txns[j].Direction != "in" {
				continue
			}
			b := &txns[j]
			dt := b.TradeTime.Sub(a.TradeTime).Seconds()
			if dt > internalWindow {
				break
			}
			if absF(b.Amount-a.Amount) < 0.01 &&
				b.OwnAccount == a.CounterAccount && b.CounterAccount == a.OwnAccount {
				used[i], used[j] = true, true
				removed = append(removed, *a, *b)
				break
			}
		}
	}
	for i := range txns {
		if !used[i] {
			kept = append(kept, txns[i])
		}
	}
	return
}

// excludeHedge 同卡同对手同金额一进一出的对倒
func excludeHedge(txns []store.Transaction) (kept, removed []store.Transaction) {
	used := make([]bool, len(txns))
	for i := range txns {
		if used[i] {
			continue
		}
		a := &txns[i]
		var dir string
		if a.Direction == "in" {
			dir = "out"
		} else if a.Direction == "out" {
			dir = "in"
		} else {
			continue
		}
		for j := i + 1; j < len(txns); j++ {
			if used[j] || txns[j].Direction != dir {
				continue
			}
			b := &txns[j]
			dt := b.TradeTime.Sub(a.TradeTime).Seconds()
			if dt > hedgeWindow {
				break
			}
			sameCounter := (a.CounterAccount != "" && a.CounterAccount == b.CounterAccount) ||
				(a.CounterName != "" && a.CounterName == b.CounterName)
			sameOwn := a.OwnAccount == b.OwnAccount
			// 现金类(无对手信息)不算对冲:双空对手恒"相等",会把正常的
			// 现金存入/转帐支取等同金额交易误配
			hasCounter := a.CounterAccount != "" || a.CounterName != ""
			if absF(b.Amount-a.Amount) < 0.01 && sameCounter && sameOwn && hasCounter {
				used[i], used[j] = true, true
				removed = append(removed, *a, *b)
				break
			}
		}
	}
	for i := range txns {
		if !used[i] {
			kept = append(kept, txns[i])
		}
	}
	return
}

// excludeDaily 生活消费关键词命中
func excludeDaily(txns []store.Transaction) (kept, removed []store.Transaction) {
	for i := range txns {
		blob := txns[i].Summary + " " + txns[i].CounterName + " " + txns[i].CounterAccount
		hit := false
		for _, w := range dailyWords {
			if strings.Contains(blob, w) {
				hit = true
				break
			}
		}
		if hit {
			removed = append(removed, txns[i])
		} else {
			kept = append(kept, txns[i])
		}
	}
	return
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// CleanSummaryText 生成给大模型的清洗说明
func (r *CleanResult) CleanSummaryText() string {
	if len(r.Removals) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("【数据清洗说明】以下交易已按配置剔除,不计入统计:")
	for _, rm := range r.Removals {
		fmt.Fprintf(&b, "%s(剔除%d笔,合计%.2f元);", rm.Reason, rm.Count, rm.Amount)
	}
	b.WriteString("\n")
	return b.String()
}
