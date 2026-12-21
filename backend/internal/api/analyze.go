package api

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/analyzer"
	"fund-analysis/internal/llm"
	"fund-analysis/internal/store"
)

// briefOf store.Transaction → 研判采样摘要
func briefOf(t store.Transaction) analyzer.TxnBrief {
	return analyzer.TxnBrief{
		Time:      t.TradeTime.Format("2006-01-02 15:04:05"),
		Direction: t.Direction,
		Amount:    t.Amount,
		Counter:   t.CounterName,
		Summary:   t.Summary,
	}
}

// sseStart 初始化 SSE 响应头
func sseStart(c *gin.Context) {
	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()
}

func sseWrite(c *gin.Context, payload any) {
	b, _ := json.Marshal(payload)
	_, _ = c.Writer.Write(append([]byte("data: "), append(b, '\n', '\n')...))
	c.Writer.Flush()
}

// analyze 自主分析:Go 统计指标 + 采样明细 → LLM 流式生成研判报告(SSE)
func (s *Server) analyze(c *gin.Context) {
	id := paramID(c)
	cs, found, err := s.DB.GetCase(id)
	if err != nil || !found {
		fail(c, 404, "案件不存在")
		return
	}
	e, err := s.computeStats(id)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	if e.TxnCount == 0 {
		fail(c, 400, "案件尚无流水数据,请先上传")
		return
	}
	st := e.Analyze

	// 组装可疑明细采样:快进快出 + 规避金额 + 黑话命中 + TOP 大额(总量控制)
	var samples []analyzer.TxnBrief
	for _, f := range st.FastFlows {
		samples = append(samples, f.In, f.Out)
	}
	for _, kw := range st.KeywordHits {
		samples = append(samples, kw.Txns...)
	}
	for i := range st.EvadeTxns {
		samples = append(samples, briefOf(st.EvadeTxns[i]))
	}
	for i := range st.TopIn {
		samples = append(samples, briefOf(st.TopIn[i]))
	}
	for i := range st.TopOut {
		samples = append(samples, briefOf(st.TopOut[i]))
	}
	if len(samples) > 60 {
		samples = samples[:60]
	}

	model := s.modelFromQuery(c)
	prompt := analyzer.BuildAnalyzePrompt(cs.Name, cs.CaseNo, e.StatsText, samples)

	sseStart(c)
	sseWrite(c, gin.H{"type": "meta", "model": model, "txn_count": e.TxnCount})

	var report string
	_, err = s.LLM.ChatStream(model, []llm.Message{
		{Role: "system", Content: analyzer.AnalyzeSystemPrompt},
		{Role: "user", Content: prompt},
	}, &llm.Options{Temperature: 0.4, NumCtx: 16384}, func(delta string) {
		report += delta
		sseWrite(c, gin.H{"type": "delta", "content": delta})
	})
	if err != nil {
		sseWrite(c, gin.H{"type": "error", "message": "模型调用失败: " + err.Error()})
		return
	}
	if report != "" {
		_ = s.DB.UpdateReport(id, report)
	}
	sseWrite(c, gin.H{"type": "done", "content": report})
}
