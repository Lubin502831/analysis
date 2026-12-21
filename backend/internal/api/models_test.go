package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/config"
	"fund-analysis/internal/llm"
	"fund-analysis/internal/store"
)

// 程序里没有内置的云端接口地址:选 openai/anthropic 时必须填,没填不保存;只改地址也要立即生效
func TestSettingsRequireAPIBase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Chdir(t.TempDir()) // 保存设置会写当前目录的 config.yaml,不能写进源码目录
	db, err := store.Open(filepath.Join(t.TempDir(), "fund.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := &config.Config{Provider: "ollama", OllamaURL: "http://localhost:11434", Model: "m-0"}
	srv := &Server{
		Cfg: cfg, DB: db, LLM: llm.New(cfg.Provider, cfg.OllamaURLIfOllama(), cfg.APIKey),
		Tasks: newTaskManager(), statCach: map[int64]*cachedStats{},
	}
	r := gin.New()
	srv.Register(r, nil)

	call := func(body string) (int, map[string]any) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	for _, p := range []string{"openai", "anthropic"} {
		code, out := call(`{"provider":"` + p + `"}`)
		if code != http.StatusBadRequest || !strings.Contains(out["message"].(string), "API 地址") {
			t.Fatalf("%s without api_base: %d %v", p, code, out)
		}
	}
	if cfg.Provider != "ollama" {
		t.Fatalf("rejected save changed provider to %q", cfg.Provider)
	}

	code, out := call(`{"provider":"openai","api_base":"http://127.0.0.1:1/a/v1","model":"m-1"}`)
	if code != http.StatusOK || out["data"].(map[string]any)["provider"] != "openai" {
		t.Fatalf("save with api_base: %d %v", code, out)
	}
	if cfg.APIBase != "http://127.0.0.1:1/a/v1" || cfg.Model != "m-1" || srv.LLM.BaseURL != "http://127.0.0.1:1/a/v1" {
		t.Fatalf("after save: base %q model %q client %q", cfg.APIBase, cfg.Model, srv.LLM.BaseURL)
	}

	// 只改地址、服务商不变:客户端也要换到新地址
	if code, _ := call(`{"provider":"openai","api_base":"http://127.0.0.1:1/b/v1"}`); code != http.StatusOK {
		t.Fatalf("save new api_base: %d", code)
	}
	if srv.LLM.BaseURL != "http://127.0.0.1:1/b/v1" {
		t.Fatalf("client base = %q, want the new api_base", srv.LLM.BaseURL)
	}
}
