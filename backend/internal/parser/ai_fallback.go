package parser

import (
	"encoding/json"
	"fmt"
	"strings"

	"fund-analysis/internal/llm"
	"fund-analysis/internal/store"
)

// AIFallback AI 兜底解析器:规则解析置信度不足时,把原文交给大模型结构化
type AIFallback struct {
	Client *llm.Client
	Model  string
	// OnProgress 每完成一个批次回调(done/total),用于 WS 进度推送
	OnProgress func(done, total int)
}

const aiParseSystem = `你是银行流水结构化解析引擎。用户给你一段从文件中提取的资金流水原始文本(格式未知,可能是银行电子回单、支付宝/微信账单、不规则表格文本),请把其中每一笔交易解析为 JSON。
只输出 JSON 对象,格式:{"transactions":[{"time":"2024-03-01 14:23:00","direction":"in或out","amount":1234.56,"balance":0,"counter_name":"对方户名","counter_account":"对方账号","counter_bank":"对方开户行","summary":"摘要或备注"}]}。
规则:
1. direction: 收入/转入/贷方/存入为"in",支出/转出/借方/消费为"out",无法判断时按金额正负推断。
2. amount 必须是数字(单位元),去掉货币符号和千分位。
3. time 尽量还原为"YYYY-MM-DD HH:MM:SS"格式,文本中只有日期时补"00:00:00"。
4. 文本中出现的账户主体本人姓名不要作为 counter_name;无法确定的字段填空字符串。
5. 忽略表头、合计、页脚等非交易行;宁可漏掉模糊行,不要编造。`

const aiBatchSize = 40 // 每批原始行数,控制单次请求 token
const aiMaxLines = 800 // AI 兜底行数上限(20 批),更大文件拒绝兜底防止数小时卡死

type aiTxn struct {
	Time           string `json:"time"`
	Direction      string `json:"direction"`
	Amount         any    `json:"amount"`
	Balance        any    `json:"balance"`
	CounterName    string `json:"counter_name"`
	CounterAccount string `json:"counter_account"`
	CounterBank    string `json:"counter_bank"`
	Summary        string `json:"summary"`
}

// ParseText 对原始文本做分批 AI 结构化,onProgress 报告批次进度。
// 行数超过 aiMaxLines 时拒绝兜底:大批次 LLM 调用耗时数小时,宁可失败提示人工处理
func (a *AIFallback) ParseText(text string, onProgress func(done, total int)) ([]store.Transaction, error) {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("无可解析文本")
	}
	if len(lines) > aiMaxLines {
		return nil, fmt.Errorf("文件过大(约 %d 行)且规则解析失败,AI 兜底仅支持 %d 行以内;请核对表头格式或拆分文件",
			len(lines), aiMaxLines)
	}
	total := (len(lines) + aiBatchSize - 1) / aiBatchSize
	var out []store.Transaction
	for i := 0; i < len(lines); i += aiBatchSize {
		end := i + aiBatchSize
		if end > len(lines) {
			end = len(lines)
		}
		batch := strings.Join(lines[i:end], "\n")
		user := fmt.Sprintf("第 %d/%d 批,解析以下流水文本:\n%s", i/aiBatchSize+1, total, batch)
		content, err := a.Client.ChatJSON(a.Model, []llm.Message{
			{Role: "system", Content: aiParseSystem},
			{Role: "user", Content: user},
		}, &llm.Options{Temperature: 0.1, NumCtx: 8192})
		if err != nil {
			if onProgress != nil {
				onProgress(i/aiBatchSize+1, total)
			}
			return out, err
		}
		var parsed struct {
			Transactions []aiTxn `json:"transactions"`
		}
		if err := json.Unmarshal([]byte(content), &parsed); err != nil {
			// 尝试从文本中抠出 JSON 数组容错
			s := strings.Index(content, "{")
			e := strings.LastIndex(content, "}")
			if s >= 0 && e > s {
				_ = json.Unmarshal([]byte(content[s:e+1]), &parsed)
			}
		}
		for _, t := range parsed.Transactions {
			amt, ok := jsonFloat(t.Amount)
			if !ok || amt <= 0 {
				continue
			}
			tt, ok := ParseTime(t.Time)
			if !ok {
				continue
			}
			dir := t.Direction
			if dir != "in" && dir != "out" {
				dir = ParseDirection(t.Direction)
			}
			if dir == "" {
				dir = "out"
			}
			bal, _ := jsonFloat(t.Balance)
			out = append(out, store.Transaction{
				TradeTime:      tt,
				Direction:      dir,
				Amount:         amt,
				Balance:        bal,
				CounterName:    t.CounterName,
				CounterAccount: t.CounterAccount,
				CounterBank:    t.CounterBank,
				Summary:        t.Summary,
				Raw:            "",
			})
		}
		if onProgress != nil {
			onProgress(i/aiBatchSize+1, total)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("AI 未能从文本中解析出任何交易")
	}
	return out, nil
}
