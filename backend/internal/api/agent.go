package api

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	cllm "github.com/Huiyicc/claudecode/sdk/llm"
	cmsg "github.com/Huiyicc/claudecode/sdk/message"
	cquery "github.com/Huiyicc/claudecode/sdk/query"
	crenv "github.com/Huiyicc/claudecode/sdk/runtimeenv"
	ctools "github.com/Huiyicc/claudecode/sdk/tools"

	"fund-analysis/internal/analyzer"
	appLLM "fund-analysis/internal/llm"
	"fund-analysis/internal/store"
)

// agent 工具循环:接入 claudecode SDK(query.Run),模型可实时调用工具查询流水库。
// 解决预注入检索池覆盖不全的问题:如"收到这笔钱5分钟内的交易",模型先从上下文
// 确定基准交易时间,再以时间窗调用 query_transactions 全库查询,不漏记录。

const agentToolSchema = `{
"type":"object","properties":{
"time_start":{"type":"string","description":"交易时间下界(含),格式 YYYY-MM-DD HH:MM:SS 或 YYYY-MM-DD"},
"time_end":{"type":"string","description":"交易时间上界(含),格式同上;查某笔交易前后N分钟时,基准时间加减N分钟填入"},
"account":{"type":"string","description":"本方卡号/账号(完整号码精确匹配,尾号或片段走 counterparty/keyword)"},
"counterparty":{"type":"string","description":"对方户名或对方账号关键词,模糊匹配"},
"direction":{"type":"string","enum":["in","out"],"description":"in=收入/转入,out=支出/转出"},
"min_amount":{"type":"number","description":"金额下界(含)"},
"max_amount":{"type":"number","description":"金额上界(含)"},
"keyword":{"type":"string","description":"摘要/渠道关键词,模糊匹配"},
"limit":{"type":"integer","description":"返回明细条数上限,默认100,最大500;总笔数与合计不受限"}
}}`

const agentCounterSchema = `{
"type":"object","properties":{
"name":{"type":"string","description":"对方户名(支持模糊,如问「吕建」可命中「吕建鹏」)"},
"include_detail":{"type":"boolean","description":"true 时附全量明细(≤200条,时间升序)"}
},"required":["name"]}`

const toolQueryTxns = "query_transactions"
const toolAccountStats = "account_stats"
const toolCounterStats = "counterparty_stats"

