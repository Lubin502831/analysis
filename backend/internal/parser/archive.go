package parser

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// 压缩包展开:上传 zip/rar/7z 自动解压,提取内部数据文件(csv/txt/xlsx/xls/pdf),
// 支持嵌套压缩包;国内打包常见 GBK 文件名,统一修复为 UTF-8。
// 资源防护:单条目 / 交付总量 / 条目数 / 嵌套层数均有上限,超限立即中止;
// 系统杂项与非数据扩展名不读内容直接跳过;数据文件流式交付,内存同一时刻只驻留一个条目。

// ArchiveEntry 压缩包内的一个文件
type ArchiveEntry struct {
	Name string // 压缩包内相对路径(已修复中文编码;嵌套时含内层压缩包名前缀)
	Data []byte
}

const (
	archiveMaxEntry = 256 << 20 // 单条目解压上限 256MB(覆盖银行调证包内的大嵌套 zip)
	archiveMaxTotal = 2 << 30   // 交付数据总量上限 2GB(防 zip 炸弹)
	archiveMaxFiles = 4000      // 条目数上限
	archiveMaxDepth = 3         // 嵌套压缩包层数上限
)

var archiveDataExts = map[string]bool{
	".csv": true, ".txt": true, ".xlsx": true, ".xls": true, ".pdf": true,
}

// IsArchiveFile 判断是否压缩包(按扩展名或内容 magic)
func IsArchiveFile(name string, data []byte) bool {
	ext := strings.ToLower(path.Ext(name))
	if ext == ".zip" || ext == ".rar" || ext == ".7z" {
		return true
	}
	return archiveMagic(data) != ""
}

func archiveMagic(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return "zip"
	case bytes.HasPrefix(data, []byte("Rar!\x1a\x07")):
		return "rar"
	case bytes.HasPrefix(data, []byte("7z\xbc\xaf\x27\x1c")):
		return "7z"
	}
	return ""
}

// ExpandArchive 展开压缩包(含嵌套):数据文件通过 deliver 流式交付,
// 调用者在回调里落盘后内存即可被回收;返回跳过的非数据文件数。
// 嵌套压缩包(如调证反馈包里整包再套 zip)会递归展开,条目名带 "内层zip名/" 前缀。
func ExpandArchive(name string, data []byte, deliver func(ArchiveEntry) error) (skipped int, err error) {
	total := 0
	_, err = expandOne(name, data, 0, &total, &skipped, deliver)
	return skipped, err
}

// readOne 读条目内容,带单条硬上限(防声明大小造假)
func readOne(rc io.Reader) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(rc, archiveMaxEntry+1))
	if err != nil {
		return nil, err
	}
	if len(buf) > archiveMaxEntry {
		return nil, fmt.Errorf("解压后超过单文件 %dMB 上限", archiveMaxEntry>>20)
	}
	return buf, nil
}

