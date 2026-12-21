package store

import (
	"database/sql"
)

// 人员档案存储:persons(按 证照号码>姓名 合并同人) + person_attrs(多来源属性)。
// 来源有两种:上传的人员信息表解析出来的(upload),和主程序直接提供的(host);
// 两边各自合并同人,主程序的替换、清空只动它自己提供的那部分。

// 人员档案的来源
const (
	PersonSourceUpload = "upload"
	PersonSourceHost   = "host"
)

// PersonAttr 一条人员属性
type PersonAttr struct {
	Kind   string `json:"kind"` // phone/address/employer/email/birth/id_type/other
	Value  string `json:"value"`
	VType  string `json:"vtype"`  // phone 细分: mobile/tel/other
	Source string `json:"source"` // 来源文件名
}

// PersonView 人员档案聚合视图
type PersonView struct {
	ID        int64        `json:"id"`
	Name      string       `json:"name"`
	IDNo      string       `json:"id_no"`
	Attrs     []PersonAttr `json:"attrs"`
	AttrCount int          `json:"attr_count"`
}

// UpsertPersonAttrs 批量入库人员信息(parser.PersonDoc 展开);按 证照号码>姓名 合并同人,
// 属性按 (person_id, kind, value) 去重;返回涉及的自然人数
func (s *Store) UpsertPersonAttrs(caseID int64, rows []PersonInput, sourceFile string) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	personIDs := map[int64]bool{}
	for _, r := range rows {
		// 定位同人:证照号码优先,其次同名(只在上传得来的人员里找,不混到主程序提供的人员上)
		var pid int64
		q := `SELECT id FROM persons WHERE case_id=? AND source=? AND id_no<>'' AND id_no=? LIMIT 1`
		if r.IDNo == "" {
			q = `SELECT id FROM persons WHERE case_id=? AND source=? AND (id_no='' OR id_no IS NULL) AND name=? LIMIT 1`
		}
		args := []any{caseID, PersonSourceUpload, r.IDNo}
		if r.IDNo == "" {
			args = []any{caseID, PersonSourceUpload, r.Name}
		}
		if err := tx.QueryRow(q, args...).Scan(&pid); err == sql.ErrNoRows {
			res, err := tx.Exec(`INSERT INTO persons(case_id, name, id_no) VALUES(?,?,?)`, caseID, r.Name, r.IDNo)
			if err != nil {
				return 0, err
			}
			pid, _ = res.LastInsertId()
		} else if err != nil {
			return 0, err
		} else if r.IDNo != "" {
			// 已按姓名入库但缺证照号的,补上
			_, _ = tx.Exec(`UPDATE persons SET id_no=? WHERE id=? AND (id_no='' OR id_no IS NULL)`, r.IDNo, pid)
		}
		personIDs[pid] = true

		for _, a := range r.Attrs {
			var dup int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM person_attrs WHERE person_id=? AND kind=? AND value=?`,
				pid, a.Kind, a.Value).Scan(&dup); err == nil && dup > 0 {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO person_attrs(person_id, kind, value, vtype, source_file) VALUES(?,?,?,?,?)`,
				pid, a.Kind, a.Value, a.VType, sourceFile); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(personIDs), nil
}

// PersonInput Upsert 输入行
type PersonInput struct {
	Name  string
	IDNo  string
	Attrs []PersonAttr
}

// ClearHostPersons 清掉主程序提供给某个案件的全部人员(上传人员信息表得来的不动)
func (s *Store) ClearHostPersons(caseID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deleteHostPersons(tx, caseID); err != nil {
		return err
	}
	return tx.Commit()
}

// ImportHostPersons 主程序提供的一批人员入库,整批在一个事务里完成(任何一条写不进去,整批都不入库)。
// 只在主程序提供的人员之间合并同人(证照号码优先,其次同名),属性按 (人, 类型, 值) 去重;
// replace 为 true 时先清掉主程序先前提供给这个案件的全部人员。
// 返回本批入库条数,以及案件里主程序提供的人员现有总数。
func (s *Store) ImportHostPersons(caseID int64, replace bool, rows []PersonInput) (int, int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	if replace {
		if err := deleteHostPersons(tx, caseID); err != nil {
			return 0, 0, err
		}
	}
	for _, r := range rows {
		pid, err := hostPersonID(tx, caseID, r)
		if err != nil {
			return 0, 0, err
		}
		for _, a := range r.Attrs {
			var dup int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM person_attrs WHERE person_id=? AND kind=? AND value=?`,
				pid, a.Kind, a.Value).Scan(&dup); err != nil {
				return 0, 0, err
			}
			if dup > 0 {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO person_attrs(person_id, kind, value, vtype, source_file) VALUES(?,?,?,?,?)`,
				pid, a.Kind, a.Value, a.VType, "主程序提供"); err != nil {
				return 0, 0, err
			}
		}
	}
	var total int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM persons WHERE case_id=? AND source=?`, caseID, PersonSourceHost).
		Scan(&total); err != nil {
		return 0, 0, err
	}
	return len(rows), total, tx.Commit()
}

// deleteHostPersons 删掉主程序提供的人员及其属性(person_attrs 没有外键,属性要显式删)
func deleteHostPersons(tx *sql.Tx, caseID int64) error {
	if _, err := tx.Exec(`DELETE FROM person_attrs WHERE person_id IN
		(SELECT id FROM persons WHERE case_id=? AND source=?)`, caseID, PersonSourceHost); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM persons WHERE case_id=? AND source=?`, caseID, PersonSourceHost)
	return err
}

