package api

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/analyzer"
	"fund-analysis/internal/llm"
	"fund-analysis/internal/store"
)

var reSegment = regexp.MustCompile(`[\p{Han}\p{L}\d]{2,}`)

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// extractTerms 从问题中提取检索词:连续汉字/字母/数字段 + 中文 2-gram(取前 8 个)。
// 纯数字段是银行卡号/账号,长度放宽到 32 位,不做 2-gram 切分
func extractTerms(q string) []string {
	seen := map[string]bool{}
	var out []string
	for _, seg := range reSegment.FindAllString(q, -1) {
		digits := isAllDigits(seg)
		if len(seg) >= 2 && !seen[seg] && (len(seg) <= 12 || (digits && len(seg) <= 32)) {
			seen[seg] = true
			out = append(out, seg)
		}
		if !digits && len([]rune(seg)) >= 3 {
			rs := []rune(seg)
			for i := 0; i+2 <= len(rs) && len(out) < 8; i++ {
				g := string(rs[i : i+2])
				if !seen[g] {
					seen[g] = true
					out = append(out, g)
				}
			}
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

// listChats 问答历史
func (s *Server) listChats(c *gin.Context) {
	id := paramID(c)
	msgs, err := s.DB.ListChat(id, 100)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, msgs)
}

// accountStatText 账号专项统计:多账户批量流水中,按账号(本方卡号/对方账号均可)聚合命中交易。
// 含原始行匹配,用于"某账号交易次数最多的是谁"这类指定账号提问
func accountStatText(txns []store.Transaction, total int, account string) string {
	type cAgg struct {
		name, account string
		in, out       int
		inAmt, outAmt float64
	}
	var hits []store.Transaction
	for _, t := range txns {
		if strings.Contains(t.OwnAccount, account) || strings.Contains(t.CounterAccount, account) ||
			strings.Contains(t.Raw, account) {
			hits = append(hits, t)
		}
	}
	if len(hits) == 0 {
		return fmt.Sprintf("【指定账号检索】账号 %s 在本案流水(含原始行)中未命中\n", account)
	}
	var inN, outN int
	var inAmt, outAmt float64
	minT, maxT := hits[0].TradeTime, hits[0].TradeTime
	noCounter := 0
	m := map[string]*cAgg{}
	for _, t := range hits {
		if t.TradeTime.Before(minT) {
			minT = t.TradeTime
		}
		if t.TradeTime.After(maxT) {
			maxT = t.TradeTime
		}
		if t.Direction == "in" {
			inN++
			inAmt += t.Amount
		} else {
			outN++
			outAmt += t.Amount
		}
		key := t.CounterName + "|" + t.CounterAccount
		if strings.TrimSpace(key) == "|" {
			noCounter++
			continue
		}
		a := m[key]
		if a == nil {
			a = &cAgg{name: t.CounterName, account: t.CounterAccount}
			m[key] = a
		}
		if t.Direction == "in" {
			a.in++
			a.inAmt += t.Amount
		} else {
			a.out++
			a.outAmt += t.Amount
		}
	}
	list := make([]*cAgg, 0, len(m))
	for _, a := range m {
		list = append(list, a)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].in+list[i].out > list[j].in+list[j].out })

	var b strings.Builder
	fmt.Fprintf(&b, "【指定账号专项统计】账号 %s(含原始行匹配):共命中 %d 笔,占全案 %.1f%%\n",
		account, len(hits), float64(len(hits))/float64(len(txns))*100)
	fmt.Fprintf(&b, "  收入 %d 笔/%.2f元,支出 %d 笔/%.2f元;时间跨度 %s ~ %s;无对手信息(现金类) %d 笔\n",
		inN, inAmt, outN, outAmt, minT.Format("2006-01-02"), maxT.Format("2006-01-02"), noCounter)
	b.WriteString("  该账号交易对手按笔数排名:")
	topN := 10
	for i, a := range list {
		if i >= topN {
			fmt.Fprintf(&b, "…(TOP%d之外还有 %d 个对手,如需可追问)", topN, len(list)-topN)
			break
		}
		label := a.name
		if label == "" {
			label = "(未提供户名)"
		}
		if a.account != "" {
			label += "[" + a.account + "]"
		}
		fmt.Fprintf(&b, "%d)%s 共%d笔(收%d/支%d,%.2f元); ", i+1, label, a.in+a.out, a.in, a.out, a.inAmt+a.outAmt)
	}
	b.WriteString("\n")
	return b.String()
}

