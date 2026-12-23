//go:build !windows

package storage

import "os"

func renameState(from, to string) error { return os.Rename(from, to) }
