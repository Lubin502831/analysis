package api

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"fund-analysis/internal/parser"
	"fund-analysis/internal/store"

	"github.com/gin-gonic/gin"
)

// 主程序直接提供流水和人员:由插件(Java 侧)调用,不经过页面。
//
//	POST /api/host/transactions        提交一批流水
//	POST /api/host/transactions/clear  清掉主程序提供给某个案件的全部流水
//	POST /api/host/persons             提交一批人员
//	POST /api/host/persons/clear       清掉主程序提供给某个案件的全部人员
//
// 主程序提供的流水按户名归到同一个"来源"下(页面上相当于原先的一个文件)。
// replace 为 true 时,写入这一批之前先清掉主程序先前提供给这个案件的全部流水(人员同理)。

const (
	hostMaxRowsPerBatch = 20000    // 单批最多笔数
	hostMaxBodyBytes    = 64 << 20 // 单个请求的最大体积
)

type hostCaseRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Number string `json:"number"`
	Note   string `json:"note"`
}

// hostTxnRow 主程序交来的一笔流水。字段与 store.Transaction 一一对应;
// 交易时间、收支方向、金额必填,其余可以省略
type hostTxnRow struct {
	TradeTime      string  `json:"trade_time"`      // 交易时间,如 2024-03-11 09:30:00
	Direction      string  `json:"direction"`       // 收支方向:in/out,或 收/支、收入/支出、贷/借 等写法
	Amount         float64 `json:"amount"`          // 交易金额(正数;带符号时取绝对值)
	Balance        float64 `json:"balance"`         // 交易后余额
	OwnAccount     string  `json:"own_account"`     // 本方账号/卡号
	CounterName    string  `json:"counter_name"`    // 对手户名
	CounterAccount string  `json:"counter_account"` // 对方账号
	CounterBank    string  `json:"counter_bank"`    // 对方开户行
	Summary        string  `json:"summary"`         // 摘要/交易类型
	Channel        string  `json:"channel"`         // 交易渠道
	Ref            string  `json:"ref"`             // 交易流水号(重复账目去重用)
	Raw            string  `json:"raw"`             // 原始记录(可选,检索用)
}

type hostTxnBatch struct {
	Case    hostCaseRef  `json:"case"`
	Replace bool         `json:"replace"` // 全量替换的第一批传 true
	Last    bool         `json:"last"`    // 这次交付的最后一批传 true(插件据此预热统计)
	Owner   string       `json:"owner"`   // 这批流水的本方户名;为空时归到"主程序提供的流水"
	Rows    []hostTxnRow `json:"rows"`
}

var hostTimeLayouts = []string{
	"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04",
	"2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05.999999999Z07:00", "2006-01-02",
}

// parseHostTime 解析主程序交来的交易时间(按本地时区);与上传解析一样不带时区信息
func parseHostTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range hostTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// hostDirection 收支方向:in/out 之外也接受流水里常见的明确写法;认不出返回 ""。
// 不像上传文件那样按"含收/支/借字"去猜:主程序交来的写法认不出时,让它知道并改正
func hostDirection(s string) string {
	return parser.ExactDirection(s)
}

// hostCase 按主程序案件标识找到(或建立)案件。带了名称就以主程序给的为准同步,没带则不改动已有的
func (s *Server) hostCase(ref hostCaseRef) (int64, error) {
	id := strings.TrimSpace(ref.ID)
	name := strings.TrimSpace(ref.Name)
	if name == "" {
		name = strings.TrimSpace(ref.Number)
	}
	if name != "" {
		caseID, _, err := s.DB.OpenCase(id, name, strings.TrimSpace(ref.Number), strings.TrimSpace(ref.Note))
		return caseID, err
	}
	return s.DB.EnsureCaseByRef(id, "")
}

func (s *Server) hostTransactions(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, hostMaxBodyBytes)
	var req hostTxnBatch
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Case.ID) == "" {
		fail(c, http.StatusBadRequest, "缺少主程序案件标识")
		return
	}
	if len(req.Rows) > hostMaxRowsPerBatch {
		fail(c, http.StatusRequestEntityTooLarge, fmt.Sprintf("单批最多 %d 笔,请分批提交", hostMaxRowsPerBatch))
		return
	}
	caseID, err := s.hostCase(req.Case)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}

	txns := make([]store.Transaction, len(req.Rows))
	for i, row := range req.Rows {
		when, ok := parseHostTime(row.TradeTime)
		if !ok {
			fail(c, http.StatusBadRequest, fmt.Sprintf("第 %d 笔:交易时间无效(%s)", i+1, row.TradeTime))
			return
		}
		dir := hostDirection(row.Direction)
		if dir == "" {
			fail(c, http.StatusBadRequest, fmt.Sprintf("第 %d 笔:收支方向无效(%s),应为 in/out 或 收/支", i+1, row.Direction))
			return
		}
		amount := math.Abs(row.Amount)
		if amount == 0 || math.IsInf(amount, 0) || math.IsNaN(amount) {
			fail(c, http.StatusBadRequest, fmt.Sprintf("第 %d 笔:金额无效", i+1))
			return
		}
		txns[i] = store.Transaction{
			TradeTime:      when,
			Direction:      dir,
			Amount:         amount,
			Balance:        row.Balance,
			OwnAccount:     strings.TrimSpace(row.OwnAccount),
			CounterName:    strings.TrimSpace(row.CounterName),
			CounterAccount: strings.TrimSpace(row.CounterAccount),
			CounterBank:    strings.TrimSpace(row.CounterBank),
			Summary:        strings.TrimSpace(row.Summary),
			Channel:        strings.TrimSpace(row.Channel),
			Ref:            strings.TrimSpace(row.Ref),
			Raw:            row.Raw,
		}
	}
	received, total, err := s.DB.ImportHostTransactions(caseID, strings.TrimSpace(req.Owner), req.Replace, txns)
	if err != nil {
		fail(c, 500, "流水入库失败: "+err.Error())
		return
	}
	if req.Last {
		// 后台预热统计缓存:页面刷新后打开总览即命中缓存(与上传解析完成后的做法一致)
		go func() { _, _ = s.computeStats(caseID) }()
	}
	ok(c, gin.H{"case_id": caseID, "received": received, "total": total})
}