// hostPersonID 找到这个人在主程序提供的人员里的记录,没有就建立。
// 带证照号码的按号码找;这个号码还没见过时,再按姓名找先前只报了姓名的那个人并给它补上号码。
// 不带证照号码的按姓名找(优先找同样没有号码的)。
func hostPersonID(tx *sql.Tx, caseID int64, r PersonInput) (int64, error) {
	const byID = `SELECT id FROM persons WHERE case_id=? AND source=? AND id_no<>'' AND id_no=? LIMIT 1`
	const byName = `SELECT id FROM persons WHERE case_id=? AND source=? AND name=?
		ORDER BY (id_no='') DESC, id LIMIT 1`
	var pid int64
	var err error
	if r.IDNo == "" {
		err = tx.QueryRow(byName, caseID, PersonSourceHost, r.Name).Scan(&pid)
	} else {
		err = tx.QueryRow(byID, caseID, PersonSourceHost, r.IDNo).Scan(&pid)
		if err == sql.ErrNoRows {
			err = tx.QueryRow(byName, caseID, PersonSourceHost, r.Name).Scan(&pid)
			if err == nil {
				if _, err := tx.Exec(`UPDATE persons SET id_no=? WHERE id=?`, r.IDNo, pid); err != nil {
					return 0, err
				}
			}
		}
	}
	if err == sql.ErrNoRows {
		created, ierr := tx.Exec(`INSERT INTO persons(case_id, name, id_no, source) VALUES(?,?,?,?)`,
			caseID, r.Name, r.IDNo, PersonSourceHost)
		if ierr != nil {
			return 0, ierr
		}
		return created.LastInsertId()
	}
	return pid, err
}

// ListPersons 案件人员档案聚合(attrs 已按 kind 分组排序)
func (s *Store) ListPersons(caseID int64) ([]PersonView, error) {
	rows, err := s.db.Query(`SELECT id, name, COALESCE(id_no,'') FROM persons WHERE case_id=? ORDER BY id`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PersonView
	index := map[int64]int{}
	for rows.Next() {
		var p PersonView
		if err := rows.Scan(&p.ID, &p.Name, &p.IDNo); err != nil {
			return nil, err
		}
		p.Attrs = []PersonAttr{}
		index[p.ID] = len(out)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	arows, err := s.db.Query(`SELECT person_id, kind, value, COALESCE(vtype,''), COALESCE(source_file,'')
		FROM person_attrs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer arows.Close()
	for arows.Next() {
		var pid int64
		var a PersonAttr
		if err := arows.Scan(&pid, &a.Kind, &a.Value, &a.VType, &a.Source); err != nil {
			return nil, err
		}
		if i, ok := index[pid]; ok {
			out[i].Attrs = append(out[i].Attrs, a)
		}
	}
	for i := range out {
		out[i].AttrCount = len(out[i].Attrs)
	}
	return out, arows.Err()
}

// CounterAgg 对手聚合条目
type CounterAgg struct {
	Count  int     `json:"count"`
	InN    int     `json:"in_n"`
	InAmt  float64 `json:"in_amt"`
	OutN   int     `json:"out_n"`
	OutAmt float64 `json:"out_amt"`
}

// CounterAggByName 对手交易聚合:name → {count, inN, inAmt, outN, outAmt}
func (s *Store) CounterAggByName(caseID int64) map[string]CounterAgg {
	out := map[string]CounterAgg{}
	rows, err := s.db.Query(`SELECT counter_name, COUNT(*),
		SUM(CASE WHEN direction='in' THEN 1 ELSE 0 END),
		SUM(CASE WHEN direction='in' THEN amount ELSE 0 END),
		SUM(CASE WHEN direction='out' THEN 1 ELSE 0 END),
		SUM(CASE WHEN direction='out' THEN amount ELSE 0 END)
		FROM transactions WHERE case_id=? AND counter_name<>'' GROUP BY counter_name`, caseID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var a CounterAgg
		if err := rows.Scan(&name, &a.Count, &a.InN, &a.InAmt, &a.OutN, &a.OutAmt); err == nil {
			out[name] = a
		}
	}
	return out
}
