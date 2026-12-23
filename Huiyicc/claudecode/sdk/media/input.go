package media

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/message"
)

const MaxInputBytes = 32 << 20

// NormalizeInput accepts the public text/image/PDF user content subset.
// Unsupported blocks and sources are errors instead of silently disappearing
// from the request. Media is prepared with the same limits as the Read tool.
func NormalizeInput(content message.ContentValue) (message.ContentValue, error) {
	return normalizeContent(content, "user", 100, 8<<20, MaxInputBytes)
}

// NormalizeToolOutput checks model-facing tool content without interpreting it
// as a user prompt. The MCP transport and persisted artifacts share a 16 MiB
// limit; images use the same decoding and resizing as Read and user input.
func NormalizeToolOutput(content message.ContentValue) (message.ContentValue, error) {
	return normalizeContent(content, "tool output", 1000, 16<<20, 16<<20)
}

func normalizeContent(content message.ContentValue, label string, maxBlocks, maxTextBytes, maxBytes int) (message.ContentValue, error) {
	if content.Text != nil {
		if len(*content.Text) > maxTextBytes {
			return message.ContentValue{}, fmt.Errorf("%s text exceeds %d MiB limit", label, maxTextBytes>>20)
		}
		return content, nil
	}
	if len(content.Blocks) > maxBlocks {
		return message.ContentValue{}, fmt.Errorf("%s exceeds %d content blocks", label, maxBlocks)
	}
	blocks := make([]message.ContentBlock, 0, len(content.Blocks))
	totalBytes := 0
	textBytes := 0
	for i, block := range content.Blocks {
		prepared, size, err := normalizeBlock(block, maxTextBytes)
		if err != nil {
			return message.ContentValue{}, fmt.Errorf("%s content block %d: %w", label, i+1, err)
		}
		totalBytes += size
		if prepared.Type == message.BlockText {
			textBytes += size
			if textBytes > maxTextBytes {
				return message.ContentValue{}, fmt.Errorf("%s text exceeds %d MiB limit", label, maxTextBytes>>20)
			}
		}
		if totalBytes > maxBytes {
			return message.ContentValue{}, fmt.Errorf("%s content exceeds %d MiB limit", label, maxBytes>>20)
		}
		blocks = append(blocks, prepared)
	}
	return message.ContentValue{Blocks: blocks}, nil
}

func normalizeBlock(block message.ContentBlock, maxTextBytes int) (message.ContentBlock, int, error) {
	if block.Type == message.BlockText {
		if block.Text == nil || len(*block.Text) > maxTextBytes {
			return message.ContentBlock{}, 0, fmt.Errorf("text block requires text within the %d MiB limit", maxTextBytes>>20)
		}
		return message.ContentBlock{Type: message.BlockText, Text: block.Text}, len(*block.Text), nil
	}
	if block.Type != message.BlockImage && block.Type != message.BlockDocument {
		return message.ContentBlock{}, 0, fmt.Errorf("unsupported block type %q (supported: text, image, document)", block.Type)
	}
	source, ok := block.Additional()["source"].(map[string]any)
	if !ok {
		return message.ContentBlock{}, 0, fmt.Errorf("media block requires a source")
	}
	if source["type"] == "url" {
		rawURL, _ := source["url"].(string)
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed == nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || len(rawURL) > 8192 {
			return message.ContentBlock{}, 0, fmt.Errorf("media URL must be an absolute HTTP(S) URL without user credentials")
		}
		prepared := message.ContentBlock{Type: block.Type}
		prepared.SetAdditional("source", map[string]any{"type": "url", "url": rawURL})
		return prepared, len(rawURL), nil
	}
	if source["type"] != "base64" {
		return message.ContentBlock{}, 0, fmt.Errorf("unsupported media source type; use base64 or url")
	}
	encoded, _ := source["data"].(string)
	mime, _ := source["media_type"].(string)
	if len(encoded) > base64.StdEncoding.EncodedLen(MaxFileBytes) {
		return message.ContentBlock{}, 0, fmt.Errorf("media exceeds 20 MiB input limit")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 || len(raw) > MaxFileBytes {
		return message.ContentBlock{}, 0, fmt.Errorf("media data must be non-empty base64 within the 20 MiB limit")
	}
	if block.Type == message.BlockDocument {
		if mime != "application/pdf" || !bytes.HasPrefix(raw, []byte("%PDF-")) {
			return message.ContentBlock{}, 0, fmt.Errorf("document requires application/pdf data with a PDF header")
		}
		return Block(message.BlockDocument, mime, raw), len(encoded), nil
	}
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return message.ContentBlock{}, 0, fmt.Errorf("unsupported image media_type %q", mime)
	}
	prepared, _, err := Image(raw)
	if err != nil {
		return message.ContentBlock{}, 0, err
	}
	actual, _ := prepared.Additional()["source"].(map[string]any)
	return prepared, len(fmt.Sprint(actual["data"])), nil
}

func Text(content message.ContentValue) string {
	if content.Text != nil {
		return *content.Text
	}
	var text []string
	for _, block := range content.Blocks {
		if block.Type == message.BlockText && block.Text != nil && *block.Text != "" {
			text = append(text, *block.Text)
		}
	}
	return strings.Join(text, "\n")
}

func InputSize(content message.ContentValue) int {
	if content.Text != nil {
		return len(*content.Text)
	}
	size := 0
	for _, block := range content.Blocks {
		if block.Text != nil {
			size += len(*block.Text)
		}
		if source, ok := block.Additional()["source"].(map[string]any); ok {
			for _, key := range []string{"data", "url"} {
				if value, ok := source[key].(string); ok {
					size += len(value)
				}
			}
		}
	}
	return size
}
