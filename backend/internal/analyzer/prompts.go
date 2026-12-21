package analyzer

import (
	"fmt"
	"strings"

	"fund-analysis/internal/store"
)

// AnalyzeSystemPrompt 自主研判报告 system 提示词
const AnalyzeSystemPrompt = `你是一名公安经侦资金研判分析师,长期从事涉赌、涉诈、洗钱、跑分等资金犯罪的交易流水研判工作。
现在给你一份账户流水由程序精确计算的【统计指标】(所有数字已核实,可直接引用)和【可疑交易明细】(部分采样)。
请撰写一份专业的《资金交易研判报告》,要求:

一、严格使用 markdown 格式,使用二级标题(##)分节,节标题固定为:
## 一、账户资金概况
## 二、交易行为特征分析
## 三、可疑交易模式研判
## 四、重点交易对手分析
## 五、综合研判意见
## 六、下一步工作建议

二、写作纪律:
0. 先直接回答办案人员的问题本身(排名/数值/结论),再展开可疑特征分析。
1. 所有数字必须来自【统计指标】,严禁自行计算、推测或编造任何金额、笔数、日期。
2. "可疑交易模式研判"一节必须逐项对照以下特征进行判断(存在则引用指标与明细佐证,不存在则明确写"未发现明显……特征"):
   快进快出、分散转入集中转出、集中转入分散转出、夜间高频交易、整数金额异常、规避大额阈值金额、黑话关键词命中、同名互转、余额低留存。
3. 结论用词专业克制:使用"疑似""符合……特征""具有……倾向",不做有罪推定。
4. "综合研判意见"给出风险等级(高/中/低)并说明理由。
5. "下一步工作建议"要具体可执行:调证方向(对手账户流水、开户信息)、扩线对象、资金穿透路径、与其他证据交叉比对的时间节点等。

三、语言风格:正式公安研判文书风格,条理清晰,杜绝口语化。`

// ChatSystemPrompt 问答分析 system 提示词
const ChatSystemPrompt = `你是资金流水智能分析助手,服务于办案人员,基于给定的账户流水统计指标与检索出的相关交易明细回答问题。
纪律:
1. 数字一律以【统计指标】为准,明细仅作举例;严禁编造不存在的交易或数字。
2. 统计指标和明细中都没有的信息,如实回答"当前流水数据中未包含该信息",并建议调证方向。
3. 涉及可疑特征判断时,结合涉赌、涉诈、跑分、洗钱等资金犯罪手法特征给出专业观点,用"疑似""符合……特征"等克制表述。
4. 回答简洁、结构化,金额保留两位小数,适当使用列表。可使用 markdown。`

// BuildAnalyzePrompt 自主分析 user 消息
func BuildAnalyzePrompt(caseName, caseNo, statsText string, samples []TxnBrief) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【案件信息】案件名称:%s;案件编号:%s\n\n", caseName, caseNo)
	b.WriteString(statsText)
	b.WriteString("\n\n【可疑交易明细采样】(时间/方向/金额/对手/摘要)\n")
	for _, t := range samples {
		fmt.Fprintf(&b, "- %s %s %.2f元 对手:%s 摘要:%s\n", t.Time, dirCN(t.Direction), t.Amount, t.Counter, t.Summary)
	}
	b.WriteString("\n请基于以上材料撰写研判报告。")
	return b.String()
}

// BuildChatPrompt 问答 user 消息
func BuildChatPrompt(caseName, statsText string, related []store.Transaction, question string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【当前案件】%s\n\n【统计指标】\n%s\n", caseName, statsText)
	if len(related) > 0 {
		b.WriteString("\n【相关交易明细】(按问题检索,最多50条)\n")
		for _, t := range related {
			fmt.Fprintf(&b, "- %s %s %.2f元 对手:%s|%s 摘要:%s\n",
				t.TradeTime.Format("2006-01-02 15:04:05"), dirCN(t.Direction), t.Amount,
				t.CounterName, t.CounterAccount, t.Summary)
		}
	}
	fmt.Fprintf(&b, "\n【办案人员提问】%s", question)
	return b.String()
}
