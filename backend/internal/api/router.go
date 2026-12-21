package api

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/analyzer"
	"fund-analysis/internal/config"
	"fund-analysis/internal/llm"
	"fund-analysis/internal/store"
)

// Server API 服务
type Server struct {
	Cfg   *config.Config
	DB    *store.Store
	LLM   *llm.Client
	Tasks *TaskManager

	statMu   sync.Mutex
	statCach map[int64]*cachedStats // 案件统计缓存:数据/口径不变时免全量重算(百万笔案件 27s → 0ms)
}

// cachedStats 案件统计缓存条目
type cachedStats struct {
	key       string          // 数据指纹 + 分析口径指纹
	ST        json.RawMessage // 序列化后的 stats 响应
	StatsText string          // 注入 LLM 的统计摘要文本
	Analyze   *analyzer.Stats // 自主研判用(含采样源数据)
	TxnCount  int             // 原始总笔数
}

// New 构造
func New(cfg *config.Config, db *store.Store) *Server {
	return &Server{Cfg: cfg, DB: db, LLM: llm.New(cfg.Provider, cfg.OllamaURLIfOllama(), cfg.APIKey), Tasks: newTaskManager(), statCach: map[int64]*cachedStats{}}
}

// Register 注册全部路由;distFS 非空时托管前端静态资源(开发模式下传 nil)
func (s *Server) Register(r *gin.Engine, distFS *embed.FS) {
	api := r.Group("/api")
	{
		api.GET("/models", s.listModels)
		api.GET("/settings", s.getSettings)
		api.PUT("/settings", s.updateSettings)

		api.POST("/cases", s.createCase)
		api.POST("/cases/open", s.openCase)
		api.POST("/host/transactions", s.hostTransactions)
		api.POST("/host/transactions/clear", s.hostClearTransactions)
		api.POST("/host/persons", s.hostPersons)
		api.POST("/host/persons/clear", s.hostClearPersons)
		api.GET("/cases", s.listCases)
		api.GET("/cases/:id", s.getCase)
		api.DELETE("/cases/:id", s.deleteCase)
		api.POST("/cases/:id/upload", s.upload)
		api.GET("/cases/:id/files/:fid/preview", s.filePreview)
		api.GET("/cases/:id/files/:fid/download", s.fileDownload)
		api.POST("/cases/:id/files/:fid/reparse", s.reparse)
		api.GET("/ws/progress/:taskId", s.wsProgress)
		api.GET("/cases/:id/transactions", s.listTxns)
		api.GET("/cases/:id/accounts", s.listAccounts)
		api.GET("/cases/:id/persons", s.listPersons)
		api.GET("/cases/:id/entity-names", s.listEntityNames)
		api.GET("/cases/:id/clean-removals", s.listCleanRemovals)
		api.POST("/cases/:id/card-owner", s.setCardOwner)
		api.GET("/cases/:id/txns/:tid/context", s.txnContext)
		api.GET("/cases/:id/stats", s.stats)
		api.GET("/cases/:id/analyze", s.analyze)
		api.GET("/cases/:id/chats", s.listChats)
		api.POST("/cases/:id/chat", s.chat)
		api.GET("/cases/:id/export", s.export)
		api.PUT("/files/:id", s.fileOwner)
		api.POST("/files/:id/guess-owner", s.fileGuessOwner)
	}

	// 前端静态资源(SPA:未命中文件时回退 index.html)
	if distFS != nil {
		sub, _ := fs.Sub(*distFS, "dist")
		r.NoRoute(spaHandler(sub))
	}
}

// spaHandler 托管前端静态资源:命中的文件原样返回,其余路径回退 index.html(单页应用的前端路由)
func spaHandler(dist fs.FS) gin.HandlerFunc {
	hfs := http.FS(dist)
	fileServer := http.FileServer(hfs)
	return func(c *gin.Context) {
		p := strings.TrimPrefix(c.Request.URL.Path, "/")
		if p != "" && p != "index.html" {
			if f, err := hfs.Open(p); err == nil {
				f.Close()
				if ctype := staticContentTypes[strings.ToLower(path.Ext(p))]; ctype != "" {
					c.Header("Content-Type", ctype)
				}
				c.Request.URL.Path = "/" + p
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
		}
		b, _ := fs.ReadFile(dist, "index.html")
		c.Data(http.StatusOK, "text/html; charset=utf-8", b)
	}
}

// staticContentTypes 前端静态资源的内容类型。
//
// 写死而不用系统的 mime 表:mime.TypeByExtension 在 Windows 上跟着注册表走,例如有的机器把 .svg
// 登记成 image/svg,浏览器不认这个类型,页面里的 SVG 图标就显示不出来。
var staticContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json",
	".map":   "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".webp":  "image/webp",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"ok": true, "data": data})
}

func fail(c *gin.Context, code int, msg string) {
	c.JSON(code, gin.H{"ok": false, "message": msg})
}
