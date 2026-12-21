package parser

import (
	"regexp"
	"strconv"
	"strings"
)

// 人员信息表解析:银行/公安调取的个人三要素扩展表(联系方式/住址/客户信息),
// 表头不固定,按关键词映射到统一字段;上传时与流水自动分流。

// PersonValue 一条人员属性(电话细分 vtype: mobile/tel/other)
type PersonValue struct {
	Value string `json:"value"`
	VType string `json:"vtype,omitempty"`
}

// PersonRow 一行人员信息(同人可多行,入库时按 证照号码>姓名 合并)
type PersonRow struct {
	Name      string        `json:"name"`
	IDNo      string        `json:"id_no"`
	IDType    string        `json:"id_type"`
	Birth     string        `json:"birth"`
	Phones    []PersonValue `json:"phones"`
	Addresses []PersonValue `json:"addresses"`
	Employers []PersonValue `json:"employers"`
	Emails    []PersonValue `json:"emails"`
	Others    []PersonValue `json:"others"`
}

// PersonDoc 人员信息文件解析结果
type PersonDoc struct {
	Rows       []PersonRow
	MappedCols map[string]int // 统一字段 → 列号(诊断用)
}

// 人员表头关键词(命中任一即映射;顺序即优先级)
var personHeaderKeywords = map[string][]string{
	"name":     {"开户名称", "客户名称", "户名", "姓名", "客户名"},
	"id_no":    {"证照号码", "身份证号码", "身份证号", "证件号码", "证件号"},
	"id_type":  {"证照类型", "证件类型"},
	"birth":    {"出生日期", "出生时间"},
	"phone":    {"联系电话", "住宅电话", "单位电话", "手机号码", "移动电话", "联系方式", "手机号", "手机", "电话", "传真"},
	"address":  {"住宅地址", "户籍地址", "单位地址", "通讯地址", "联系地址", "家庭住址", "住址", "地址"},
	"employer": {"工作单位名称", "工作单位", "单位名称", "工作单位性质", "职业"},
	"email":    {"邮箱地址", "电子邮箱", "电子邮件", "邮箱", "email"},
}

// 流水表特征词:命中则不是人员表(防止把流水误判为人员信息)
var txnHeaderMarks = []string{
	"交易时间", "交易日期", "记账日期", "交易金额", "发生金额", "收入", "支出",
	"借方", "贷方", "收付", "余额", "对手", "交易类型", "摘要", "借贷",
}

// mapPersonHeader 把表头行映射为 统一字段→列号
func mapPersonHeader(header []string) map[string]int {
	m := map[string]int{}
	for i, raw := range header {
		h := normalizeCell(raw)
		if h == "" {
			continue
		}
		for field, kws := range personHeaderKeywords {
			if _, dup := m[field]; dup {
				continue
			}
			for _, kw := range kws {
				if strings.Contains(h, kw) {
					m[field] = i
					break
				}
			}
		}
	}
	return m
}

// IsPersonTable 判定二维表是否为人员信息表:有 姓名+证照号码 两列,且无流水特征列
func IsPersonTable(rows [][]string) bool {
	if len(rows) == 0 {
		return false
	}
	header := rows[0]
	for _, h := range header {
		h = normalizeCell(h)
		for _, mark := range txnHeaderMarks {
			if strings.Contains(h, mark) {
				return false
			}
		}
	}
	m := mapPersonHeader(header)
	_, hasName := m["name"]
	_, hasID := m["id_no"]
	return hasName && hasID
}

// multiColsOf phone/address 类字段可对应多列(住宅电话+单位电话、住宅地址+户籍地址),
// 扫描表头返回 field → 列号列表
func multiColsOf(header []string) map[string][]int {
	out := map[string][]int{"phone": {}, "address": {}}
	for i, raw := range header {
		h := normalizeCell(raw)
		if h == "" {
			continue
		}
		for field := range out {
			for _, kw := range personHeaderKeywords[field] {
				if strings.Contains(h, kw) {
					out[field] = append(out[field], i)
					break
				}
			}
		}
	}
	return out
}

