package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// listAccounts GET /api/cases/:id/accounts —— 卡(账户)维度聚合,多卡批量流水的主体视图
func (s *Server) listAccounts(c *gin.Context) {
	id := paramID(c)
	accs, err := s.DB.ListAccounts(id)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, accs)
}

// setCardOwner POST /api/cases/:id/card-owner —— 手动命名卡主
func (s *Server) setCardOwner(c *gin.Context) {
	id := paramID(c)
	var req struct {
		Account string `json:"account" binding:"required"`
		Owner   string `json:"owner" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "参数错误")
		return
	}
	if err := s.DB.SetCardOwner(id, strings.TrimSpace(req.Account), strings.TrimSpace(req.Owner)); err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, gin.H{"account": req.Account, "owner": req.Owner})
}

// listEntityNames GET /api/cases/:id/entity-names —— AI 回答实体高亮用的高频对手户名
func (s *Server) listEntityNames(c *gin.Context) {
	id := paramID(c)
	ok(c, gin.H{"names": s.DB.DistinctCounterNames(id, 300)})
}