// buildAgentTools 构建数据查询工具(全部只读)
func (s *Server) buildAgentTools(caseID int64, statsText string) []ctools.Tool {
	str := func(m map[string]any, k string) string {
		if v, ok := m[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	num := func(m map[string]any, k string) float64 {
		if v, ok := m[k].(float64); ok {
			return v
		}
		return 0
	}

	queryTxns := &ctools.Func{
		ToolName: toolQueryTxns,
		Summary:  "按条件组合查询案件流水明细(全库实时查询,不受预注入数据限制)。查某笔交易前后N分钟/当天/时间窗口内的记录时必须使用本工具:先确定基准交易时间,再设置 time_start/time_end。",
		ReadOnly: true,
		Schema:   json.RawMessage(agentToolSchema),
		Invoke: func(_ context.Context, input map[string]any, _ *ctools.CallContext) (*ctools.Result, error) {
			f := store.TxnFilter{CaseID: caseID}
			var condDesc []string
			if v := str(input, "time_start"); v != "" {
				if t, ok := parseToolTime(v, false); ok {
					f.TimeStart = t
					condDesc = append(condDesc, "时间≥"+v)
				}
			}
			if v := str(input, "time_end"); v != "" {
				if t, ok := parseToolTime(v, true); ok {
					f.TimeEnd = t
					condDesc = append(condDesc, "时间≤"+v)
				}
			}
			if v := str(input, "account"); v != "" {
				f.Account = v
				condDesc = append(condDesc, "账号="+v)
			}
			if v := str(input, "direction"); v == "in" || v == "out" {
				f.Direction = v
				condDesc = append(condDesc, map[string]string{"in": "收入", "out": "支出"}[v])
			}
			if v := num(input, "min_amount"); v > 0 {
				f.MinAmount = v
				condDesc = append(condDesc, fmt.Sprintf("金额≥%.2f", v))
			}
			if v := num(input, "max_amount"); v > 0 {
				f.MaxAmount = v
				condDesc = append(condDesc, fmt.Sprintf("金额≤%.2f", v))
			}
			if v := str(input, "counterparty"); v != "" {
				f.Query = v
				condDesc = append(condDesc, "对手含「"+v+"」")
			} else if v := str(input, "keyword"); v != "" {
				f.Query = v
				condDesc = append(condDesc, "关键词「"+v+"」")
			}
			limit := int(num(input, "limit"))
			if limit <= 0 {
				limit = 100
			}
			if limit > 500 {
				limit = 500
			}
			f.Page, f.PageSize = 1, limit

			rows, total, err := s.DB.ListTransactions(f)
			if err != nil {
				return &ctools.Result{Data: "查询失败: " + err.Error()}, nil
			}
			// 时间升序输出,便于按时间线阅读
			sort.Slice(rows, func(i, j int) bool {
				return rows[i].TradeTime.Before(rows[j].TradeTime)
			})
			// counterparty 与 keyword 同时给出时,另一个在 Go 侧过滤
			if cp := str(input, "counterparty"); cp != "" {
				if kw := str(input, "keyword"); kw != "" {
					var kept []store.Transaction
					for _, t := range rows {
						if strings.Contains(t.Summary, kw) || strings.Contains(t.Channel, kw) {
							kept = append(kept, t)
						}
					}
					rows, total = kept, len(kept)
					condDesc = append(condDesc, "关键词「"+kw+"」")
				}
			}

			var b strings.Builder
			fmt.Fprintf(&b, "【query_transactions 结果】命中 %d 笔(原始全量口径,未做清洗剔除;条件:%s)\n",
				total, strings.Join(condDesc, ","))
			var inN, outN int
			var inAmt, outAmt float64
			for _, t := range rows {
				if t.Direction == "in" {
					inN++
					inAmt += t.Amount
				} else {
					outN++
					outAmt += t.Amount
				}
			}
			fmt.Fprintf(&b, "合计:收入 %d 笔/%.2f元,支出 %d 笔/%.2f元\n", inN, inAmt, outN, outAmt)
			shown := rows
			if len(shown) > limit {
				shown = shown[:limit]
			}
			fmt.Fprintf(&b, "明细(时间升序,格式:时间|方向|金额|本方账号|对方户名|对方账号|摘要):")
			for _, t := range shown {
				fmt.Fprintf(&b, "\n%s|%s|%.2f|%s|%s|%s|%s",
					t.TradeTime.Format("2006-01-02 15:04:05"), dirCN(t.Direction), t.Amount,
					t.OwnAccount, t.CounterName, t.CounterAccount, t.Summary)
			}
			if total > len(shown) {
				fmt.Fprintf(&b, "\n(仅展示前 %d 条,共 %d 条;如需其余记录请缩小时间/金额条件后再次查询)", len(shown), total)
			}
			return &ctools.Result{Data: b.String()}, nil
		},
	}

	accountStats := &ctools.Func{
		ToolName: toolAccountStats,
		Summary:  "指定账号(卡号)的专项统计:命中笔数、收支总额、时间跨度、对手笔数排名。输入完整卡号或足够长的片段。",
		ReadOnly: true,
		Schema:   json.RawMessage(`{"type":"object","properties":{"account":{"type":"string","description":"卡号/账号"}},"required":["account"]}`),
		Invoke: func(_ context.Context, input map[string]any, _ *ctools.CallContext) (*ctools.Result, error) {
			acc := str(input, "account")
			if acc == "" {
				return &ctools.Result{Data: "account 不能为空"}, nil
			}
			hits, herr := s.DB.AccountStatHit(caseID, acc, 5000)
			if herr != nil {
				return &ctools.Result{Data: "查询失败: " + herr.Error()}, nil
			}
			if len(hits) >= 5000 {
				return &ctools.Result{Data: fmt.Sprintf("【指定账号检索】账号 %s 命中超过 5000 笔,请提供更完整的卡号后重试", acc)}, nil
			}
			return &ctools.Result{Data: accountStatText(hits, 0, acc)}, nil
		},
	}

	counterStats := &ctools.Func{
		ToolName: toolCounterStats,
		Summary:  "指定对手(对方户名)的专项统计:总笔数锚点、收支、时间跨度;include_detail=true 时附全量明细。户名支持模糊匹配。",
		ReadOnly: true,
		Schema:   json.RawMessage(agentCounterSchema),
		Invoke: func(_ context.Context, input map[string]any, _ *ctools.CallContext) (*ctools.Result, error) {
			name := str(input, "name")
			if name == "" {
				return &ctools.Result{Data: "name 不能为空"}, nil
			}
			matched, n := s.fuzzyCounter(caseID, name)
			if matched == "" {
				return &ctools.Result{Data: fmt.Sprintf("【对手专项统计】库中未找到户名含「%s」的交易对手;请确认姓名或改用 query_transactions 的 counterparty 参数检索", name)}, nil
			}
			wantAll := false
			if v, ok := input["include_detail"].(bool); ok {
				wantAll = v
			}
			_ = n
			return &ctools.Result{Data: s.counterStatText(caseID, name, matched, wantAll)}, nil
		},
	}

	caseOverview := &ctools.Func{
		ToolName: "case_overview",
		Summary:  "案件总览统计(数据清洗后口径):账户概览、收支规模、快进快出、夜间交易、对手TOP等实战指标全文。",
		ReadOnly: true,
		Schema:   json.RawMessage(`{"type":"object","properties":{}}`),
		Invoke: func(_ context.Context, _ map[string]any, _ *ctools.CallContext) (*ctools.Result, error) {
			return &ctools.Result{Data: statsText}, nil
		},
	}

	// 人员档案查询(主程序提供的,或人员信息表导入的联系方式/住址/单位)
	personLookup := &ctools.Func{
		ToolName: "person_lookup",
		Summary:  "查询案件人员档案:电话、住址、工作单位、证照号码(主程序提供的,或来自上传的人员联系方式/住址/客户信息表)。按姓名(模糊)或身份证号查询;问某人的电话/住址/身份证时必须使用本工具。",
		ReadOnly: true,
		Schema: json.RawMessage(`{"type":"object","properties":{
"name":{"type":"string","description":"姓名(支持部分匹配)"},
"id_no":{"type":"string","description":"身份证/证照号码(包含匹配)"}}}`),
		Invoke: func(_ context.Context, input map[string]any, _ *ctools.CallContext) (*ctools.Result, error) {
			name := str(input, "name")
			idno := str(input, "id_no")
			if name == "" && idno == "" {
				return &ctools.Result{Data: "name 与 id_no 至少提供一个"}, nil
			}
			persons, err := s.DB.ListPersons(caseID)
			if err != nil {
				return &ctools.Result{Data: "查询失败: " + err.Error()}, nil
			}
			kindCN := map[string]string{"phone": "电话", "address": "住址", "employer": "工作单位",
				"email": "邮箱", "id_type": "证照类型", "birth": "出生日期", "other": "其他"}
			var b strings.Builder
			n := 0
			for _, p := range persons {
				if idno != "" && !strings.Contains(p.IDNo, idno) {
					continue
				}
				if name != "" && !strings.Contains(p.Name, name) && !strings.Contains(name, p.Name) {
					continue
				}
				n++
				fmt.Fprintf(&b, "【人员】%s(证照号 %s)\n", p.Name, p.IDNo)
				for _, a := range p.Attrs {
					k := kindCN[a.Kind]
					if k == "" {
						k = a.Kind
					}
					fmt.Fprintf(&b, "  %s:%s\n", k, a.Value)
				}
			}
			if n == 0 {
				return &ctools.Result{Data: fmt.Sprintf("人员档案中未找到匹配(name=%q id_no=%q);档案数据来自上传的人员信息表,未上传则为空", name, idno)}, nil
			}
			return &ctools.Result{Data: fmt.Sprintf("命中 %d 人:\n%s", n, b.String())}, nil
		},
	}

	return []ctools.Tool{queryTxns, accountStats, counterStats, caseOverview, personLookup}
}

// parseToolTime 解析工具时间参数;end=true 时纯日期取当天 23:59:59
func parseToolTime(s string, end bool) (time.Time, bool) {
	layouts := []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "2006/01/02 15:04:05", "2006/01/02"}
	s = strings.TrimSpace(strings.ReplaceAll(s, "T", " "))
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			if end && len(s) <= 10 {
				return t.Add(24*time.Hour - time.Second), true
			}
			return t, true
		}
	}
	return time.Time{}, false
}

