package api

import (
	"bytes"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yuin/goldmark"
)

// export 导出研判报告:format=md|html
func (s *Server) export(c *gin.Context) {
	id := paramID(c)
	cs, found, err := s.DB.GetCase(id)
	if err != nil || !found {
		fail(c, 404, "案件不存在")
		return
	}
	if cs.ReportMD == "" {
		fail(c, 400, "尚未生成研判报告,请先执行自主分析")
		return
	}
	format := c.DefaultQuery("format", "md")
	name := url.PathEscape(cs.Name + "-资金研判报告-" + time.Now().Format("20060102150405"))
	if format == "html" {
		html, err := mdToHTML(cs.ReportMD)
		if err != nil {
			fail(c, 500, err.Error())
			return
		}
		c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+name+".html")
		c.Data(200, "text/html; charset=utf-8", []byte(html))
		return
	}
	c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+name+".md")
	c.Data(200, "text/markdown; charset=utf-8", []byte(cs.ReportMD))
}

func mdToHTML(md string) (string, error) {
	var buf bytes.Buffer
	if err := goldmark.Convert([]byte(md), &buf); err != nil {
		return "", err
	}
	return `<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8">
<title>资金交易研判报告</title>
<style>
body{font-family:"Microsoft YaHei","SimSun",serif;max-width:900px;margin:40px auto;padding:0 24px;color:#222;line-height:1.8}
h1{font-size:22px;text-align:center;border-bottom:2px solid #333;padding-bottom:12px}
h2{font-size:18px;border-left:4px solid #1a3c6e;padding-left:10px;margin-top:28px}
table{border-collapse:collapse;width:100%;margin:12px 0}
th,td{border:1px solid #999;padding:6px 10px;font-size:14px}
th{background:#f0f3f7}
@media print{body{margin:0}}
</style></head><body>` + buf.String() + `</body></html>`, nil
}
