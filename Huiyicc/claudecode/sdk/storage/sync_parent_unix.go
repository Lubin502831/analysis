//go:build !windows

package storage

import (
	"os"
	"path/filepath"
)

// syncParent makes a published rename or link durable after the file itself
// has been synced. Without this, a power loss can discard the directory entry.
func syncParent(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
