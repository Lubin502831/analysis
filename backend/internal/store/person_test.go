package store

import (
	"path/filepath"
	"testing"
)

func personAttr(kind, value string) PersonAttr { return PersonAttr{Kind: kind, Value: value} }

// 主程序提供的人员:替换和清空只动主程序提供的那部分,不碰上传得来的人员;
// 同人按 证照号码>姓名 合并,属性去重
func TestImportHostPersons(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "fund.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	caseID, err := db.CreateCase("测试案件", "", "")
	if err != nil {
		t.Fatal(err)
	}

	// 上传得来的人员:主程序这边的操作始终不该动到它
	if _, err := db.UpsertPersonAttrs(caseID, []PersonInput{
		{Name: "上传人员", IDNo: "UP-1", Attrs: []PersonAttr{personAttr("phone", "01011112222")}},
	}, "a.xlsx"); err != nil {
		t.Fatal(err)
	}

	// 第一批:一个带证照号码的,一个只报了姓名的
	received, total, err := db.ImportHostPersons(caseID, false, []PersonInput{
		{Name: "陈志强", IDNo: "440100199001011234",
			Attrs: []PersonAttr{personAttr("phone", "13800138000"), personAttr("address", "广州市天河区")}},
		{Name: "无名氏", Attrs: []PersonAttr{personAttr("employer", "某公司")}},
	})
	if err != nil || received != 2 || total != 2 {
		t.Fatalf("first batch: received=%d total=%d err=%v, want 2 2 nil", received, total, err)
	}

	// 第二批:同证照号码(名字写法不同)合成一人,重复的属性不再入库
	received, total, err = db.ImportHostPersons(caseID, false, []PersonInput{
		{Name: "陈志强(别名)", IDNo: "440100199001011234", Attrs: []PersonAttr{
			personAttr("phone", "13800138000"),
			personAttr("phone", "13900139000"),
		}},
		{Name: "无名氏", Attrs: []PersonAttr{personAttr("phone", "13700137000")}},
	})
	if err != nil || received != 2 || total != 2 {
		t.Fatalf("second batch: received=%d total=%d err=%v, want 2 2 nil", received, total, err)
	}

	// 先前只报了姓名的那个人,这次带着证照号码来:并到原来那个人上并补上号码,不另建一人
	if _, total, err = db.ImportHostPersons(caseID, false, []PersonInput{
		{Name: "无名氏", IDNo: "440100199202022345", Attrs: []PersonAttr{personAttr("email", "a@b.c")}},
	}); err != nil || total != 2 {
		t.Fatalf("id arrives later: total=%d err=%v, want 2 nil", total, err)
	}

	all, err := db.ListPersons(caseID)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]PersonView{}
	for _, p := range all {
		byName[p.Name] = p
	}
	if n := len(byName["陈志强"].Attrs); n != 3 { // 两个电话 + 一个住址
		t.Fatalf("陈志强 attrs = %d, want 3: %+v", n, byName["陈志强"].Attrs)
	}
	if got := byName["无名氏"].IDNo; got != "440100199202022345" {
		t.Fatalf("无名氏 id_no = %q, want the one supplied later", got)
	}
	for _, a := range byName["陈志强"].Attrs {
		if a.Source != "主程序提供" {
			t.Fatalf("attr source = %q, want 主程序提供", a.Source)
		}
	}
	if n := len(byName["上传人员"].Attrs); n != 1 {
		t.Fatalf("上传人员 attrs = %d, want 1", n)
	}

	// 全量替换:主程序先前提供的人员全部换掉,上传得来的还在
	if _, total, err = db.ImportHostPersons(caseID, true, []PersonInput{
		{Name: "林美凤", IDNo: "440100198805067890", Attrs: []PersonAttr{personAttr("phone", "13600136000")}},
	}); err != nil || total != 1 {
		t.Fatalf("replace: total=%d err=%v, want 1 nil", total, err)
	}
	all, _ = db.ListPersons(caseID)
	if len(all) != 2 {
		t.Fatalf("after replace: %d persons, want 2 (1 from host + 1 uploaded): %+v", len(all), all)
	}

	// 清空:只剩上传的那一个
	if err := db.ClearHostPersons(caseID); err != nil {
		t.Fatal(err)
	}
	all, _ = db.ListPersons(caseID)
	if len(all) != 1 || all[0].Name != "上传人员" {
		t.Fatalf("after clear: %+v, want only 上传人员", all)
	}

	// 传空集合 + 替换:等于清空
	if _, _, err := db.ImportHostPersons(caseID, false, []PersonInput{
		{Name: "临时", Attrs: []PersonAttr{personAttr("phone", "13800000000")}},
	}); err != nil {
		t.Fatal(err)
	}
	if received, total, err := db.ImportHostPersons(caseID, true, nil); err != nil || received != 0 || total != 0 {
		t.Fatalf("replace with none: received=%d total=%d err=%v, want 0 0 nil", received, total, err)
	}
	all, _ = db.ListPersons(caseID)
	if len(all) != 1 || all[0].Name != "上传人员" {
		t.Fatalf("after replace with none: %+v, want only 上传人员", all)
	}
}
