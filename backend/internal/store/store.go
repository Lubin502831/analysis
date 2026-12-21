package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store SQLite 存储
type Store struct {
	db *sql.DB
}

// Open 打开(必要时创建)数据库并建表
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite 单写者,避免锁冲突
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	ddl := `
CREATE TABLE IF NOT EXISTS cases (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  case_no TEXT DEFAULT '',
  note TEXT DEFAULT '',
  report_md TEXT DEFAULT '',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS files (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  case_id INTEGER NOT NULL,
  filename TEXT,
  file_type TEXT,
  count INTEGER DEFAULT 0,
  confidence REAL DEFAULT 0,
  method TEXT DEFAULT '',
  owner TEXT DEFAULT '',
  time_range TEXT DEFAULT '',
  message TEXT DEFAULT '',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_files_case ON files(case_id);
CREATE TABLE IF NOT EXISTS transactions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  case_id INTEGER NOT NULL,
  file_id INTEGER NOT NULL,
  trade_time DATETIME,
  direction TEXT,
  amount REAL,
  balance REAL,
  counter_name TEXT DEFAULT '',
  counter_account TEXT DEFAULT '',
  counter_bank TEXT DEFAULT '',
  summary TEXT DEFAULT '',
  channel TEXT DEFAULT '',
  raw TEXT DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_txn_case_time ON transactions(case_id, trade_time);
CREATE INDEX IF NOT EXISTS idx_txn_counter ON transactions(case_id, counter_name);
CREATE TABLE IF NOT EXISTS chat_history (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  case_id INTEGER NOT NULL,
  role TEXT,
  content TEXT,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_chat_case ON chat_history(case_id);
CREATE TABLE IF NOT EXISTS persons (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  case_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  id_no TEXT DEFAULT '',
  source TEXT NOT NULL DEFAULT 'upload',
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_persons_case ON persons(case_id);
CREATE INDEX IF NOT EXISTS idx_persons_idno ON persons(case_id, id_no);
CREATE TABLE IF NOT EXISTS person_attrs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  person_id INTEGER NOT NULL,
  kind TEXT NOT NULL,
  value TEXT NOT NULL,
  vtype TEXT DEFAULT '',
  source_file TEXT DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_pattr_person ON person_attrs(person_id);
`
	_, err := s.db.Exec(ddl)
	if err != nil {
		return err
	}
	// 增量迁移:旧库补列(列已存在时忽略报错)
	for _, alt := range []string{
		`ALTER TABLE files ADD COLUMN md5 TEXT DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN stored_path TEXT DEFAULT ''`,
		`ALTER TABLE files ADD COLUMN kind TEXT DEFAULT 'txn'`,
		`ALTER TABLE transactions ADD COLUMN own_account TEXT DEFAULT ''`,
		`ALTER TABLE transactions ADD COLUMN ref TEXT DEFAULT ''`,
		`ALTER TABLE cases ADD COLUMN source_ref TEXT DEFAULT ''`,
		`ALTER TABLE persons ADD COLUMN source TEXT NOT NULL DEFAULT 'upload'`,
	} {
		_, _ = s.db.Exec(alt)
	}
	// own_account、source_ref 由上面的增量迁移补列,索引必须在其后创建,否则全新库首启即失败
	_, err = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_txn_own ON transactions(case_id, own_account)`)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_cases_source ON cases(source_ref)`)
	return err
}

// ---------- 案件 ----------

func (s *Store) CreateCase(name, caseNo, note string) (int64, error) {
	return s.insertCase(`INSERT INTO cases(name, case_no, note) VALUES(?,?,?)`, name, caseNo, note)
}

// insertCase 执行插入并返回新案件的自增主键
func (s *Store) insertCase(query string, args ...any) (int64, error) {
	r, err := s.db.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, nil
}