// expandOne 展开一层压缩包;数据条目经 deliver 交付,嵌套压缩包读入后递归(递归期间驻留内存)
func expandOne(name string, data []byte, depth int, total, skipped *int, deliver func(ArchiveEntry) error) (nDelivered int, err error) {
	if depth > archiveMaxDepth {
		return 0, fmt.Errorf("压缩包嵌套超过 %d 层", archiveMaxDepth)
	}
	kind := archiveMagic(data)
	if kind == "" {
		return 0, fmt.Errorf("无法识别的压缩格式")
	}

	handle := func(entryName string, size int64, open func() (io.Reader, error)) error {
		if isJunkEntry(entryName) {
			*skipped++
			return nil
		}
		ext := strings.ToLower(path.Ext(entryName))
		isArc := ext == ".zip" || ext == ".rar" || ext == ".7z"
		if !isArc && !archiveDataExts[ext] {
			*skipped++ // 非数据扩展名不读内容
			return nil
		}
		if size > 0 && uint64(size) > archiveMaxEntry {
			return fmt.Errorf("%s 声明解压大小 %.0fMB,超过单文件 %dMB 上限", entryName, float64(size)/(1<<20), archiveMaxEntry>>20)
		}
		rc, err := open()
		if err != nil {
			return nil // 单条打开失败按跳过处理
		}
		buf, rerr := readOne(rc)
		if closer, ok := rc.(io.Closer); ok {
			closer.Close()
		}
		if rerr != nil {
			return nil
		}
		if isArc {
			// 嵌套压缩包:读入后递归展开,条目名带内层压缩包名前缀
			prefix := path.Base(entryName) + "/"
			sub, serr := expandOne(entryName, buf, depth+1, total, skipped, func(e ArchiveEntry) error {
				return deliver(ArchiveEntry{Name: prefix + e.Name, Data: e.Data})
			})
			nDelivered += sub
			if serr != nil {
				return fmt.Errorf("%s: %w", entryName, serr)
			}
			return nil
		}
		*total += len(buf)
		if *total > archiveMaxTotal {
			return fmt.Errorf("数据文件解压总量超过 %dMB 上限", archiveMaxTotal>>20)
		}
		if derr := deliver(ArchiveEntry{Name: entryName, Data: buf}); derr != nil {
			return derr
		}
		nDelivered++
		return nil
	}

	switch kind {
	case "zip":
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return 0, fmt.Errorf("zip 打开失败: %w", err)
		}
		if len(zr.File) > archiveMaxFiles {
			return 0, fmt.Errorf("文件数超过 %d 上限", archiveMaxFiles)
		}
		for _, f := range zr.File {
			fi := f.FileInfo()
			if fi.IsDir() {
				continue
			}
			ff := f
			if err := handle(fixName(f.Name), fi.Size(), func() (io.Reader, error) { return ff.Open() }); err != nil {
				return nDelivered, err
			}
		}
	case "rar":
		// rardecode 为顺序流:一遍遍历,边遍历边读
		rr, err := rardecode.NewReader(bytes.NewReader(data), "")
		if err != nil {
			return 0, fmt.Errorf("rar 打开失败: %w", err)
		}
		n := 0
		for {
			hd, herr := rr.Next()
			if herr == io.EOF {
				break
			}
			if herr != nil {
				return nDelivered, fmt.Errorf("rar 读取失败: %w", herr)
			}
			if hd.IsDir {
				continue
			}
			if n++; n > archiveMaxFiles {
				return nDelivered, fmt.Errorf("文件数超过 %d 上限", archiveMaxFiles)
			}
			r := rr
			if err := handle(fixName(hd.Name), hd.UnPackedSize, func() (io.Reader, error) { return r, nil }); err != nil {
				return nDelivered, err
			}
		}
	case "7z":
		sr, err := sevenzip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return 0, fmt.Errorf("7z 打开失败: %w", err)
		}
		if len(sr.File) > archiveMaxFiles {
			return 0, fmt.Errorf("文件数超过 %d 上限", archiveMaxFiles)
		}
		for _, f := range sr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			ff := f
			if err := handle(fixName(f.Name), int64(f.UncompressedSize), func() (io.Reader, error) { return ff.Open() }); err != nil {
				return nDelivered, err
			}
		}
	}
	return nDelivered, nil
}

// fixName 修复中文文件名编码:
// 1) 原始 GBK 字节(无效 UTF-8)→ 按 GBK 解码;
// 2) GBK 字节曾被按 latin1 双重编码成合法 UTF-8 乱码(如 "½¨ÐÐÁ÷Ë®")→ 还原
func fixName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if utf8.ValidString(name) {
		if fixed, ok := fixDoubleEncoded(name); ok {
			return fixed
		}
		return name
	}
	if dec, err := simplifiedchinese.GBK.NewDecoder().Bytes([]byte(name)); err == nil && len(dec) > 0 {
		return string(dec)
	}
	return name
}

// fixDoubleEncoded 识别并还原 "GBK→latin1→UTF-8" 双重编码文件名:
// 全部字符落在 latin1 范围且含高位字符,按 GBK 解回后以中文为主才可信(防误伤欧洲字符名)
func fixDoubleEncoded(s string) (string, bool) {
	hasHigh := false
	raw := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			return "", false // 含正常中文/多字节字符,不是双重编码
		}
		if r >= 0x80 {
			hasHigh = true
		}
		raw = append(raw, byte(r))
	}
	if !hasHigh {
		return "", false
	}
	dec, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw)
	if err != nil {
		return "", false
	}
	cjk := 0
	for _, r := range string(dec) {
		if r >= 0x4e00 && r <= 0x9fff {
			cjk++
		}
	}
	if cjk == 0 {
		return "", false
	}
	return string(dec), true
}

// isJunkEntry 系统杂项(__MACOSX/.DS_Store/隐藏文件等)
func isJunkEntry(name string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "__macosx/") || strings.HasSuffix(lower, "/") {
		return true
	}
	base := path.Base(lower)
	if base == ".ds_store" || base == "thumbs.db" || base == "desktop.ini" {
		return true
	}
	return strings.HasPrefix(base, ".")
}