func (s *Server) hostClearTransactions(c *gin.Context) {
	var req struct {
		Case hostCaseRef `json:"case"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Case.ID) == "" {
		fail(c, http.StatusBadRequest, "缺少主程序案件标识")
		return
	}
	caseID, found, err := s.DB.CaseByRef(strings.TrimSpace(req.Case.ID))
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	if found {
		if err = s.DB.ClearHostTransactions(caseID); err != nil {
			fail(c, 500, "清空流水失败: "+err.Error())
			return
		}
	}
	ok(c, gin.H{"case_id": caseID})
}

// hostPersonAttr 主程序交来的一条人员属性。kind 取 phone/address/employer/email/birth/id_type/other;
// 电话不细分(vtype 为空)时后端按号码形态判断
type hostPersonAttr struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
	VType string `json:"vtype"`
}

// hostPersonRow 主程序交来的一条人员信息:姓名必填,证照号码和属性可以省略
type hostPersonRow struct {
	Name  string           `json:"name"`
	IDNo  string           `json:"id_no"`
	Attrs []hostPersonAttr `json:"attrs"`
}

type hostPersonBatch struct {
	Case    hostCaseRef     `json:"case"`
	Replace bool            `json:"replace"` // 全量替换的第一批传 true
	Rows    []hostPersonRow `json:"rows"`
}

// hostPersonKinds 人员属性的类型
var hostPersonKinds = map[string]bool{
	"phone": true, "address": true, "employer": true, "email": true, "birth": true, "id_type": true, "other": true,
}

func (s *Server) hostPersons(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, hostMaxBodyBytes)
	var req hostPersonBatch
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "请求格式错误: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Case.ID) == "" {
		fail(c, http.StatusBadRequest, "缺少主程序案件标识")
		return
	}
	if len(req.Rows) > hostMaxRowsPerBatch {
		fail(c, http.StatusRequestEntityTooLarge, fmt.Sprintf("单批最多 %d 条,请分批提交", hostMaxRowsPerBatch))
		return
	}
	persons := make([]store.PersonInput, len(req.Rows))
	for i, row := range req.Rows {
		name := strings.TrimSpace(row.Name)
		if name == "" {
			fail(c, http.StatusBadRequest, fmt.Sprintf("第 %d 条:姓名不能为空", i+1))
			return
		}
		attrs := make([]store.PersonAttr, 0, len(row.Attrs))
		for _, a := range row.Attrs {
			value := strings.TrimSpace(a.Value)
			if value == "" {
				continue
			}
			kind := strings.ToLower(strings.TrimSpace(a.Kind))
			if kind == "" {
				kind = "other"
			}
			if !hostPersonKinds[kind] {
				fail(c, http.StatusBadRequest, fmt.Sprintf("第 %d 条:属性类型无效(%s),应为 phone/address/employer/email/birth/id_type/other",
					i+1, a.Kind))
				return
			}
			vtype := strings.TrimSpace(a.VType)
			if kind == "phone" && vtype == "" {
				vtype = parser.PhoneType(value)
			}
			attrs = append(attrs, store.PersonAttr{Kind: kind, Value: value, VType: vtype})
		}
		persons[i] = store.PersonInput{Name: name, IDNo: strings.TrimSpace(row.IDNo), Attrs: attrs}
	}
	caseID, err := s.hostCase(req.Case)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	received, total, err := s.DB.ImportHostPersons(caseID, req.Replace, persons)
	if err != nil {
		fail(c, 500, "人员信息入库失败: "+err.Error())
		return
	}
	ok(c, gin.H{"case_id": caseID, "received": received, "total": total})
}

func (s *Server) hostClearPersons(c *gin.Context) {
	var req struct {
		Case hostCaseRef `json:"case"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Case.ID) == "" {
		fail(c, http.StatusBadRequest, "缺少主程序案件标识")
		return
	}
	caseID, found, err := s.DB.CaseByRef(strings.TrimSpace(req.Case.ID))
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	if found {
		if err = s.DB.ClearHostPersons(caseID); err != nil {
			fail(c, 500, "清空人员信息失败: "+err.Error())
			return
		}
	}
	ok(c, gin.H{"case_id": caseID})
}
