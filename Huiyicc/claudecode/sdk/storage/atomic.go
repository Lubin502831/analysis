// Package storage provides durable replacement for small session state files.
package storage

import (
	"io"
	"os"
	"path/filepath"
)

// WriteFile replaces path only after a complete write and sync. A failed write
// leaves the last committed version intact. The temporary file stays on the
// same filesystem so Rename is atomic on supported local filesystems.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".claude-state-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(mode); err == nil {
		var n int
		n, err = f.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := renameState(tmp, path); err != nil {
		return err
	}
	return syncParent(path)
}
