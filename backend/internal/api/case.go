package api

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"fund-analysis/internal/parser"
	"fund-analysis/internal/store"
)

// paramID 解析 :id 路由参数
func paramID(c *gin.Context) int64 {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	return id
}

func (s *Server) createCase(c *gin.Context) {
	var req struct {
		Name   string `json:"name" binding:"required"`
		CaseNo string `json:"case_no"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "案件名称必填")
		return
	}
	id, err := s.DB.CreateCase(req.Name, req.CaseNo, req.Note)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, gin.H{"id": id})
}

// openCase 宿主把案件交给桌面插件时由页面调用:按宿主中的案件标识找到本案数据,没有则建立。
// 插件里不提供新建案件,案件只来自宿主;名称、编号、备注以宿主为准。
func (s *Server) openCase(c *gin.Context) {
	var req struct {
		ID     string `json:"id" binding:"required"`
		Name   string `json:"name"`
		Number string `json:"number"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "缺少宿主案件标识")
		return
	}
	ref := strings.TrimSpace(req.ID)
	if ref == "" {
		fail(c, http.StatusBadRequest, "缺少宿主案件标识")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(req.Number)
		if name == "" {
			name = ref
		}
	}
	id, created, err := s.DB.OpenCase(ref, name, strings.TrimSpace(req.Number), strings.TrimSpace(req.Note))
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, gin.H{"id": id, "created": created})
}

func (s *Server) listCases(c *gin.Context) {
	cases, err := s.DB.ListCases()
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	type caseView struct {
		store.Case
		TxnCount int `json:"txn_count"`
	}
	out := make([]caseView, 0, len(cases))
	for _, cs := range cases {
		n, _ := s.DB.CaseTxnCount(cs.ID)
		out = append(out, caseView{Case: cs, TxnCount: n})
	}
	ok(c, out)
}

func (s *Server) getCase(c *gin.Context) {
	id := paramID(c)
	cs, found, err := s.DB.GetCase(id)
	if err != nil || !found {
		fail(c, 404, "案件不存在")
		return
	}
	files, _ := s.DB.ListFiles(id)
	n, _ := s.DB.CaseTxnCount(id)
	ok(c, gin.H{"case": cs, "files": files, "txn_count": n})
}

func (s *Server) deleteCase(c *gin.Context) {
	id := paramID(c)
	if err := s.DB.DeleteCase(id); err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, nil)
}

// pendingFile 已接收待解析的文件
type pendingFile struct {
	name   string
	data   []byte
	md5    string
	stored string // 留存到 upload_dir 的文件名
}

// upload 上传并解析流水文件(支持多文件)。
// 立即返回任务 ID;解析进度(含 AI 兜底批次)经 WebSocket /api/ws/progress/:taskId 实时推送。
func (s *Server) upload(c *gin.Context) {
	id := paramID(c)
	if _, found, _ := s.DB.GetCase(id); !found {
		fail(c, 404, "案件不存在")
		return
	}
	form, err := c.MultipartForm()
	if err != nil {
		fail(c, http.StatusBadRequest, "需要 multipart 上传")
		return
	}
	files := form.File["files"]
	if len(files) == 0 {
		files = form.File["file"]
	}
	if len(files) == 0 {
		fail(c, http.StatusBadRequest, "未收到文件")
		return
	}

	if err := os.MkdirAll(s.Cfg.UploadDir, 0o755); err != nil {
		fail(c, 500, err.Error())
		return
	}

	// 同步接收并留存原件(快),解析放后台
	var pends []pendingFile
	for _, fh := range files {
		src, err := fh.Open()
		if err != nil {
			continue
		}
		data, rerr := io.ReadAll(src)
		src.Close()
		if rerr != nil || len(data) == 0 {
			// 读取中断的文件不入库,避免半截数据造成诡异的解析失败
			continue
		}
		sum := md5.Sum(data)
		safe := strings.Map(func(r rune) rune {
			if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
				return '_'
			}
			return r
		}, filepath.Base(fh.Filename))
		stored := fmt.Sprintf("%d_%d_%s", id, time.Now().UnixMilli(), safe)
		_ = os.WriteFile(filepath.Join(s.Cfg.UploadDir, stored), data, 0o644)
		pends = append(pends, pendingFile{name: fh.Filename, data: data,
			md5: hex.EncodeToString(sum[:]), stored: stored})
	}
	if len(pends) == 0 {
		fail(c, http.StatusBadRequest, "文件读取失败")
		return
	}

	taskID := fmt.Sprintf("t%d_%d", id, time.Now().UnixNano())
	task := s.Tasks.newTask(taskID)
	go s.runParseTask(task, id, pends)

	ok(c, gin.H{"task_id": taskID, "files": len(pends)})
}

