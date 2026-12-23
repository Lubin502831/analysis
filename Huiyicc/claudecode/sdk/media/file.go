package media

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// ErrReadLimit distinguishes a bounded read from corrupt or inaccessible data.
// Automatic context restoration can retain a path reference for this case.
var ErrReadLimit = errors.New("file exceeds Read limits")

func ReadFile(path string, limit int64) ([]byte, error) {
	before, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("media input requires a regular file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, fmt.Errorf("media file changed while opening it")
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%w: file exceeds %d MiB read limit", ErrReadLimit, limit>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: file grew beyond the read limit", ErrReadLimit)
	}
	return data, err
}

func FromFile(path string) (message.ContentBlock, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".pdf":
	default:
		return message.ContentBlock{}, fmt.Errorf("attachments support PNG, JPEG, GIF, WebP and PDF files")
	}
	raw, err := ReadFile(path, MaxFileBytes)
	if err != nil {
		return message.ContentBlock{}, err
	}
	if ext == ".pdf" {
		if !bytes.HasPrefix(raw, []byte("%PDF-")) {
			return message.ContentBlock{}, fmt.Errorf("PDF attachment has no PDF header")
		}
		return Block(message.BlockDocument, "application/pdf", raw), nil
	}
	block, _, err := Image(raw)
	return block, err
}
