package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// fileOwner PUT /api/files/:id —— 手动设置文件归属的账户主体(卡主)
func (s *Server) fileOwner(c *gin.Context) {
	var req struct {
		Owner string `json:"owner" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "户主不能为空")
		return
	}
	ids := parseIntIDs(c.Param("id"))
	if len(ids) == 0 {
		fail(c, http.StatusBadRequest, "文件ID错误")
		return
	}
	if err := s.DB.UpdateFileOwner(ids[0], req.Owner); err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, gin.H{"owner": req.Owner})
}

// fileGuessOwner POST /api/files/:id/guess-owner —— 按主卡号自动识别卡主
func (s *Server) fileGuessOwner(c *gin.Context) {
	ids := parseIntIDs(c.Param("id"))
	if len(ids) == 0 {
		fail(c, http.StatusBadRequest, "文件ID错误")
		return
	}
	acc := s.DB.MainAccountOfFile(ids[0])
	if acc == "" {
		fail(c, 400, "该文件交易未识别到本方卡号,无法自动判断卡主,请手动设置")
		return
	}
	tail := acc
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	owner := "卡主(尾号" + tail + ")"
	if err := s.DB.UpdateFileOwner(ids[0], owner); err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, gin.H{"owner": owner, "account": acc})
}
