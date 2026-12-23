//go:build !windows && !darwin

package storage

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func checkUpdateLinks(path string, info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 {
		return fmt.Errorf("file updates do not replace hard links: %s", path)
	}
	return nil
}

func prepareReplacement(path string, f *os.File, before *FileVersion) error {
	if before == nil {
		return nil
	}
	stat, ok := before.Info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot preserve file ownership")
	}
	if err := f.Chown(int(stat.Uid), int(stat.Gid)); err != nil {
		return err
	}
	if err := f.Chmod(before.Info.Mode().Perm()); err != nil {
		return err
	}
	// Keep ACLs and extended attributes. Fail before replacement if any cannot
	// be preserved rather than silently weakening the original file's access.
	n, err := unix.Listxattr(path, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil {
		return err
	}
	if n > 1<<20 {
		return fmt.Errorf("file extended attributes exceed 1 MiB")
	}
	names := make([]byte, n)
	n, err = unix.Listxattr(path, names)
	if err != nil {
		return err
	}
	if n > len(names) {
		return ErrFileChanged
	}
	originalNames := strings.Split(string(names[:n]), "\x00")
	present := make(map[string]bool, len(originalNames))
	for _, name := range originalNames {
		if name == "security.capability" {
			return fmt.Errorf("file updates do not replace executables with Linux file capabilities")
		}
		present[name] = true
	}
	// A temporary file can inherit a different ACL from the directory. Remove
	// attributes absent from the source, including an inherited POSIX ACL.
	size, err := unix.Flistxattr(int(f.Fd()), nil)
	if err != nil {
		return err
	}
	if size > 1<<20 {
		return fmt.Errorf("temporary file extended attributes exceed 1 MiB")
	}
	inherited := make([]byte, size)
	size, err = unix.Flistxattr(int(f.Fd()), inherited)
	if err != nil {
		return err
	}
	if size > len(inherited) {
		return ErrFileChanged
	}
	for _, name := range strings.Split(string(inherited[:size]), "\x00") {
		if name != "" && !present[name] {
			if err := unix.Fremovexattr(int(f.Fd()), name); err != nil {
				return err
			}
		}
	}
	for _, name := range originalNames {
		if name == "" {
			continue
		}
		size, err := unix.Getxattr(path, name, nil)
		if err != nil {
			return err
		}
		if size > 1<<20 {
			return fmt.Errorf("file extended attribute exceeds 1 MiB")
		}
		value := make([]byte, size)
		size, err = unix.Getxattr(path, name, value)
		if err != nil {
			return err
		}
		if size > len(value) {
			return ErrFileChanged
		}
		if err := unix.Fsetxattr(int(f.Fd()), name, value[:size], 0); err != nil {
			return err
		}
	}
	return nil
}

func commitReplacement(tmp, path string, exists bool) error {
	if exists {
		return os.Rename(tmp, path)
	}
	// Link publishes the prepared file without clobbering a concurrent create.
	// UpdateFile removes the temporary name after the link succeeds.
	return os.Link(tmp, path)
}
