//go:build !windows

package storage

import (
	"os"
	"syscall"
)

func openForWriteCheck(path string) (*os.File, error) {
	// If a file was swapped for a FIFO, fail/check its identity without hanging.
	return os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
}