// runParseTask 后台解析任务:逐文件 规则解析→(必要时)AI兜底→入库,全程推送进度
func (s *Server) runParseTask(task *Task, caseID int64, pends []pendingFile) {
	pends = s.expandArchives(task, caseID, pends)
	total := len(pends)
	for fi := range pends {
		pf := &pends[fi]
		if pf.data == nil && pf.stored != "" {
			if b, rerr := os.ReadFile(filepath.Join(s.Cfg.UploadDir, pf.stored)); rerr == nil {
				pf.data = b
			}
		}
		base := fi * 100 / total
		span := 100 / total
		if span == 0 {
			span = 100
		}
		task.Emit(TaskEvent{Stage: "rule", Filename: pf.name, Percent: base,
			Message: fmt.Sprintf("规则解析中(%d/%d)…", fi+1, total)})

		// AI 兜底批次进度 → WS
		fb := &parser.AIFallback{Client: s.LLM, Model: s.Cfg.Model}
		fb.OnProgress = func(done, batches int) {
			pct := base + span*done/max(batches, 1)
			if pct > base+span {
				pct = base + span
			}
			task.Emit(TaskEvent{Stage: "ai", Filename: pf.name, Done: done, Total: batches,
				Percent: pct, Message: fmt.Sprintf("AI 兜底解析批次 %d/%d", done, batches)})
		}

		meta := store.FileMeta{
			CaseID:     caseID,
			Filename:   pf.name,
			FileType:   strings.ToLower(strings.TrimPrefix(filepath.Ext(pf.name), ".")),
			MD5:        pf.md5,
			StoredPath: pf.stored,
		}
		// 人员信息表(联系方式/住址/客户信息)自动分流:识别成功则入人员档案,不进流水库
		if pdoc, isPerson, perr := parser.ParsePersonFile(pf.name, pf.data); perr == nil && isPerson {
			var inputs []store.PersonInput
			for _, r := range pdoc.Rows {
				pi := store.PersonInput{Name: r.Name, IDNo: r.IDNo}
				pi.Attrs = append(pi.Attrs, personAttrList(r)...)
				inputs = append(inputs, pi)
			}
			n, uerr := s.DB.UpsertPersonAttrs(caseID, inputs, pf.name)
			if uerr != nil {
				meta.Message = "人员信息入库失败: " + uerr.Error()
				_ = s.DB.AddFile(&meta)
				task.Emit(TaskEvent{Stage: "error", Filename: pf.name, Percent: base, Message: meta.Message})
				continue
			}
			meta.Kind = "person"
			meta.Count = n
			meta.Confidence = 1
			meta.Method = "rule"
			meta.Message = fmt.Sprintf("人员信息表:识别 %d 条记录、涉及 %d 人", len(pdoc.Rows), n)
			if err := s.DB.AddFile(&meta); err != nil {
				task.Emit(TaskEvent{Stage: "error", Filename: pf.name, Percent: base,
					Message: fmt.Sprintf("%s 入库失败:%s", pf.name, err.Error())})
				continue
			}
			task.Emit(TaskEvent{Stage: "file_done", Filename: pf.name, Percent: base + span,
				Message: fmt.Sprintf("%s 人员信息入库(识别 %d 条记录、涉及 %d 人)", pf.name, len(pdoc.Rows), n)})
			continue
		}
		// 非流水/非人员数据表(任务信息、账户信息、强制措施等)优雅跳过,不报失败
		if !parser.LooksLikeTxnFile(pf.name, pf.data) {
			meta.Message = "非流水/非人员数据表(如任务/账户元信息),已跳过"
			_ = s.DB.AddFile(&meta)
			task.Emit(TaskEvent{Stage: "file_done", Filename: pf.name, Percent: base + span,
				Message: fmt.Sprintf("%s:非流水数据表,已跳过", pf.name)})
			pf.data = nil
			continue
		}
		res, perr := parser.Parse(pf.name, pf.data, fb)
		if perr != nil {
			meta.Message = perr.Error()
			_ = s.DB.AddFile(&meta)
			task.Emit(TaskEvent{Stage: "error", Filename: pf.name, Percent: base,
				Message: fmt.Sprintf("%s 解析失败:%s", pf.name, perr.Error())})
			continue
		}
		meta.Count = len(res.Txns)
		meta.Confidence = res.Confidence
		meta.Method = res.Method
		meta.Owner = res.Owner
		meta.TimeRange = res.TimeRange
		meta.Message = res.Message
		if err := s.DB.AddFile(&meta); err != nil {
			task.Emit(TaskEvent{Stage: "error", Filename: pf.name, Percent: base,
				Message: fmt.Sprintf("%s 入库失败:%s", pf.name, err.Error())})
			continue
		}
		for i := range res.Txns {
			res.Txns[i].CaseID = caseID
			res.Txns[i].FileID = meta.ID
		}
		if _, err := s.DB.InsertTransactions(res.Txns); err != nil {
			task.Emit(TaskEvent{Stage: "error", Filename: pf.name, Percent: base,
				Message: fmt.Sprintf("%s 流水入库失败:%s", pf.name, err.Error())})
			continue
		}
		task.Emit(TaskEvent{Stage: "file_done", Filename: pf.name, Percent: base + span,
			Message: fmt.Sprintf("%s 解析入库 %d 笔(%s,置信度 %.0f%%)", pf.name, meta.Count,
				map[bool]string{true: "AI兜底", false: "规则"}[meta.Method == "ai"], meta.Confidence*100)})
		pf.data = nil // 释放内存,大压缩包场景避免数百 MB 常驻
	}
	task.Emit(TaskEvent{Stage: "done", Percent: 100, Message: fmt.Sprintf("全部完成,共处理 %d 个文件", total)})
	task.Finish(false)
	// 后台预热统计缓存:用户打开总览/发起问答时即命中缓存,无需等 25s 冷计算
	go func() { _, _ = s.computeStats(caseID) }()
}