// ParsePersonRows 解析人员信息表(表头不固定;值做全角归一/去噪)
func ParsePersonRows(rows [][]string) *PersonDoc {
	doc := &PersonDoc{MappedCols: map[string]int{}}
	if len(rows) == 0 {
		return doc
	}
	m := mapPersonHeader(rows[0])
	doc.MappedCols = m
	if _, ok := m["name"]; !ok {
		return doc
	}
	multi := multiColsOf(rows[0])
	mappedCols := map[int]bool{}
	for _, col := range m {
		mappedCols[col] = true
	}
	for _, cols := range multi {
		for _, col := range cols {
			mappedCols[col] = true
		}
	}
	for _, row := range rows[1:] {
		get := func(field string) string {
			if col, ok := m[field]; ok && col < len(row) {
				return normalizeCell(row[col])
			}
			return ""
		}
		pr := PersonRow{
			Name:   get("name"),
			IDNo:   get("id_no"),
			IDType: get("id_type"),
			Birth:  get("birth"),
		}
		if pr.Name == "" || strings.Contains(pr.Name, "合计") {
			continue
		}
		collect := func(field string, dest *[]PersonValue) {
			for _, col := range multi[field] {
				if col >= len(row) {
					continue
				}
				if v := normalizeCell(row[col]); v != "" {
					pv := PersonValue{Value: v}
					if field == "phone" {
						pv.VType = phoneType(v)
					}
					*dest = append(*dest, pv)
				}
			}
		}
		collect("phone", &pr.Phones)
		collect("address", &pr.Addresses)
		if v := get("employer"); v != "" {
			pr.Employers = append(pr.Employers, PersonValue{Value: v})
		}
		if v := get("email"); v != "" {
			pr.Emails = append(pr.Emails, PersonValue{Value: v})
		}
		// 未映射列有值时收进 Others(列名:值),不丢信息
		for i, raw := range row {
			v := normalizeCell(raw)
			if v == "" || mappedCols[i] {
				continue
			}
			h := ""
			if i < len(rows[0]) {
				h = normalizeCell(rows[0][i])
			}
			pr.Others = append(pr.Others, PersonValue{Value: h + ":" + v})
		}
		if len(pr.Phones)+len(pr.Addresses)+len(pr.Employers)+len(pr.Emails)+len(pr.Others) == 0 && pr.IDNo == "" {
			continue // 整行无有效信息
		}
		doc.Rows = append(doc.Rows, pr)
	}
	return doc
}

var reFullWidth = regexp.MustCompile(`[０-９]`)

// normalizeCell 单元格清洗:去引号/制表符/首尾空白,全角数字转半角
func normalizeCell(s string) string {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), `"`))
	s = reFullWidth.ReplaceAllStringFunc(s, func(r string) string {
		return strconv.Itoa(int(r[2]) - 0x90 + 0x30)
	})
	s = strings.NewReplacer("　", " ").Replace(s)
	if strings.Contains(s, "同上") {
		return "" // "同上"指向不明,丢弃
	}
	return s
}

var (
	reMobile  = regexp.MustCompile(`^1\d{10}$`)
	reDigits  = regexp.MustCompile(`^\d+$`)
	reDateLen = regexp.MustCompile(`^(19|20)\d{2}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])$`)
	reDateRng = regexp.MustCompile(`^(19|20)\d{6}\s*-+\s*(19|20)\d{6}$`)
)

// phoneType 电话值分类:mobile=手机,tel=座机,other=疑似证件有效期等杂值
func phoneType(v string) string {
	if reMobile.MatchString(v) {
		return "mobile"
	}
	if reDateRng.MatchString(v) || reDateLen.MatchString(v) {
		return "other"
	}
	if reDigits.MatchString(v) {
		return "tel" // 7~8 位座机短号或带区号
	}
	if strings.Contains(v, "-") || strings.Contains(v, "转") {
		return "tel"
	}
	return "other"
}

// PhoneType 电话值分类,给主程序直接提供的电话号码用(分类规则同上传解析)
func PhoneType(v string) string {
	return phoneType(v)
}

// ParsePersonFile 从文件字节解析人员信息表;ok=false 表示不是人员表(走流水解析)
func ParsePersonFile(filename string, data []byte) (doc *PersonDoc, ok bool, err error) {
	rows, _, err := sniffRows(filename, data)
	if err != nil {
		return nil, false, err
	}
	if !IsPersonTable(rows) {
		return nil, false, nil
	}
	return ParsePersonRows(rows), true, nil
}

// LooksLikeTxnFile 粗判是否流水表(表头含交易特征词):
// 调证反馈包里的任务信息/账户信息/强制措施等元数据表会被人员/流水解析双双拒收,
// 提前识别可避免无谓的 AI 兜底调用与"解析失败"记录
func LooksLikeTxnFile(filename string, data []byte) bool {
	rows, _, err := sniffRows(filename, data)
	if err != nil || len(rows) == 0 {
		return false
	}
	// 流水表必须 时间类 与 金额/方向类 表头各至少命中一个;
	// "余额/币种"等账户元信息列不能单独作为流水依据(账户信息表也带余额)
	timeMarks := []string{"交易时间", "交易日期", "记账日期", "入账日期", "发生日期", "转账日期", "交易发生"}
	amtMarks := []string{"交易金额", "发生金额", "收入金额", "支出金额", "金额", "收入", "支出", "收付标志", "借贷", "收/付", "收支"}
	hasTime, hasAmt := false, false
	for _, h := range rows[0] {
		h = normalizeCell(h)
		for _, m := range timeMarks {
			if strings.Contains(h, m) {
				hasTime = true
			}
		}
		for _, m := range amtMarks {
			if strings.Contains(h, m) {
				hasAmt = true
			}
		}
	}
	return hasTime && hasAmt
}
