package parser

import (
	"bytes"
	"regexp"
	"strings"
)

// 魔数嗅探
var (
	htmlHead = regexp.MustCompile(`(?is)^\s*(<\?xml[^>]*\?>\s*)?(<!doctype[^>]*>\s*)?<html`)
	zipMagic = []byte{0x50, 0x4B, 0x03, 0x04}         // xlsx 实为 zip
	oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1} // 旧版 .xls / doc
)

func isHTMLBytes(data []byte) bool {
	head := bytes.TrimSpace(data[:min(len(data), 512)])
	return htmlHead.Match(head)
}

func isZipBytes(data []byte) bool {
	return len(data) > 4 && bytes.HasPrefix(data, zipMagic)
}

func isOLE2Bytes(data []byte) bool {
	return len(data) > 8 && bytes.HasPrefix(data, oleMagic)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var (
	reRow   = regexp.MustCompile(`(?is)<tr[^>]*>(.*?)</tr>`)
	reCell  = regexp.MustCompile(`(?is)<t[dh][^>]*>(.*?)</t[dh]>`)
	reTag   = regexp.MustCompile(`(?s)<[^>]*>`)
	reEntity = map[string]string{"&nbsp;": " ", "&amp;": "&", "&lt;": "<", "&gt;": ">", "&quot;": `"`, "&#39;": "'"}
)

// readHTMLTable 解析 HTML 表格型"xls"(部分网银导出实为 HTML)
func readHTMLTable(data []byte) ([][]string, error) {
	text := decodeText(data)
	var rows [][]string
	for _, m := range reRow.FindAllStringSubmatch(text, -1) {
		var cells []string
		for _, cm := range reCell.FindAllStringSubmatch(m[1], -1) {
			c := reTag.ReplaceAllString(cm[1], "")
			for k, v := range reEntity {
				c = strings.ReplaceAll(c, k, v)
			}
			cells = append(cells, strings.TrimSpace(ToHalfWidth(c)))
		}
		if len(cells) > 0 {
			rows = append(rows, cells)
		}
	}
	return rows, nil
}
