package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

// 前端静态资源的类型由后端写定,不跟着操作系统的 mime 表走
// (Windows 上 .svg 可能被登记成 image/svg,浏览器不认,页面里的 SVG 图标显示不出来)
func TestStaticContentTypes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dist := fstest.MapFS{
		"index.html":       &fstest.MapFile{Data: []byte("<html>app</html>")},
		"favicon.svg":      &fstest.MapFile{Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
		"assets/app.js":    &fstest.MapFile{Data: []byte("console.log(1)")},
		"assets/app.css":   &fstest.MapFile{Data: []byte("body{}")},
		"assets/app.woff2": &fstest.MapFile{Data: []byte{0, 1}},
	}
	r := gin.New()
	r.GET("/api/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })
	r.NoRoute(spaHandler(dist))

	cases := []struct {
		url        string
		wantType   string
		wantInBody string
	}{
		{"/favicon.svg", "image/svg+xml", "svg"},
		{"/assets/app.js", "text/javascript; charset=utf-8", "console"},
		{"/assets/app.css", "text/css; charset=utf-8", "body"},
		{"/assets/app.woff2", "font/woff2", ""},
		{"/cases/12", "text/html; charset=utf-8", "app"}, // 前端路由:回退 index.html
		{"/api/ping", "text/plain; charset=utf-8", "pong"},
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, c.url, nil))
		if w.Code != http.StatusOK {
			t.Errorf("GET %s: status = %d, want %d", c.url, w.Code, http.StatusOK)
		}
		if got := w.Header().Get("Content-Type"); got != c.wantType {
			t.Errorf("GET %s: Content-Type = %q, want %q", c.url, got, c.wantType)
		}
		if !strings.Contains(w.Body.String(), c.wantInBody) {
			t.Errorf("GET %s: body %q does not contain %q", c.url, w.Body.String(), c.wantInBody)
		}
	}
}