// expandArchives 上传分流前的压缩包展开:zip/rar/7z(含嵌套)解压,
// 内部数据文件流式交付:逐个写盘留存(证据链完整)后立即释放内存,解析阶段按需从盘读回;
// 系统杂项与非数据扩展名跳过
func (s *Server) expandArchives(task *Task, caseID int64, pends []pendingFile) []pendingFile {
	var out []pendingFile
	// 内容去重:银行反馈包的"压缩文件/"目录与外层展开目录内容重复,同 MD5 只入一次
	seen := map[string]bool{}
	for _, pf := range pends {
		if pf.md5 != "" {
			seen[pf.md5] = true
		}
	}
	dup := 0
	for _, pf := range pends {
		if !parser.IsArchiveFile(pf.name, pf.data) {
			out = append(out, pf)
			continue
		}
		var inner []pendingFile
		skipped, err := parser.ExpandArchive(pf.name, pf.data, func(e parser.ArchiveEntry) error {
			sum := md5.Sum(e.Data)
			if k := hex.EncodeToString(sum[:]); seen[k] {
				dup++
				return nil
			} else {
				seen[k] = true
			}
			safe := strings.Map(func(r rune) rune {
				if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
					return '_'
				}
				return r
			}, filepath.Base(e.Name))
			stored := fmt.Sprintf("%d_%d_%s", caseID, time.Now().UnixMilli(), safe)
			if werr := os.WriteFile(filepath.Join(s.Cfg.UploadDir, stored), e.Data, 0o644); werr != nil {
				return fmt.Errorf("%s 留存失败: %w", e.Name, werr)
			}
			inner = append(inner, pendingFile{
				name:   pf.name + " ≫ " + e.Name,
				data:   nil, // 解析阶段按需从盘读回,避免大压缩包整体驻留内存
				md5:    hex.EncodeToString(sum[:]),
				stored: stored,
			})
			return nil
		})
		if err != nil {
			task.Emit(TaskEvent{Stage: "error", Filename: pf.name,
				Message: fmt.Sprintf("%s 解压失败:%s(原件已留存)", pf.name, err.Error())})
			continue
		}
		if len(inner) == 0 {
			task.Emit(TaskEvent{Stage: "rule", Filename: pf.name,
				Message: fmt.Sprintf("%s 内未发现数据文件(CSV/Excel/PDF/TXT),跳过 %d 个非数据文件", pf.name, skipped)})
			continue
		}
		task.Emit(TaskEvent{Stage: "upload", Filename: pf.name,
			Message: fmt.Sprintf("%s 展开:%d 个数据文件(跳过 %d 个非数据文件、%d 个重复文件)", pf.name, len(inner), skipped, dup)})
		out = append(out, inner...)
	}
	return out
}

