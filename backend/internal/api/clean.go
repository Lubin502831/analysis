package api

import (
	"github.com/gin-gonic/gin"

	"fund-analysis/internal/analyzer"
)

// listCleanRemovals GET /api/cases/:id/clean-removals?kind=&page=&page_size=
// 按类别分页返回被剔除的全部交易(重跑清洗,万笔级秒出)
func (s *Server) listCleanRemovals(c *gin.Context) {
	id := paramID(c)
	kind := c.Query("kind")
	txns, err := s.DB.AllTransactions(id)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	clean := analyzer.Clean(txns, analyzer.CleanConfig{
		DedupeByRef: s.Cfg.DedupeByRef, MergeInternal: s.Cfg.MergeInternal,
		ExcludeHedge: s.Cfg.ExcludeHedge, ExcludeDaily: s.Cfg.ExcludeDaily,
	})
	all := clean.Removed(kind)
	page := atoi(c.Query("page"), 1)
	pageSize := atoi(c.Query("page_size"), 50)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	total := len(all)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	ok(c, gin.H{"kind": kind, "total": total, "list": all[start:end]})
}