// OpenCase 按主程序案件标识找到案件,没有则建立;名称、编号、备注以主程序为准,每次打开时同步。
// 返回案件 ID 和是否为新建。同一案件再次打开时沿用之前的流水、报告和问答。
func (s *Store) OpenCase(ref, name, caseNo, note string) (int64, bool, error) {
	id, found, err := s.CaseByRef(ref)
	if err != nil {
		return 0, false, err
	}
	if found {
		_, err = s.db.Exec(`UPDATE cases SET name=?, case_no=?, note=? WHERE id=?`, name, caseNo, note, id)
		return id, false, err
	}
	id, err = s.insertCase(`INSERT INTO cases(name, case_no, note, source_ref) VALUES(?,?,?,?)`, name, caseNo, note, ref)
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// CaseByRef 按主程序案件标识找案件
func (s *Store) CaseByRef(ref string) (id int64, found bool, err error) {
	err = s.db.QueryRow(`SELECT id FROM cases WHERE source_ref=? ORDER BY id LIMIT 1`, ref).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (s *Store) ListCases() ([]Case, error) {
	rows, err := s.db.Query(`SELECT id, name, COALESCE(case_no,''), COALESCE(note,''), COALESCE(report_md,''), COALESCE(source_ref,''), created_at FROM cases ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cs []Case
	for rows.Next() {
		var c Case
		if err := rows.Scan(&c.ID, &c.Name, &c.CaseNo, &c.Note, &c.ReportMD, &c.SourceRef, &c.CreatedAt); err != nil {
			return nil, err
		}
		cs = append(cs, c)
	}
	return cs, rows.Err()
}

func (s *Store) GetCase(id int64) (Case, bool, error) {
	var c Case
	err := s.db.QueryRow(`SELECT id, name, COALESCE(case_no,''), COALESCE(note,''), COALESCE(report_md,''), COALESCE(source_ref,''), created_at FROM cases WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &c.CaseNo, &c.Note, &c.ReportMD, &c.SourceRef, &c.CreatedAt)
	if err == sql.ErrNoRows {
		return c, false, nil
	}
	return c, err == nil, err
}

func (s *Store) UpdateReport(id int64, report string) error {
	_, err := s.db.Exec(`UPDATE cases SET report_md=? WHERE id=?`, report, id)
	return err
}

func (s *Store) DeleteCase(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM transactions WHERE case_id=?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM files WHERE case_id=?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM chat_history WHERE case_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM cases WHERE id=?`, id)
	return err
}

// ---------- 文件 ----------

func (s *Store) AddFile(f *FileMeta) error {
	if f.Kind == "" {
		f.Kind = "txn"
	}
	r, err := s.db.Exec(`INSERT INTO files(case_id, filename, file_type, count, confidence, method, owner, time_range, message, md5, stored_path, kind)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		f.CaseID, f.Filename, f.FileType, f.Count, f.Confidence, f.Method, f.Owner, f.TimeRange, f.Message, f.MD5, f.StoredPath, f.Kind)
	if err != nil {
		return err
	}
	f.ID, err = r.LastInsertId()
	return err
}

const fileCols = `id, case_id, COALESCE(filename,''), COALESCE(file_type,''), count, confidence,
	COALESCE(method,''), COALESCE(owner,''), COALESCE(time_range,''), COALESCE(message,''),
	COALESCE(md5,''), COALESCE(stored_path,''), created_at, COALESCE(kind,'txn')`

func scanFile(scan func(...any) error) (FileMeta, error) {
	var f FileMeta
	err := scan(&f.ID, &f.CaseID, &f.Filename, &f.FileType, &f.Count, &f.Confidence,
		&f.Method, &f.Owner, &f.TimeRange, &f.Message, &f.MD5, &f.StoredPath, &f.CreatedAt, &f.Kind)
	return f, err
}

func (s *Store) ListFiles(caseID int64) ([]FileMeta, error) {
	rows, err := s.db.Query(`SELECT `+fileCols+` FROM files WHERE case_id=? ORDER BY id DESC`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var fs []FileMeta
	for rows.Next() {
		f, err := scanFile(rows.Scan)
		if err != nil {
			return nil, err
		}
		fs = append(fs, f)
	}
	return fs, rows.Err()
}

// GetFile 取单个文件元信息(校验归属案件)
func (s *Store) GetFile(caseID, fileID int64) (FileMeta, bool, error) {
	f, err := scanFile(s.db.QueryRow(`SELECT `+fileCols+` FROM files WHERE case_id=? AND id=?`, caseID, fileID).Scan)
	if err == sql.ErrNoRows {
		return f, false, nil
	}
	return f, err == nil, err
}

// ---------- 流水 ----------

// InsertTransactions 批量插入流水(事务)
func (s *Store) InsertTransactions(txns []Transaction) (int, error) {
	if len(txns) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	stmt, err := tx.Prepare(`INSERT INTO transactions(case_id, file_id, trade_time, direction, amount, balance,
		own_account, counter_name, counter_account, counter_bank, summary, channel, ref, raw)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	defer stmt.Close()
	for _, t := range txns {
		if _, err := stmt.Exec(t.CaseID, t.FileID, t.TradeTime, t.Direction, t.Amount, t.Balance,
			t.OwnAccount, t.CounterName, t.CounterAccount, t.CounterBank, t.Summary, t.Channel, t.Ref, t.Raw); err != nil {
			tx.Rollback()
			return 0, err
		}
	}
	return len(txns), tx.Commit()
}

// DeleteTxnsByFile 删除某文件的全部流水(重解析前清理旧数据)
func (s *Store) DeleteTxnsByFile(fileID int64) error {
	_, err := s.db.Exec(`DELETE FROM transactions WHERE file_id=?`, fileID)
	return err
}

// TxnContext 取某笔流水按时间的前后各 n 笔上下文(聊天"定位这笔资金"用)
func (s *Store) TxnContext(caseID, txnID int64, n int) ([]Transaction, Transaction, []Transaction, error) {
	t, err := scanTxn(s.db.QueryRow(`SELECT `+txnCols+` FROM transactions WHERE case_id=? AND id=?`, caseID, txnID).Scan)
	if err != nil {
		return nil, t, nil, err
	}
	before := []Transaction{}
	rows, err := s.db.Query(`SELECT `+txnCols+` FROM transactions
		WHERE case_id=? AND (trade_time < ? OR (trade_time = ? AND id < ?))
		ORDER BY trade_time DESC, id DESC LIMIT ?`, caseID, t.TradeTime, t.TradeTime, t.ID, n)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			b, err := scanTxn(rows.Scan)
			if err != nil {
				break
			}
			before = append(before, b)
		}
	}
	after := []Transaction{}
	rows2, err := s.db.Query(`SELECT `+txnCols+` FROM transactions
		WHERE case_id=? AND (trade_time > ? OR (trade_time = ? AND id > ?))
		ORDER BY trade_time ASC, id ASC LIMIT ?`, caseID, t.TradeTime, t.TradeTime, t.ID, n)
	if err == nil {
		defer rows2.Close()
		for rows2.Next() {
			a, err := scanTxn(rows2.Scan)
			if err != nil {
				break
			}
			after = append(after, a)
		}
	}
	return before, t, after, nil
}

// UpdateFileOwner 手动设置/修改文件归属的账户主体
func (s *Store) UpdateFileOwner(fileID int64, owner string) error {
	_, err := s.db.Exec(`UPDATE files SET owner=? WHERE id=?`, owner, fileID)
	return err
}

// MainAccountOfFile 文件内占比过半的本方账户(自动识别卡主用)
func (s *Store) MainAccountOfFile(fileID int64) string {
	var acc string
	var c int
	rows, err := s.db.Query(`SELECT own_account, COUNT(*) c FROM transactions
		WHERE file_id=? AND own_account<>'' GROUP BY own_account ORDER BY c DESC LIMIT 1`, fileID)
	if err != nil {
		return ""
	}
	if rows.Next() {
		_ = rows.Scan(&acc, &c)
	}
	rows.Close() // 单连接池:必须先关闭,再做下一个查询
	var total int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE file_id=? AND own_account<>''`, fileID).Scan(&total)
	if acc != "" && c*2 >= total {
		return acc
	}
	return ""
}

// UpdateFileMeta 更新文件解析元信息(重解析后回写)
func (s *Store) UpdateFileMeta(f *FileMeta) error {
	_, err := s.db.Exec(`UPDATE files SET count=?, confidence=?, method=?, owner=?, time_range=?, message=?, md5=?, stored_path=?
		WHERE id=?`,
		f.Count, f.Confidence, f.Method, f.Owner, f.TimeRange, f.Message, f.MD5, f.StoredPath, f.ID)
	return err
}

// TxnFilter 流水查询条件
type TxnFilter struct {
	CaseID    int64
	FileID    int64    // >0 时只看该文件的流水(单选,兼容旧参数)
	FileIDs   []int64  // 多文件勾选过滤(优先于 FileID)
	Account   string   // 本方/对方账号精确匹配
	Accounts  []string // 本方账户多选(卡维度过滤)
	Direction string   // ""/in/out
	Query     string   // 对手户名/账号/摘要 模糊
	MinAmount float64
	MaxAmount float64
	TimeStart time.Time // 交易时间下界(含)
	TimeEnd   time.Time // 交易时间上界(含)
	Page      int
	PageSize  int
}

func (f TxnFilter) where() (string, []any) {
	cond := []string{"case_id=?"}
	args := []any{f.CaseID}
	if !f.TimeStart.IsZero() {
		cond = append(cond, "trade_time>=?")
		args = append(args, f.TimeStart)
	}
	if !f.TimeEnd.IsZero() {
		cond = append(cond, "trade_time<=?")
		args = append(args, f.TimeEnd)
	}
	if len(f.Accounts) > 0 {
		f.accountsCond(&cond, &args)
	}
	if len(f.FileIDs) > 0 {
		ph := make([]string, len(f.FileIDs))
		for i, id := range f.FileIDs {
			ph[i] = "?"
			args = append(args, id)
		}
		cond = append(cond, "file_id IN ("+strings.Join(ph, ",")+")")
	} else if f.FileID > 0 {
		cond = append(cond, "file_id=?")
		args = append(args, f.FileID)
	}
	if f.Account != "" {
		cond = append(cond, "(own_account=? OR counter_account=?)")
		args = append(args, f.Account, f.Account)
	}
	if f.Direction == "in" || f.Direction == "out" {
		cond = append(cond, "direction=?")
		args = append(args, f.Direction)
	}
	if f.Query != "" {
		q := "%" + f.Query + "%"
		cond = append(cond, "(counter_name LIKE ? OR counter_account LIKE ? OR own_account LIKE ? OR summary LIKE ? OR raw LIKE ?)")
		args = append(args, q, q, q, q, q)
	}
	if f.MinAmount > 0 {
		cond = append(cond, "amount>=?")
		args = append(args, f.MinAmount)
	}
	if f.MaxAmount > 0 {
		cond = append(cond, "amount<=?")
		args = append(args, f.MaxAmount)
	}
	return strings.Join(cond, " AND "), args
}

func scanTxn(scan func(...any) error) (Transaction, error) {
	var t Transaction
	err := scan(&t.ID, &t.CaseID, &t.FileID, &t.TradeTime, &t.Direction, &t.Amount, &t.Balance,
		&t.OwnAccount, &t.CounterName, &t.CounterAccount, &t.CounterBank, &t.Summary, &t.Channel, &t.Ref, &t.Raw)
	return t, err
}

const txnCols = `id, case_id, file_id, trade_time, direction, amount, balance,
	COALESCE(own_account,''), COALESCE(counter_name,''), COALESCE(counter_account,''), COALESCE(counter_bank,''),
	COALESCE(summary,''), COALESCE(channel,''), COALESCE(ref,''), COALESCE(raw,'')`

func (s *Store) ListTransactions(f TxnFilter) ([]Transaction, int, error) {
	where, args := f.where()
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 500 {
		f.PageSize = 50
	}
	q := fmt.Sprintf(`SELECT %s FROM transactions WHERE %s ORDER BY trade_time DESC, id DESC LIMIT %d OFFSET %d`,
		txnCols, where, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		t, err := scanTxn(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

// AllTransactions 取案件全部流水(时间升序),供统计引擎使用
func (s *Store) AllTransactions(caseID int64) ([]Transaction, error) {
	rows, err := s.db.Query(`SELECT `+txnCols+` FROM transactions WHERE case_id=? ORDER BY trade_time, id`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		t, err := scanTxn(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AllTransactionsNoRaw 全量流水但不含 raw 列(统计引擎专用):
// raw 是完整原始行长字符串,百万笔时占加载耗时与内存的大头,统计/清洗/研判均不需要
func (s *Store) AllTransactionsNoRaw(caseID int64) ([]Transaction, error) {
	cols := `id, case_id, file_id, trade_time, direction, amount, balance,
	COALESCE(own_account,''), COALESCE(counter_name,''), COALESCE(counter_account,''), COALESCE(counter_bank,''),
	COALESCE(summary,''), COALESCE(channel,''), COALESCE(ref,'')`
	rows, err := s.db.Query(`SELECT `+cols+` FROM transactions WHERE case_id=? ORDER BY trade_time, id`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.CaseID, &t.FileID, &t.TradeTime, &t.Direction, &t.Amount, &t.Balance,
			&t.OwnAccount, &t.CounterName, &t.CounterAccount, &t.CounterBank,
			&t.Summary, &t.Channel, &t.Ref); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CaseOwner 从首笔流水的原始数据里推断账户主体:取最常见对手户名以外的信息较难,
// 简化:返回最早一笔的银行侧信息留给上层;这里统计账户名频率以支持同名判断
func (s *Store) DistinctOwner(caseID int64) string {
	// 尝试从 files.owner 取
	var owner string
	_ = s.db.QueryRow(`SELECT COALESCE(owner,'') FROM files WHERE case_id=? AND owner<>'' LIMIT 1`, caseID).Scan(&owner)
	return owner
}

// ---------- 问答历史 ----------

func (s *Store) AddChat(caseID int64, role, content string) error {
	_, err := s.db.Exec(`INSERT INTO chat_history(case_id, role, content) VALUES(?,?,?)`, caseID, role, content)
	return err
}

func (s *Store) ListChat(caseID int64, limit int) ([]ChatMessage, error) {
	rows, err := s.db.Query(`SELECT id, case_id, role, COALESCE(content,''), created_at FROM chat_history
		WHERE case_id=? ORDER BY id DESC LIMIT ?`, caseID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.CaseID, &m.Role, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	// 倒序取的,翻转为时间正序
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// CaseTxnCount 案件流水总笔数(概览用)
func (s *Store) CaseTxnCount(caseID int64) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE case_id=?`, caseID).Scan(&n)
	return n, err
}

// SearchTransactions 按关键词 OR 检索对手/摘要/账号(问答上下文注入用)
func (s *Store) SearchTransactions(caseID int64, terms []string, limit int) ([]Transaction, error) {
	if len(terms) == 0 || limit <= 0 {
		return nil, nil
	}
	cond := make([]string, 0, len(terms)*3)
	var args []any
	for _, t := range terms {
		q := "%" + t + "%"
		cond = append(cond, `(counter_name LIKE ? OR counter_account LIKE ? OR summary LIKE ? OR raw LIKE ?)`)
		args = append(args, q, q, q, q)
	}
	args = append(args, caseID, limit)
	q := fmt.Sprintf(`SELECT %s FROM transactions WHERE case_id=? AND (%s)
		ORDER BY ABS(amount) DESC LIMIT ?`, txnCols, strings.Join(cond, " OR "))
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		t, err := scanTxn(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TxnsByCounter 对手户名 LIKE 检索(时间升序,全量上限 max)
func (s *Store) TxnsByCounter(caseID int64, name string, max int) ([]Transaction, error) {
	rows, err := s.db.Query(`SELECT `+txnCols+` FROM transactions
		WHERE case_id=? AND counter_name LIKE ? ORDER BY trade_time, id LIMIT ?`,
		caseID, "%"+name+"%", max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		t, err := scanTxn(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReverseMatchCounter 反向匹配:问题名包含库中户名(如问"吕建鹏"匹配库中"吕建")
// 返回命中最多的库中户名及其笔数
func (s *Store) ReverseMatchCounter(caseID int64, name string) (string, int) {
	rows, err := s.db.Query(`SELECT counter_name, COUNT(*) c FROM transactions
		WHERE case_id=? AND counter_name<>'' AND counter_name IS NOT NULL AND instr(?, counter_name) > 0
		GROUP BY counter_name ORDER BY c DESC LIMIT 1`, caseID, name)
	if err != nil {
		return "", 0
	}
	defer rows.Close()
	var acc string
	var n int
	if rows.Next() {
		_ = rows.Scan(&acc, &n)
	}
	return acc, n
}

// CountByCounter 对手户名 LIKE 计数
func (s *Store) CountByCounter(caseID int64, name string) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE case_id=? AND counter_name LIKE ?`,
		caseID, "%"+name+"%").Scan(&n)
	return n
}

// TopTxns 按金额绝对值取 TOP N(问答上下文注入用)
func (s *Store) TopTxns(caseID int64, n int) ([]Transaction, error) {
	rows, err := s.db.Query(`SELECT `+txnCols+` FROM transactions WHERE case_id=?
		ORDER BY ABS(amount) DESC LIMIT ?`, caseID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		t, err := scanTxn(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CaseFingerprint 案件数据指纹:流水 MAX(id) + 文件数(统计缓存失效判断)
func (s *Store) CaseFingerprint(caseID int64) (maxTxnID int64, fileCount int) {
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(id),0) FROM transactions WHERE case_id=?`, caseID).Scan(&maxTxnID)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM files WHERE case_id=?`, caseID).Scan(&fileCount)
	return
}

// AccountStatHit 账号命中交易(本方/对方/原始行 contains),SQL 侧过滤,供账号专项统计
func (s *Store) AccountStatHit(caseID int64, account string, max int) ([]Transaction, error) {
	if max <= 0 {
		max = 5000
	}
	like := "%" + account + "%"
	rows, err := s.db.Query(`SELECT `+txnCols+` FROM transactions
		WHERE case_id=? AND (own_account=? OR counter_account=? OR raw LIKE ?)
		ORDER BY trade_time, id LIMIT ?`, caseID, account, account, like, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		t, err := scanTxn(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