func dirCN(d string) string {
	if d == "in" {
		return "收入"
	}
	return "支出"
}

// fuzzyCounter 在库中对手户名里做包含式模糊匹配,返回命中笔数最多的户名
func (s *Server) fuzzyCounter(caseID int64, name string) (string, int) {
	if n := s.DB.CountByCounter(caseID, name); n > 0 {
		return name, n
	}
	best, bestN := "", 0
	for _, cn := range s.DB.DistinctCounterNames(caseID, 300) {
		if strings.Contains(cn, name) {
			if n := s.DB.CountByCounter(caseID, cn); n > bestN {
				best, bestN = cn, n
			}
		}
	}
	return best, bestN
}

// sanitizeHistory 净化历史 assistant 回答:删除旧版(预注入检索池时代)留下的
// "数据缺口/检索受限/建议调取"类说明行,避免模型把过时的自我认知带入新对话
var legacyLimitMarks = []string{
	"数据缺口说明", "检索明细仅包含", "按提问检索返回", "单次检索最多返回",
	"检索模块", "建议调取", "无法完全排除", "明细数据不完整", "无法直接确认该笔",
	"凭空补造", "我不直接持有全量流水", "我能看到的明细", "未提供该账号按日",
	"建议向银行", "建议按以下方向调取", "检索策略按", "超出即截断", "大额交易片段",
	"检索结果中", "我无法控制检索", "并未覆盖", "不会出现在检索结果",
}

