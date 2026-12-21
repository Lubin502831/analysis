package store

import "database/sql"

// AccountStat 卡(账户)维度的聚合视图:多卡批量流水中每张卡独立成主体
type AccountView struct {
	Account   string  `json:"account"`    // 本方卡号/账号
	Name      string  `json:"name"`       // 卡主命名(手动 > 文件卡主 > 空)
	FileCount int     `json:"file_count"` // 出现在几个文件
	Count     int     `json:"count"`
	InAmt     float64 `json:"in_amt"`
	OutAmt    float64 `json:"out_amt"`
	Net       float64 `json:"net"`
}

// EnsureCardOwnersTable 建卡主命名表(幂等)
func (s *Store) ensureCardOwners() {
	_, _ = s.db.Exec(`CREATE TABLE IF NOT EXISTS card_owners (
		case_id INTEGER NOT NULL,
		account TEXT NOT NULL,
		owner TEXT DEFAULT '',
		PRIMARY KEY(case_id, account)
	)`)
}

// ListAccounts 案件内全部本方账户(卡),按笔数降序;命名来源:手动命名 > 关联文件的卡主名
func (s *Store) ListAccounts(caseID int64) ([]AccountView, error) {
	s.ensureCardOwners()
	rows, err := s.db.Query(`SELECT own_account, COUNT(*) c,
			SUM(CASE WHEN direction='in' THEN amount ELSE 0 END) in_amt,
			SUM(CASE WHEN direction='out' THEN amount ELSE 0 END) out_amt,
			COUNT(DISTINCT file_id) fc
		FROM transactions WHERE case_id=? AND own_account<>'' AND own_account IS NOT NULL
		GROUP BY own_account ORDER BY c DESC`, caseID)
	if err != nil {
		return nil, err
	}
	var out []AccountView
	var accs []string
	for rows.Next() {
		var a AccountView
		if err := rows.Scan(&a.Account, &a.Count, &a.InAmt, &a.OutAmt, &a.FileCount); err != nil {
			rows.Close()
			return nil, err
		}
		a.Net = a.InAmt - a.OutAmt
		out = append(out, a)
		accs = append(accs, a.Account)
	}
	rows.Close()

	// 命名:手动命名的表优先,其次取该卡出现过的文件中第一个非空且非"卡主("前缀的 owner
	nameMap := map[string]string{}
	manual := map[string]string{}
	mrows, err := s.db.Query(`SELECT account, COALESCE(owner,'') FROM card_owners WHERE case_id=?`, caseID)
	if err == nil {
		for mrows.Next() {
			var acc, owner string
			_ = mrows.Scan(&acc, &owner)
			if owner != "" {
				manual[acc] = owner
			}
		}
		mrows.Close()
	}
	if len(accs) > 0 {
		frows, err := s.db.Query(`SELECT DISTINCT t.own_account, COALESCE(f.owner,'')
			FROM transactions t JOIN files f ON f.id = t.file_id
			WHERE t.case_id=? AND t.own_account<>'' AND f.owner LIKE '_%'`, caseID)
		if err == nil {
			for frows.Next() {
				var acc, owner string
				_ = frows.Scan(&acc, &owner)
				if owner != "" && !startsWith(owner, "卡主(") {
					if _, ok := nameMap[acc]; !ok {
						nameMap[acc] = owner
					}
				}
			}
			frows.Close()
		}
	}
	for i := range out {
		if n, ok := manual[out[i].Account]; ok {
			out[i].Name = n
		} else if n, ok := nameMap[out[i].Account]; ok {
			out[i].Name = n
		}
	}
	return out, nil
}

func startsWith(s, p string) bool {
	return len(s) >= len(p) && s[:len(p)] == p
}

// SetCardOwner 手动命名卡主
func (s *Store) SetCardOwner(caseID int64, account, owner string) error {
	s.ensureCardOwners()
	_, err := s.db.Exec(`INSERT INTO card_owners(case_id, account, owner) VALUES(?,?,?)
		ON CONFLICT(case_id, account) DO UPDATE SET owner=excluded.owner`, caseID, account, owner)
	return err
}

// AccountsFilter 支持 own_account 多选
func (f TxnFilter) accountsCond(cond *[]string, args *[]any) {
	if len(f.Accounts) == 0 {
		return
	}
	ph := ""
	for i, a := range f.Accounts {
		if i > 0 {
			ph += ","
		}
		ph += "?"
		*args = append(*args, a)
	}
	*cond = append(*cond, "own_account IN ("+ph+")")
}

var _ = sql.ErrNoRows

// DistinctCounterNames 高频对手户名(2~6字,供前端 AI 回答实体高亮)
func (s *Store) DistinctCounterNames(caseID int64, limit int) []string {
	rows, err := s.db.Query(`SELECT counter_name, COUNT(*) c FROM transactions
		WHERE case_id=? AND counter_name<>'' GROUP BY counter_name ORDER BY c DESC LIMIT ?`, caseID, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		var c int
		if err := rows.Scan(&n, &c); err == nil {
			r := []rune(n)
			if len(r) >= 2 && len(r) <= 6 {
				out = append(out, n)
			}
		}
	}
	return out
}
