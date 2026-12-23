package config

import (
	"fmt"
	"io"
	"os"
)

const MaxSettingsBytes = 8 << 20

// readSettingsFile rejects devices/directories before reading and bounds memory
// even when a regular file grows during the read. Missing files stay optional.
func readSettingsFile(path string, limit int) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("settings must be a regular file")
	}
	if info.Size() > MaxSettingsBytes {
		return nil, fmt.Errorf("settings exceed 8 MiB")
	}
	if info.Size() > int64(limit) {
		return nil, fmt.Errorf("settings sources exceed 32 MiB combined")
	}
	file, err := openSettings(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxSettingsBytes {
		return nil, fmt.Errorf("settings must be a regular file within 8 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxSettingsBytes {
		return nil, fmt.Errorf("settings exceed 8 MiB")
	}
	if len(data) > limit {
		return nil, fmt.Errorf("settings sources exceed 32 MiB combined")
	}
	return data, nil
}

func readManagedEntries(path string) ([]os.DirEntry, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("managed settings path must be a directory")
	}
	file, err := openSettings(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	entries, err := file.ReadDir(129)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > 128 {
		return nil, fmt.Errorf("managed settings directory exceeds 128 entries")
	}
	return entries, nil
}