func sanitizeHistory(content string) string {
	lines := strings.Split(content, "\n")
	kept := make([]string, 0, len(lines))
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		trimmed = strings.TrimLeft(trimmed, "-*>#*` ")
		if trimmed == "" {
			kept = append(kept, ln)
			continue
		}
		drop := false
		for _, mark := range legacyLimitMarks {
			if strings.Contains(trimmed, mark) {
				drop = true
				break
			}
		}
		if !drop {
			kept = append(kept, ln)
		}
	}
	out := strings.TrimSpace(strings.Join(kept, "\n"))
	// 净化后只剩孤立段落标题(如"**说明:**")时整体丢弃
	out = strings.Trim(strings.TrimSpace(out), "*` ")
	return out
}

// agentChat SSE 问答(agent 工具循环版):模型边推理边调工具查库,流式输出正文;
// 统计摘要取自案件统计缓存,百万笔案件不再全量加载
func (s *Server) agentChat(c *gin.Context, caseID int64, question, model string) {
	e, err := s.computeStats(caseID)
	if err != nil || e == nil {
		sseStart(c)
		sseWrite(c, gin.H{"type": "error", "message": "统计计算失败: " + err.Error()})
		return
	}
	statsText := e.StatsText

	sysPrompt := analyzer.ChatSystemPrompt + `

【系统现状声明(优先级最高)】
- 当前系统已升级为全库实时检索:你拥有 query_transactions 等工具,可查询本案任意条件、任意时间窗的全部流水,不存在"最多50条""大额优先"之类检索限制;
- 历史对话中若出现"检索片段/数据缺口/建议调取流水/我无法控制检索"等说法,均为旧版系统行为的过时描述,一律忽略,严禁在回答中复述或解释这些限制;
- 当用户质疑数据完整性(如"为什么说没有""为什么只有这些""为什么检索受限")时:立即用工具全量查询相关时段/对象,给出完整结果,并说明当前系统支持全量查询;严禁回答"数据未提供""明细不完整""建议调取"。

【数据查询工具使用规范】
- 你可实时调用工具查询本案流水数据库;凡涉及具体交易记录、时间窗口、账号、对手、金额区间的数据,必须以工具返回为准,严禁凭记忆或预注入数据推断,严禁以"数据未提供/建议调取流水"拒绝回答;
- "某笔交易前后N分钟/当天/某时间窗口"类问题:先从对话上下文确定基准交易的确切时间与账号,再用 query_transactions 传入 time_start/time_end 查询窗口内全部交易(注意:窗口内每一条都要列出,包括小额);
- 查指定卡/账号 → query_transactions(account=...) 或 account_stats;查指定人 → counterparty_stats(模糊匹配时在回答中注明实际命中名);
- 查某人的电话/住址/工作单位/身份证号 → person_lookup(数据来自上传的人员信息表);
- 统计类问题优先调用 case_overview 获取清洗后口径的全案指标;
- 回答中的数字必须与工具返回完全一致;逐条完整输出,严禁省略("等""部分""其余从略"均禁止)。`
	if s.Cfg.DirectQueryMode {
		sysPrompt += `
【直接查询模式(已开启)】用户明确查询具体数据时:1.直接逐条完整输出结果(表格/列表);2.严禁任何省略;3.严禁附加分析建议、风险提示或下一步建议(用户明确要求时除外);4.数字与数据完全一致;5.数据不足时说明实际条数与原因。`
	}

	env := crenv.Capture()
	client := cllm.NewClient(cllm.ClientOptions{Environment: env, BaseURL: s.Cfg.APIBase, APIKey: s.Cfg.APIKey})

	// 历史对话(原始问答文本,净化旧版"检索受限"说明)+ 本轮问题(附清洗后统计背景)
	history, _ := s.DB.ListChat(caseID, 10)
	var msgs []cmsg.Message
	for _, h := range history {
		if h.Role == "user" {
			if m, err := cmsg.CreateUserMessage(h.Content, nil); err == nil {
				msgs = append(msgs, *m)
			}
		} else if h.Role == "assistant" {
			content := sanitizeHistory(h.Content)
			if content == "" {
				continue
			}
			var m cmsg.Message
			raw, _ := json.Marshal(map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"role": "assistant",
					"content": []map[string]any{
						{"type": "text", "text": content},
					},
				},
			})
			if json.Unmarshal(raw, &m) == nil {
				msgs = append(msgs, m)
			}
		}
	}
	userCtx := "【案件统计背景(数据清洗后口径,详细指标可调 case_overview)】\n" + statsText +
		"\n\n【办案人员提问】" + question
	cur, err := cmsg.CreateUserMessage(userCtx, nil)
	if err == nil {
		msgs = append(msgs, *cur)
	}

	temp := 0.4
	params := &cquery.Params{
		Environment:       env,
		Client:            client,
		Model:             model,
		SystemPrompt:      []string{sysPrompt},
		Messages:          msgs,
		ToolCtx:           &ctools.Context{Environment: env, Tools: s.buildAgentTools(caseID, statsText), MainLoopModel: model},
		MaxTurns:          16,
		MaxOutputTokens:   16384,
		ConfigureRequest:  func(r *cllm.Request) error { r.Temperature = &temp; return nil },
	}

	sseStart(c)
	sseWrite(c, gin.H{"type": "meta", "model": model})

	var answer strings.Builder
	emit := func(out cquery.Output) bool {
		if len(out.StreamEvent) == 0 {
			return true
		}
		var ev struct {
			Type  string `json:"type"`
			Delta *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			ContentBlock *struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content_block"`
		}
		if json.Unmarshal(out.StreamEvent, &ev) != nil {
			return true
		}
		switch {
		case ev.Type == "content_block_delta" && ev.Delta != nil && ev.Delta.Type == "text_delta" && ev.Delta.Text != "":
			answer.WriteString(ev.Delta.Text)
			sseWrite(c, gin.H{"type": "delta", "content": ev.Delta.Text})
		case ev.Type == "content_block_start" && ev.ContentBlock != nil && ev.ContentBlock.Type == "tool_use":
			sseWrite(c, gin.H{"type": "tool", "name": ev.ContentBlock.Name})
		}
		return true
	}
	term := cquery.Run(c.Request.Context(), params, emit)
	if term.Err != nil {
		sseWrite(c, gin.H{"type": "error", "message": "模型调用失败: " + term.Err.Error()})
		return
	}
	ans := strings.TrimSpace(answer.String())
	if ans == "" {
		ans = "(模型未返回正文,请重试或换一种问法)"
	}
	_ = s.DB.AddChat(caseID, "user", question)
	_ = s.DB.AddChat(caseID, "assistant", ans)
	sseWrite(c, gin.H{"type": "done", "content": ans})
}

// agentEnabled 是否走 agent 工具循环(需要 Anthropic 兼容通道 + Key)
func (s *Server) agentEnabled() bool {
	return s.Cfg.Provider == appLLM.ProviderAnthropic && s.Cfg.APIKey != ""
}