// personAttrList PersonRow → 扁平属性列表(kind: phone/address/employer/email/other)
func personAttrList(r parser.PersonRow) []store.PersonAttr {
	var out []store.PersonAttr
	add := func(kind string, vs []parser.PersonValue) {
		for _, v := range vs {
			out = append(out, store.PersonAttr{Kind: kind, Value: v.Value, VType: v.VType})
		}
	}
	add("phone", r.Phones)
	add("address", r.Addresses)
	add("employer", r.Employers)
	add("email", r.Emails)
	add("other", r.Others)
	if r.IDType != "" {
		out = append(out, store.PersonAttr{Kind: "id_type", Value: r.IDType})
	}
	if r.Birth != "" {
		out = append(out, store.PersonAttr{Kind: "birth", Value: r.Birth})
	}
	return out
}

func (s *Server) listTxns(c *gin.Context) {
	id := paramID(c)
	f := store.TxnFilter{
		CaseID:    id,
		FileID:    int64(atoi(c.Query("file_id"), 0)),
		FileIDs:   parseIntIDs(c.Query("file_ids")),
		Account:   strings.TrimSpace(c.Query("account")),
		Accounts:  splitNonEmpty(c.Query("accounts"), ','),
		Direction: c.Query("direction"),
		Query:     strings.TrimSpace(c.Query("q")),
		Page:      atoi(c.Query("page"), 1),
		PageSize:  atoi(c.Query("page_size"), 50),
		MinAmount: atof(c.Query("min_amount")),
		MaxAmount: atof(c.Query("max_amount")),
	}
	txns, total, err := s.DB.ListTransactions(f)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	ok(c, gin.H{"list": txns, "total": total})
}

// parseIntIDs 解析逗号分隔的 ID 列表 "1,2,3"
func parseIntIDs(s string) []int64 {
	if s == "" {
		return nil
	}
	var out []int64
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if v, err := strconv.ParseInt(part, 10, 64); err == nil && v > 0 {
			out = append(out, v)
		}
	}
	return out
}

// txnContext 某笔流水的时间上下文(前/后各 5 笔)
func (s *Server) txnContext(c *gin.Context) {
	id := paramID(c)
	tid, _ := strconv.ParseInt(c.Param("tid"), 10, 64)
	before, target, after, err := s.DB.TxnContext(id, tid, 5)
	if err != nil {
		fail(c, 404, "交易不存在")
		return
	}
	ok(c, gin.H{"before": before, "txn": target, "after": after})
}

// stats 全量统计指标(图表+研判共用;百万笔案件走缓存,数据/口径不变时毫秒级返回)
func (s *Server) stats(c *gin.Context) {
	id := paramID(c)
	e, err := s.computeStats(id)
	if err != nil {
		fail(c, 500, err.Error())
		return
	}
	c.Data(200, "application/json; charset=utf-8", e.ST)
}

// filePreview 原始文件文本预览:文本类(csv/txt)返回解码后内容,二进制类只返回标记
func (s *Server) filePreview(c *gin.Context) {
	f, path, code, msg := s.locateStored(c)
	if code != 0 {
		fail(c, code, msg)
		return
	}
	switch f.FileType {
	case "xlsx", "xls", "pdf":
		ok(c, gin.H{"binary": true, "file_type": f.FileType, "filename": f.Filename})
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fail(c, 404, "留存原件文件缺失")
		return
	}
	if len(data) > 64*1024 { // 预览封顶 64KB
		data = data[:64*1024]
	}
	ok(c, gin.H{"binary": false, "file_type": f.FileType, "filename": f.Filename,
		"content": parser.DecodeText(data)})
}

