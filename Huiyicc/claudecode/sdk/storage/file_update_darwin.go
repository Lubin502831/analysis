//go:build darwin

package storage

import (
	"fmt"
	"os"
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

func createReplacement(path, dir string, before *FileVersion) (*os.File, error) {
	if before == nil {
		return createNewReplacement(dir)
	}
	f, err := os.CreateTemp(dir, ".claude-write-*")
	if err != nil {
		return f, err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return nil, err
	}
	if err := os.Remove(name); err != nil {
		return nil, err
	}
	// sys/clonefile.h: CLONE_ACL copies the native ACL as well as ordinary
	// metadata and extended attributes. Refuse filesystems without cloning;
	// copying only mode bits would silently drop a macOS ACL.
	const cloneACL = 0x0004
	if err := unix.Clonefile(path, name, unix.CLONE_NOFOLLOW|cloneACL); err != nil {
		return nil, fmt.Errorf("prepare file replacement with ACLs (filesystem cloning required): %w", err)
	}
	f, err = os.OpenFile(name, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		_ = os.Remove(name)
	}
	return f, err
}

func prepareReplacement(_ string, _ *os.File, _ *FileVersion) error {
	return nil // Metadata was copied by clonefile, including the native ACL.
}

func commitReplacement(tmp, path string, exists bool) error {
	if exists {
		return os.Rename(tmp, path)
	}
	return os.Link(tmp, path)
}
