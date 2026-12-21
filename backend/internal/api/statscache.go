package api

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/analyzer"
)

// 案件统计缓存:百万笔级案件全量重算约 30s / 上 GB 内存,
// stats 总览、自主研判、智能问答共用一份缓存;数据指纹(流水 MAX(id)+文件数)
// 或分析口径(清洗开关、快进快出阈值)变化时自动失效重算。

// statsFingerprint 数据 + 口径指纹
func (s *Server) statsFingerprint(id int64) string {
	maxTxn, nFiles := s.DB.CaseFingerprint(id)
	return fmt.Sprintf("t%d/f%d/c%t%t%t%t/%d", maxTxn, nFiles,
		s.Cfg.DedupeByRef, s.Cfg.MergeInternal, s.Cfg.ExcludeHedge, s.Cfg.ExcludeDaily,
		s.Cfg.FastFlowMinutes)
}

// computeStats 取案件统计(带缓存);数据未变时直接命中
func (s *Server) computeStats(id int64) (*cachedStats, error) {
	fp := s.statsFingerprint(id)
	s.statMu.Lock()
	if e := s.statCach[id]; e != nil && e.key == fp {
		s.statMu.Unlock()
		return e, nil
	}
	s.statMu.Unlock()

	t0 := time.Now()
	txns, err := s.DB.AllTransactionsNoRaw(id)
	if err != nil {
		return nil, err
	}
	t1 := time.Now()
	owner := s.DB.DistinctOwner(id)
	clean := analyzer.Clean(txns, analyzer.CleanConfig{
		DedupeByRef: s.Cfg.DedupeByRef, MergeInternal: s.Cfg.MergeInternal,
		ExcludeHedge: s.Cfg.ExcludeHedge, ExcludeDaily: s.Cfg.ExcludeDaily,
	})
	t2 := time.Now()
	st := analyzer.Analyze(clean.Kept, owner, s.Cfg.FastFlowMinutes)
	t3 := time.Now()
	st.CleanRemovals = clean.Removals
	st.CleanNote = clean.CleanSummaryText()
	log.Printf("[perf] case=%d load=%v clean=%v analyze=%v n=%d", id, t1.Sub(t0), t2.Sub(t1), t3.Sub(t2), len(txns))

	e := &cachedStats{
		key:       fp,
		StatsText: clean.CleanSummaryText() + st.ToPromptText(),
		Analyze:   st,
		TxnCount:  len(txns),
	}
	e.ST, _ = json.Marshal(gin.H{"ok": true, "data": st})
	s.statMu.Lock()
	s.statCach[id] = e
	s.statMu.Unlock()
	return e, nil
}