// fileDownload 下载留存原件
func (s *Server) fileDownload(c *gin.Context) {
	f, path, code, msg := s.locateStored(c)
	if code != 0 {
		fail(c, code, msg)
		return
	}
	c.FileAttachment(path, f.Filename)
}

// locateStored 校验文件归属并定位留存原件路径
func (s *Server) locateStored(c *gin.Context) (store.FileMeta, string, int, string) {
	id := paramID(c)
	fid, _ := strconv.ParseInt(c.Param("fid"), 10, 64)
	f, found, err := s.DB.GetFile(id, fid)
	if err != nil || !found {
		return f, "", 404, "文件不存在"
	}
	if f.StoredPath == "" {
		return f, "", 404, "旧版本上传的文件未留存原件,重新上传后可预览"
	}
	return f, filepath.Join(s.Cfg.UploadDir, filepath.Base(f.StoredPath)), 0, ""
}

// reparse 重解析留存原件:清除该文件旧流水后重新入库。
// 用于解析器升级后回填新字段(如本方卡号),旧文件同时补记 md5/留存路径
func (s *Server) reparse(c *gin.Context) {
	id := paramID(c)
	fid, _ := strconv.ParseInt(c.Param("fid"), 10, 64)
	f, found, err := s.DB.GetFile(id, fid)
	if err != nil || !found {
		fail(c, 404, "文件不存在")
		return
	}
	stored := f.StoredPath
	if stored == "" {
		// 旧版上传未记录路径:按 {案件ID}_*_{文件名} 规约在留存目录里找,取最新
		safe := sanitizeName(f.Filename)
		matches, _ := filepath.Glob(filepath.Join(s.Cfg.UploadDir,
			fmt.Sprintf("%d_*_%s", id, safe)))
		if len(matches) == 0 {
			fail(c, 404, "未找到留存原件,请重新上传文件")
			return
		}
		sort.Strings(matches) // 时间戳命名,字典序=时间序
		stored = filepath.Base(matches[len(matches)-1])
	}
	path := filepath.Join(s.Cfg.UploadDir, stored)
	data, err := os.ReadFile(path)
	if err != nil {
		fail(c, 404, "留存原件读取失败:"+err.Error())
		return
	}

	fb := &parser.AIFallback{Client: s.LLM, Model: s.Cfg.Model}
	res, perr := parser.Parse(f.Filename, data, fb)
	if perr != nil {
		fail(c, 500, "重解析失败:"+perr.Error())
		return
	}

	if err := s.DB.DeleteTxnsByFile(fid); err != nil {
		fail(c, 500, "旧流水清理失败:"+err.Error())
		return
	}
	for i := range res.Txns {
		res.Txns[i].CaseID = id
		res.Txns[i].FileID = fid
	}
	if _, err := s.DB.InsertTransactions(res.Txns); err != nil {
		fail(c, 500, "流水入库失败:"+err.Error())
		return
	}

	f.Count = len(res.Txns)
	f.Confidence = res.Confidence
	f.Method = res.Method
	f.Owner = res.Owner
	f.TimeRange = res.TimeRange
	f.Message = res.Message
	if f.MD5 == "" {
		sum := md5.Sum(data)
		f.MD5 = hex.EncodeToString(sum[:])
	}
	f.StoredPath = stored
	if err := s.DB.UpdateFileMeta(&f); err != nil {
		fail(c, 500, "文件元信息更新失败:"+err.Error())
		return
	}
	ok(c, gin.H{"count": f.Count, "owner": f.Owner, "method": f.Method})
}

// sanitizeName 与上传留存一致的文件名清洗
func sanitizeName(name string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, filepath.Base(name))
}

// modelFromQuery 模型选择:请求参数优先,其次配置
func (s *Server) modelFromQuery(c *gin.Context) string {
	if m := c.Query("model"); m != "" {
		return m
	}
	return s.Cfg.Model
}

func atoi(s string, def int) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return def
		}
		n = n*10 + int(r-'0')
	}
	if n == 0 {
		return def
	}
	return n
}

func atof(s string) float64 {
	var v float64
	if s == "" {
		return 0
	}
	fmt.Sscanf(s, "%f", &v)
	return v
}

// splitNonEmpty 按分隔符切分并去空
func splitNonEmpty(s string, sep rune) []string {
	f := func(r rune) bool { return r == sep }
	var out []string
	for _, p := range strings.FieldsFunc(s, f) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
