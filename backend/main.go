package main

import (
	"context"
	"embed"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/api"
	"fund-analysis/internal/config"
	"fund-analysis/internal/store"
)

//go:embed all:dist
var distFS embed.FS

// envExitOnStdinClose 嵌入模式标记:桌面插件(SWT/JxBrowser)拉起本服务时设置。
// 父进程关闭 stdin 管道即优雅退出;宿主异常退出时管道被系统回收,同样触发,不留孤儿进程。
const envExitOnStdinClose = "FUND_EXIT_ON_STDIN_CLOSE"

// envOpenBrowser 直接双击运行(无控制台的构建)时设为 0 可不自动打开浏览器
const envOpenBrowser = "FUND_OPEN_BROWSER"

func main() {
	cfg := config.Load()

	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o755); err != nil {
		log.Fatalf("创建数据目录失败: %v", err)
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer db.Close()

	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()
	r.MaxMultipartMemory = 64 << 20 // 64MB 上传限制

	server := api.New(cfg, db)
	server.Register(r, &distFS)

	log.Printf("资金流水智能研判系统已启动: http://localhost%s (Ollama: %s, 模型: %s)",
		cfg.Listen, cfg.OllamaURL, cfg.Model)
	if err := serve(cfg, r); err != nil {
		log.Fatalf("服务启动失败: %v", err)
	}
}

// serve 监听并阻塞运行,直到出错、嵌入模式下宿主请求退出,或直接运行时用户关闭提示窗口
func serve(cfg *config.Config, handler http.Handler) error {
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: handler}

	if os.Getenv(envExitOnStdinClose) != "" && os.Stdin != nil {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin) // 阻塞到 stdin 被父进程关闭
			log.Printf("宿主已断开,服务准备退出")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx) // 等在途请求收尾,超时后直接退出
		}()
	}

	if standaloneLaunched() {
		runStandalone(srv, appURL(cfg.Listen))
	}

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// appURL 由监听地址拼出可直接访问的地址
func appURL(listen string) string {
	if strings.HasPrefix(listen, ":") {
		return "http://localhost" + listen
	}
	return "http://" + listen
}
