package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/config"
	"fund-analysis/internal/llm"
)

// listModels 代理 Ollama /api/tags,前端模型下拉数据源
func (s *Server) listModels(c *gin.Context) {
	models, err := s.LLM.ListModels()
	if err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	type m struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	out := make([]m, 0, len(models))
	for _, mm := range models {
		out = append(out, m{Name: mm.Name, Size: mm.Size})
	}
	ok(c, gin.H{"provider": s.Cfg.Provider, "ollama_url": s.Cfg.OllamaURL, "current": s.Cfg.Model, "models": out})
}

// getSettings 当前设置
func (s *Server) getSettings(c *gin.Context) {
	ok(c, gin.H{
		"provider":            s.Cfg.Provider,
		"api_base":            s.Cfg.APIBase,
		"has_api_key":         s.Cfg.APIKey != "",
		"ollama_url":          s.Cfg.OllamaURL,
		"model":               s.Cfg.Model,
		"listen":              s.Cfg.Listen,
		"fast_flow_minutes":   s.Cfg.FastFlowMinutes,
		"direct_query_mode":   s.Cfg.DirectQueryMode,
		"group_files_by_owner": s.Cfg.GroupFilesByOwner,
		"dedupe_by_ref":       s.Cfg.DedupeByRef,
		"merge_internal":      s.Cfg.MergeInternal,
		"exclude_hedge":       s.Cfg.ExcludeHedge,
		"exclude_daily":       s.Cfg.ExcludeDaily,
	})
}

// updateSettings 修改设置并持久化
func (s *Server) updateSettings(c *gin.Context) {
	var req struct {
		OllamaURL         string `json:"ollama_url"`
		Model             string `json:"model"`
		Provider          string `json:"provider"`
		APIBase           string `json:"api_base"`
		APIKey            string `json:"api_key"`
		FastFlowMinutes   int    `json:"fast_flow_minutes"`
		DirectQueryMode   *bool  `json:"direct_query_mode"`
		GroupFilesByOwner *bool  `json:"group_files_by_owner"`
		DedupeByRef       *bool  `json:"dedupe_by_ref"`
		MergeInternal     *bool  `json:"merge_internal"`
		ExcludeHedge      *bool  `json:"exclude_hedge"`
		ExcludeDaily      *bool  `json:"exclude_daily"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "参数错误")
		return
	}
	// 云端接口没有内置地址,选 openai/anthropic 时必须填写
	provider := s.Cfg.Provider
	if config.ValidProvider(req.Provider) {
		provider = req.Provider
	}
	apiBase := s.Cfg.APIBase
	if req.APIBase != "" {
		apiBase = req.APIBase
	}
	if provider != "ollama" && strings.TrimSpace(apiBase) == "" {
		fail(c, http.StatusBadRequest, "请填写 API 地址")
		return
	}
	rebuild := req.Provider != "" && req.Provider != s.Cfg.Provider
	s.Cfg.Update(config.Patch{
		OllamaURL: req.OllamaURL, Model: req.Model,
		Provider: req.Provider, APIBase: req.APIBase, APIKey: req.APIKey,
		FastFlowMinutes: req.FastFlowMinutes,
		DirectQuery: req.DirectQueryMode, GroupByOwner: req.GroupFilesByOwner,
		DedupeRef: req.DedupeByRef, MergeIn: req.MergeInternal,
		ExcludeHedge: req.ExcludeHedge, ExcludeDaily: req.ExcludeDaily,
	})
	if rebuild || req.OllamaURL != "" || req.APIBase != "" || req.APIKey != "" {
		s.LLM = llm.New(s.Cfg.Provider, s.Cfg.OllamaURLIfOllama(), s.Cfg.APIKey)
	}
	ok(c, gin.H{
		"provider":            s.Cfg.Provider,
		"api_base":            s.Cfg.APIBase,
		"has_api_key":         s.Cfg.APIKey != "",
		"ollama_url":          s.Cfg.OllamaURL,
		"model":               s.Cfg.Model,
		"fast_flow_minutes":   s.Cfg.FastFlowMinutes,
		"direct_query_mode":   s.Cfg.DirectQueryMode,
		"group_files_by_owner": s.Cfg.GroupFilesByOwner,
		"dedupe_by_ref":       s.Cfg.DedupeByRef,
		"merge_internal":      s.Cfg.MergeInternal,
		"exclude_hedge":       s.Cfg.ExcludeHedge,
		"exclude_daily":       s.Cfg.ExcludeDaily,
	})
}
