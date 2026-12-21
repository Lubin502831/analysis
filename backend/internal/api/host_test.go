package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/store"
)

// 主程序提供人员的接口:姓名必填、属性类型只认那几种、电话自动细分;入库后能按案件读回
func TestHostPersonsAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := store.Open(filepath.Join(t.TempDir(), "fund.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := gin.New()
	(&Server{DB: db, Tasks: newTaskManager(), statCach: map[int64]*cachedStats{}}).Register(r, nil)

	call := func(method, path, body string) (int, map[string]any) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	kase := `{"case":{"id":"P-1","name":"人员测试"},"replace":true,"rows":[`
	code, out := call(http.MethodPost, "/api/host/persons", kase+`
		{"name":"陈志强","id_no":"440100199001011234","attrs":[{"kind":"phone","value":"13800138000"},{"kind":"address","value":"广州市天河区"}]},
		{"name":"林美凤","attrs":[{"kind":"phone","value":"020-88889999"},{"kind":"employer","value":"某贸易公司"},{"value":"备注一条"}]}
	]}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("import: %d %v", code, out)
	}
	data := out["data"].(map[string]any)
	if data["received"] != float64(2) || data["total"] != float64(2) {
		t.Fatalf("import result = %v, want received 2 total 2", data)
	}

	code, out = call(http.MethodPost, "/api/host/persons", `{"case":{"id":"P-1"},"rows":[{"name":"  ","attrs":[]}]}`)
	if code != http.StatusBadRequest || !strings.Contains(out["message"].(string), "第 1 条:姓名不能为空") {
		t.Fatalf("blank name: %d %v", code, out)
	}
	code, out = call(http.MethodPost, "/api/host/persons", `{"case":{"id":"P-1"},"rows":[{"name":"甲"},{"name":"乙","attrs":[{"kind":"nickname","value":"abc"}]}]}`)
	if code != http.StatusBadRequest || !strings.Contains(out["message"].(string), "第 2 条:属性类型无效(nickname)") {
		t.Fatalf("bad kind: %d %v", code, out)
	}

	// 页面读到的:手机号自动记为 mobile,座机记为 tel,没给类型的属性记为 other
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/cases/1/persons", nil))
	var listed struct {
		Data []store.PersonView `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Data) != 2 {
		t.Fatalf("list persons: %v %d %s", err, len(listed.Data), w.Body.String())
	}
	first := listed.Data[0]
	if first.Name != "陈志强" || first.IDNo != "440100199001011234" || len(first.Attrs) != 2 || first.Attrs[0].VType != "mobile" {
		t.Fatalf("first person = %+v", first)
	}
	second := listed.Data[1]
	if len(second.Attrs) != 3 || second.Attrs[0].VType != "tel" || second.Attrs[2].Kind != "other" {
		t.Fatalf("second person = %+v", second.Attrs)
	}

	code, out = call(http.MethodPost, "/api/host/persons/clear", `{"case":{"id":"P-1"}}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("clear: %d %v", code, out)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/cases/1/persons", nil))
	if strings.Contains(w.Body.String(), `"name"`) {
		t.Fatalf("persons should be empty after clear: %s", w.Body.String())
	}
	code, _ = call(http.MethodPost, "/api/host/persons/clear", `{"case":{"id":"never-seen"}}`)
	if code != http.StatusOK {
		t.Fatalf("clear unknown case: %d", code)
	}
}

// 主程序交来的收支方向只认明确的写法;认不出的交给调用方去改,不按字面猜
func TestHostDirection(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"in", "in"},
		{"OUT", "out"},
		{" 收 ", "in"},
		{"收入", "in"},
		{"转入", "in"},
		{"贷", "in"},
		{"贷方", "in"},
		{"退款", "in"},
		{"支出", "out"},
		{"转出", "out"},
		{"借", "out"},
		{"借方发生", "out"},
		{"消费", "out"},
		{"Ｏｕｔ", "out"}, // 全角字母
		{"收入。", "in"},
		// 认不出:不因为含"借""支""收"字就猜
		{"借贷不明", ""},
		{"收支", ""},
		{"不分借贷", ""},
		{"应收", ""},
		{"/", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := hostDirection(c.in); got != c.want {
			t.Errorf("hostDirection(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseHostTime(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"2024-03-11 09:30:00", true}, // 插件交来的格式
		{"2024-03-11T09:30:00", true},
		{"2024-03-11", true},
		{"2024年3月11日", false},
		{"", false},
	}
	for _, c := range cases {
		if _, got := parseHostTime(c.in); got != c.want {
			t.Errorf("parseHostTime(%q) ok = %v, want %v", c.in, got, c.want)
		}
	}
}
