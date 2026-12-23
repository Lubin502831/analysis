package storage

import (
	"os"
	"path/filepath"
)

func ResolveDirectory(path string) (string, error) { return ResolvePath(path) }

// CanonicalPath resolves the existing prefix, preserving missing suffixes for
// new-file permission checks. It never mistakes a dangling link for a normal
// missing directory or silently falls back after a permission/IO error.
func CanonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	candidate := absolute
	var suffix []string
	for {
		resolved, err := ResolvePath(candidate)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		if info, statErr := os.Lstat(candidate); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", err
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return "", err
		}
		suffix = append(suffix, filepath.Base(candidate))
		candidate = parent
	}
}
