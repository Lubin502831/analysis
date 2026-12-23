//go:build !darwin

package storage

import "os"

func createReplacement(_ string, dir string, before *FileVersion) (*os.File, error) {
	if before == nil {
		return createNewReplacement(dir)
	}
	return os.CreateTemp(dir, ".claude-write-*")
}