// chat 问答分析:SSE 流式。上下文 = 统计指标 + 账号专项统计 + 问题检索明细 + 最近对话历史
func (s *Server) chat(c *gin.Context) {
	id := paramID(c)
	var req struct {
		Question string `json:"question" binding:"required"`
		Model    string `json:"model"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "问题不能为空")
		return
	}
	cs, found, err := s.DB.GetCase(id)
	if err != nil || !found {
		fail(c, 404, "案件不存在")
		return
	}
	model := req.Model
	if model == "" {
		model = s.Cfg.Model
	}

	// Anthropic 通道走 agent 工具循环:模型可实时调工具查库,统计摘要走缓存,不加载全量流水
	if s.agentEnabled() {
		if n, _ := s.DB.CaseFingerprint(id); n <= 0 {
			fail(c, 400, "案件尚无流水数据,请先上传")
			return
		}
		s.agentChat(c, id, req.Question, model)
		return
	}

	txns, err := s.DB.AllTransactions(id)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	if len(txns) == 0 {
		fail(c, 400, "案件尚无流水数据,请先上传")
		return
	}

	owner := s.DB.DistinctOwner(id)
	clean := analyzer.Clean(txns, analyzer.CleanConfig{
		DedupeByRef: s.Cfg.DedupeByRef, MergeInternal: s.Cfg.MergeInternal,
		ExcludeHedge: s.Cfg.ExcludeHedge, ExcludeDaily: s.Cfg.ExcludeDaily,
	})
	st := analyzer.Analyze(clean.Kept, owner, s.Cfg.FastFlowMinutes)
	statsText := clean.CleanSummaryText() + st.ToPromptText()

	// 问题中包含卡号/账号(长数字串)时,注入该账号的专项统计
	terms := extractTerms(req.Question)
	for _, term := range terms {
		if isAllDigits(term) && len(term) >= 10 {
			statsText += "\n" + accountStatText(txns, len(txns), term)
			break
		}
	}

	// 人名查询意图分流:
	//  - 列举类(所有/明细/账目/清单/记录/列出)→ 后端查全量注入,丢弃检索池,逐条输出
	//  - 分析类(分析/研判/特征/可疑/画像/规律/总结/情况)→ 注入专项统计,基于数据直接给研判
	//  - 命名采用模糊匹配(如"吕建鹏"命中"吕建"),并在数据段注明,禁止模型因名字不完全一致而拒答
	counterAll, counterAnalysis := false, false
	counterQuery, counterName := "", ""
	if name := s.detectCounterName(id, terms); name != "" {
		counterName = name
		counterQuery = name
		for _, t := range terms { // 用户原始提问词优先(更完整,如"吕建鹏")
			if isPureChinese(t) && len([]rune(t)) >= 2 && strings.Contains(t, name) {
				counterQuery = t
				break
			}
		}
		for _, kw := range []string{"所有", "全部", "明细", "清单", "账目", "账单", "记录", "列出", "列举"} {
			if strings.Contains(req.Question, kw) {
				counterAll = true
			}
		}
		for _, kw := range []string{"分析", "研判", "特征", "可疑", "画像", "规律", "总结", "情况", "风险"} {
			if strings.Contains(req.Question, kw) {
				counterAnalysis = true
			}
		}
		if counterAnalysis {
			counterAll = false // 分析优先:基于统计研判,不逐条罗列
		}
		if !counterAll && !counterAnalysis { // 其他数据意图词(流水/交易/转账/笔数…)默认列举
			for _, kw := range []string{"流水", "交易", "转账", "笔数", "汇总"} {
				if strings.Contains(req.Question, kw) {
					counterAll = true
				}
			}
		}
		if txt := s.counterStatText(id, counterQuery, name, counterAll); txt != "" {
			statsText += "\n" + txt
		} else {
			counterAll, counterAnalysis = false, false // 库中无此人交易,回退普通检索
		}
	}

	// 检索与问题相关的交易(关键词命中 + TOP 大额);直接查询模式提升检索量,支撑全量输出
	relLimit, relCap := 30, 50
	if s.Cfg.DirectQueryMode {
		relLimit, relCap = 300, 320
	}
	var related []store.Transaction
	if !counterAll {
		related, _ = s.DB.SearchTransactions(id, terms, relLimit)
		if tops, _ := s.DB.TopTxns(id, 20); tops != nil {
			related = append(related, tops...)
		}
		if len(related) > relCap {
			related = related[:relCap]
		}
	}

	// 最近 6 条历史对话保持多轮语境
	systemPrompt := analyzer.ChatSystemPrompt
	if s.Cfg.DirectQueryMode {
		systemPrompt += "\n\n【直接查询模式(已开启)】当用户明确查询具体数据(如某账号/某人的账目、交易明细、对手笔数排名、金额区间统计等)时:\n" +
			"1. 直接逐条完整输出查询结果,使用表格或列表;\n" +
			"2. 结果必须完整,严禁出现\"等\"、\"部分\"、\"……\"、\"其余从略\"等任何省略;检索明细提供了多少条符合条件的记录就输出多少条;\n" +
			"3. 严禁附加分析建议、风险提示、免责说明或下一步工作建议,除非用户明确要求;\n" +
			"4. 数字必须与提供的数据完全一致,不得改写或四舍五入;\n" +
			"5. 若提供的数据不足以满足用户要求的全量,明确说明实际可提供的条数与缺口原因。"
	}
	history, _ := s.DB.ListChat(id, 6)
	msgs := []llm.Message{{Role: "system", Content: systemPrompt}}
	for _, h := range history {
		if h.Role == "user" || h.Role == "assistant" {
			msgs = append(msgs, llm.Message{Role: h.Role, Content: h.Content})
		}
	}
	userPrompt := analyzer.BuildChatPrompt(cs.Name, statsText, related, req.Question)
	if s.Cfg.DirectQueryMode {
		userPrompt += "\n\n(注意:若上面的问题是查询具体数据,请直接完整输出查询结果表格/列表,不要省略,也不要附加分析、建议或风险提示)"
	}
	if counterAll {
		userPrompt += "\n\n(重要:本次为指定对象的流水数据查询,数据已在上文【xx的全部交易/专项统计】段落完整给出;只准使用该段数据逐条输出全部条目,禁止混入其他对手的交易,禁止省略,禁止解释数据段之间的关系,禁止附加任何说明或建议;问什么答什么)"
	}
	if counterAnalysis {
		userPrompt += "\n\n(重要:本次为指定对象的分析请求,其专项统计已在上文给出;必须基于该统	计与相关数据直接输出专业分析(交易规模/资金方向/时间分布/可疑特征等);若提问用名与匹配到的对手名不完全一致,在回答开头注明\"按「" + counterQuery + "」模糊匹配到「" + counterName + "\"\";严禁回答\"未包含该信息\"或建议核查姓名,严禁拒绝分析)"
	}
	msgs = append(msgs, llm.Message{Role: "user", Content: userPrompt})

	sseStart(c)
	sseWrite(c, gin.H{"type": "meta", "model": model})

	var answer string
	_, err = s.LLM.ChatStream(model, msgs, &llm.Options{Temperature: 0.4, NumCtx: 16384, NumPredict: 8192}, func(delta string) {
		answer += delta
		sseWrite(c, gin.H{"type": "delta", "content": delta})
	})
	if err != nil {
		sseWrite(c, gin.H{"type": "error", "message": "模型调用失败: " + err.Error()})
		return
	}
	_ = s.DB.AddChat(id, "user", req.Question)
	_ = s.DB.AddChat(id, "assistant", answer)
	sseWrite(c, gin.H{"type": "done", "content": answer})
}

// detectCounterName 从问题词中找"对手户名":取库中命中笔数最多的 2~4 字中文段
func (s *Server) detectCounterName(caseID int64, terms []string) string {
	best, bestN := "", 0
	for _, t := range terms {
		r := []rune(t)
		if len(r) < 2 || len(r) > 4 {
			continue
		}
		for _, c := range t {
			if c < 0x4e00 || c > 0x9fff {
				continue // 只考虑纯中文段
			}
		}
		if n := s.DB.CountByCounter(caseID, t); n > bestN {
			best, bestN = t, n
		}
	}
	return best
}

// isPureChinese 判断字符串是否全为中文字符
func isPureChinese(s string) bool {
	for _, c := range s {
		if c < 0x4e00 || c > 0x9fff {
			return false
		}
	}
	return len([]rune(s)) > 0
}

// counterStatText 对手专项统计;queryName 为用户提问用名,name 为实际匹配到的对手名
// (两者不一致即模糊匹配命中,需在数据中注明);wantAll 时附全量明细(≤200条)
func (s *Server) counterStatText(caseID int64, queryName, name string, wantAll bool) string {
	total := s.DB.CountByCounter(caseID, name)
	if total == 0 {
		return ""
	}
	var b strings.Builder
	if queryName != name {
		fmt.Fprintf(&b, "【对手专项统计】按「%s」模糊匹配到对手「%s」:共 %d 笔", queryName, name, total)
	} else {
		fmt.Fprintf(&b, "【对手专项统计】对手「%s」:共 %d 笔", name, total)
	}
	all, _ := s.DB.TxnsByCounter(caseID, name, 200)
	inN, outN, inAmt, outAmt := 0, 0, 0.0, 0.0
	for _, t := range all {
		if t.Direction == "in" {
			inN++
			inAmt += t.Amount
		} else {
			outN++
			outAmt += t.Amount
		}
	}
	fmt.Fprintf(&b, "(采样300笔内:收入 %d 笔/%.2f元,支出 %d 笔/%.2f元);时间跨度 %s ~ %s\n",
		inN, inAmt, outN, outAmt,
		all[0].TradeTime.Format("2006-01-02"), all[len(all)-1].TradeTime.Format("2006-01-02"))

	if wantAll {
		if total > len(all) {
			fmt.Fprintf(&b, "【%s的全部交易】共 %d 笔,以下提供前 %d 笔(时间升序,格式:时间|方向|金额|本方卡尾号|摘要):\n", name, total, len(all))
		} else {
			fmt.Fprintf(&b, "【%s的全部交易】共 %d 笔,已全部列出(时间升序,格式:时间|方向|金额|本方卡尾号|摘要),必须逐条完整输出这 %d 条:\n", name, total, total)
		}
		for _, t := range all {
			acc := t.OwnAccount
			if len(acc) > 4 {
				acc = acc[len(acc)-4:]
			}
			fmt.Fprintf(&b, "%s|%s|%.2f|%s|%s\n",
				t.TradeTime.Format("2006-01-02 15:04:05"), t.Direction, t.Amount, acc, t.Summary)
		}
	}
	return b.String()
}
