//go:build unix

package config

import (
	"os"

	"golang.org/x/sys/unix"
)

// Nonblocking open prevents a regular file replaced by a FIFO between stat and
// open from hanging startup/doctor. The caller checks the opened file's type.
func openSettings(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
