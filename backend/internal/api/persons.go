package api

import (
	"github.com/gin-gonic/gin"

	"fund-analysis/internal/store"
)

// listPersons 人员档案聚合:静态信息(电话/住址/单位)+ 本案流水联动(名下卡/对手交易)
func (s *Server) listPersons(c *gin.Context) {
	id := paramID(c)
	persons, err := s.DB.ListPersons(id)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}

	// 流水联动1:名下银行卡(卡主命名/文件卡主名 与人员姓名一致)
	accounts, _ := s.DB.ListAccounts(id)
	accByName := map[string][]gin.H{}
	for _, a := range accounts {
		if a.Name == "" {
			continue
		}
		accByName[a.Name] = append(accByName[a.Name], gin.H{
			"account": a.Account, "count": a.Count,
			"in_amt": a.InAmt, "out_amt": a.OutAmt, "net": a.Net,
		})
	}
	// 流水联动2:作为交易对手的统计
	counterAgg := s.DB.CounterAggByName(id)

	type personOut struct {
		store.PersonView
		Cards     []gin.H           `json:"cards"`
		AsCounter *store.CounterAgg `json:"as_counter"`
	}
	out := make([]personOut, 0, len(persons))
	for _, p := range persons {
		po := personOut{PersonView: p, Cards: []gin.H{}}
		po.Cards = accByName[p.Name]
		if a, ok := counterAgg[p.Name]; ok {
			agg := a
			po.AsCounter = &agg
		}
		out = append(out, po)
	}
	ok(c, out)
}
