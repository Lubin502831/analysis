package store

import (
	"database/sql"
	"fmt"
	"time"
)

// MethodHost 主程序直接提供的流水(不是上传文件解析出来的)
const MethodHost = "host"

// HostSourceName 主程序提供的流水在"文件"里的显示名:同一户名的流水归成一个来源
func HostSourceName(owner string) string {
	if owner == "" {
		return "主程序提供的流水"
	}
	return owner
}

// EnsureCaseByRef 按主程序案件标识找到案件,没有则建立(名称用 fallback)。
// 已有案件的名称、编号、备注不会被改动——主程序只交流水时,不该覆盖它先前交案件时给的名称。
func (s *Store) EnsureCaseByRef(ref, fallbackName string) (int64, error) {
	id, found, err := s.CaseByRef(ref)
	if err != nil || found {
		return id, err
	}
	if fallbackName == "" {
		fallbackName = ref
	}
	return s.insertCase(`INSERT INTO cases(name, source_ref) VALUES(?,?)`, fallbackName, ref)
}

// ClearHostTransactions 清掉主程序提供给某个案件的全部流水
func (s *Store) ClearHostTransactions(caseID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM transactions WHERE case_id=? AND file_id IN
		(SELECT id FROM files WHERE case_id=? AND method=?)`, caseID, caseID, MethodHost); err != nil {
		tx.Rollback()
		return err
	}
	if _, err = tx.Exec(`DELETE FROM files WHERE case_id=? AND method=?`, caseID, MethodHost); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ImportHostTransactions 主程序提供的一批流水入库,整批在一个事务里完成(任何一笔写不进去,整批都不入库)。
// 主程序提供的流水按户名(owner)归到同一个来源下,页面上一个来源相当于原先的一个文件;
// replace 为 true 时先清掉主程序先前提供给这个案件的全部流水(全量替换的第一批传 true)。
// 返回本批入库笔数,以及案件里主程序提供的流水总笔数。
func (s *Store) ImportHostTransactions(caseID int64, owner string, replace bool, txns []Transaction) (int, int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	if replace {
		if _, err = tx.Exec(`DELETE FROM transactions WHERE case_id=? AND file_id IN
			(SELECT id FROM files WHERE case_id=? AND method=?)`, caseID, caseID, MethodHost); err != nil {
			return 0, 0, err
		}
		if _, err = tx.Exec(`DELETE FROM files WHERE case_id=? AND method=?`, caseID, MethodHost); err != nil {
			return 0, 0, err
		}
	}

	if len(txns) == 0 {
		// 没有流水(例如主程序把案件清成空):上面已经清过,不留下空的来源
		var total int
		if err = tx.QueryRow(`SELECT COUNT(*) FROM transactions WHERE case_id=? AND file_id IN
			(SELECT id FROM files WHERE case_id=? AND method=?)`, caseID, caseID, MethodHost).Scan(&total); err != nil {
			return 0, 0, err
		}
		return 0, total, tx.Commit()
	}

	var fileID int64
	err = tx.QueryRow(`SELECT id FROM files WHERE case_id=? AND method=? AND owner=? ORDER BY id LIMIT 1`,
		caseID, MethodHost, owner).Scan(&fileID)
	switch {
	case err == nil: // 追加到这个户名已有的来源
	case err == sql.ErrNoRows:
		created, ierr := tx.Exec(`INSERT INTO files(case_id, filename, file_type, method, owner, confidence, message, kind)
			VALUES(?,?,?,?,?,?,?,?)`, caseID, HostSourceName(owner), MethodHost, MethodHost, owner, 1, "由主程序直接提供", "txn")
		if ierr != nil {
			return 0, 0, ierr
		}
		if fileID, ierr = created.LastInsertId(); ierr != nil {
			return 0, 0, ierr
		}
	default:
		return 0, 0, err
	}

	stmt, err := tx.Prepare(`INSERT INTO transactions(case_id, file_id, trade_time, direction, amount, balance,
		own_account, counter_name, counter_account, counter_bank, summary, channel, ref, raw)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	for _, t := range txns {
		t.CaseID, t.FileID = caseID, fileID
		if _, err = stmt.Exec(t.CaseID, t.FileID, t.TradeTime, t.Direction, t.Amount, t.Balance,
			t.OwnAccount, t.CounterName, t.CounterAccount, t.CounterBank, t.Summary, t.Channel, t.Ref, t.Raw); err != nil {
			stmt.Close()
			return 0, 0, err
		}
	}
	stmt.Close()

	// 回写来源的笔数和覆盖时间。聚合函数 MIN/MAX 的结果驱动只给字符串,
	// 所以按时间排序取首尾两笔(列类型是 DATETIME,才能按时间类型读取)
	var count int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM transactions WHERE file_id=?`, fileID).Scan(&count); err != nil {
		return 0, 0, err
	}
	var timeRange string
	if count > 0 {
		var first, last time.Time
		if err = tx.QueryRow(`SELECT trade_time FROM transactions WHERE file_id=? ORDER BY trade_time, id LIMIT 1`, fileID).
			Scan(&first); err != nil {
			return 0, 0, err
		}
		if err = tx.QueryRow(`SELECT trade_time FROM transactions WHERE file_id=? ORDER BY trade_time DESC, id DESC LIMIT 1`, fileID).
			Scan(&last); err != nil {
			return 0, 0, err
		}
		timeRange = fmt.Sprintf("%s ~ %s", first.Format("2006-01-02"), last.Format("2006-01-02"))
	}
	if _, err = tx.Exec(`UPDATE files SET count=?, time_range=? WHERE id=?`, count, timeRange, fileID); err != nil {
		return 0, 0, err
	}

	var total int
	if err = tx.QueryRow(`SELECT COUNT(*) FROM transactions WHERE case_id=? AND file_id IN
		(SELECT id FROM files WHERE case_id=? AND method=?)`, caseID, caseID, MethodHost).Scan(&total); err != nil {
		return 0, 0, err
	}
	return len(txns), total, tx.Commit()
}
