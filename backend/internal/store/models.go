package store

import "time"

// Case 分析案件
type Case struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CaseNo    string    `json:"case_no"`
	Note      string    `json:"note"`
	ReportMD  string    `json:"report_md"`  // 最近一次自主分析生成的研判报告
	SourceRef string    `json:"source_ref"` // 宿主中案件的标识;由宿主提供案件时非空,独立运行时建立的案件为空
	CreatedAt time.Time `json:"created_at"`
}

// FileMeta 上传的流水文件及解析结果元信息
type FileMeta struct {
	ID         int64     `json:"id"`
	CaseID     int64     `json:"case_id"`
	Filename   string    `json:"filename"`
	FileType   string    `json:"file_type"`  // csv/xlsx/pdf/txt
	Kind       string    `json:"kind"`       // txn=流水 / person=人员信息
	Count      int       `json:"count"`      // 解析出交易笔数
	Confidence float64   `json:"confidence"` // 解析置信度 0~1
	Method     string    `json:"method"`     // rule=规则解析 / ai=AI兜底
	Owner      string    `json:"owner"`      // 识别出的账户主体户名
	TimeRange  string    `json:"time_range"` // 覆盖时间范围
	Message    string    `json:"message"`    // 解析备注(如失败原因)
	MD5        string    `json:"md5"`        // 原件内容摘要(证据留存)
	StoredPath string    `json:"-"`          // 留存原件文件名(位于 upload_dir)
	CreatedAt  time.Time `json:"created_at"`
}

// Transaction 统一流水记录(任意来源解析后的归一化结构)
type Transaction struct {
	ID             int64     `json:"id"`
	CaseID         int64     `json:"case_id"`
	FileID         int64     `json:"file_id"`
	TradeTime      time.Time `json:"trade_time"`
	Direction      string    `json:"direction"` // in=收入 out=支出
	Amount         float64   `json:"amount"`
	Balance        float64   `json:"balance"`
	OwnAccount     string    `json:"own_account"` // 本方操作卡号/账号(多账户批量流水区分主体)
	CounterName    string    `json:"counter_name"`
	CounterAccount string    `json:"counter_account"`
	CounterBank    string    `json:"counter_bank"`
	Summary        string    `json:"summary"`
	Channel        string    `json:"channel"`
	Ref            string    `json:"ref"` // 交易流水号(换卡重复账目去重用)
	Raw            string    `json:"raw"`
}

// ChatMessage 问答历史
type ChatMessage struct {
	ID        int64     `json:"id"`
	CaseID    int64     `json:"case_id"`
	Role      string    `json:"role"` // user/assistant
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}
