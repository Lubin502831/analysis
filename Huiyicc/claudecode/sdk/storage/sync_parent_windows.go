//go:build windows

package storage

// Windows publication uses MoveFileEx with WRITE_THROUGH for new files and
// ReplaceFile for existing files. Directory handles do not provide a portable
// FlushFileBuffers contract, so there is no additional parent operation here.
func syncParent(string) error { return nil }
