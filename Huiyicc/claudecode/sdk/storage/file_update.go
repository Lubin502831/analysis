package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// UpdateFile serializes cooperating writers, reads the current version, then
// prepares and syncs a replacement before checking for conflicts and committing.
// A nil version passed to update means the target does not exist.
// Links and special files are rejected: replacing them would change their
// meaning or silently break other names for the same file.
//
// This is not a checkpoint or an OS sandbox. An unrelated process can still
// race the final check and replacement; network filesystems can offer weaker
// rename/durability semantics. No in-place truncation is used on any platform.
func UpdateFile(ctx context.Context, path string, limit int64, update func([]byte, *FileVersion) ([]byte, error)) (*FileVersion, error) {
	return updateFile(ctx, path, limit, nil, update)
}

// RestoreFile also restores saved permission bits, including when recreating
// a file removed by a checkpoint. Existing ACLs are preserved as in UpdateFile.
func RestoreFile(ctx context.Context, path string, limit int64, mode os.FileMode, update func([]byte, *FileVersion) ([]byte, error)) (*FileVersion, error) {
	mode = mode.Perm()
	return updateFile(ctx, path, limit, &mode, update)
}

func updateFile(ctx context.Context, path string, limit int64, mode *os.FileMode, update func([]byte, *FileVersion) ([]byte, error)) (*FileVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkUpdateTarget(path); err != nil {
		return nil, err
	}
	canonical, err := CanonicalPath(path)
	if err != nil {
		return nil, err
	}
	release, err := lockFileUpdate(ctx, canonical)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := checkUpdatePath(path, canonical); err != nil {
		return nil, err
	}
	raw, before, err := ReadFileVersion(ctx, canonical, limit)
	if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	if before != nil {
		// A writable directory alone must not bypass the target's write ACL.
		if err := checkFileWriteAccess(canonical, before); err != nil {
			return nil, err
		}
	}
	data, err := update(raw, before)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("updated file exceeds the %d byte limit", limit)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := filepath.Dir(canonical)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	// On Windows os.Stat can defer loading the file ID until SameFile is
	// called, which is too late if this path has already been replaced.
	parentHandle, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	parent, err := parentHandle.Stat()
	parentHandle.Close()
	if err != nil {
		return nil, err
	}
	f, err := createReplacement(canonical, dir, before)
	if err != nil {
		return nil, err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if n, err := f.Write(data); err != nil {
		return nil, err
	} else if n != len(data) {
		return nil, io.ErrShortWrite
	}
	if err := prepareReplacement(canonical, f, before); err != nil {
		return nil, err
	}
	if mode != nil {
		if err := f.Chmod(*mode); err != nil {
			return nil, err
		}
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := checkUpdatePath(path, canonical); err != nil {
		return nil, err
	}
	currentParent, err := os.Stat(dir)
	if err != nil || !os.SameFile(parent, currentParent) {
		return nil, ErrFileChanged
	}
	current, err := inspectFile(ctx, canonical, limit, nil)
	if before == nil {
		if !os.IsNotExist(err) {
			if err != nil {
				return nil, err
			}
			return nil, ErrFileChanged
		}
	} else if err != nil || !before.Equal(current) {
		return nil, ErrFileChanged
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := commitReplacement(tmp, canonical, before != nil); err != nil {
		return nil, err
	}
	if err := syncParent(canonical); err != nil {
		return nil, err
	}
	return &FileVersion{Digest: sha256.Sum256(data), Info: info}, nil
}

const maxFileReadForDelete = 1 << 30

// DeleteFile removes a regular file only if its current identity and digest
// still match expected. It is used by checkpoint restore for files created by
// a tool; user replacements are rejected.
func DeleteFile(ctx context.Context, path string, expected *FileVersion) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if expected == nil {
		return fmt.Errorf("expected file version is required")
	}
	if err := checkUpdateTarget(path); err != nil {
		return err
	}
	canonical, err := CanonicalPath(path)
	if err != nil {
		return err
	}
	release, err := lockFileUpdate(ctx, canonical)
	if err != nil {
		return err
	}
	defer release()
	if err := checkUpdatePath(path, canonical); err != nil {
		return err
	}
	_, current, err := ReadFileVersion(ctx, canonical, maxFileReadForDelete)
	if err != nil {
		return err
	}
	if current == nil || current.Digest != expected.Digest || !os.SameFile(current.Info, expected.Info) {
		return ErrFileChanged
	}
	if err := os.Remove(canonical); err != nil {
		return err
	}
	return syncParent(canonical)
}

func checkFileWriteAccess(path string, before *FileVersion) error {
	f, err := openForWriteCheck(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before.Info, info) || !info.Mode().IsRegular() {
		return ErrFileChanged
	}
	return nil
}

func checkUpdateTarget(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return fmt.Errorf("file updates require a regular file without links or special mode bits: %s", path)
	}
	if info.Mode().Perm()&0222 == 0 {
		return fmt.Errorf("file is read-only: %s", path)
	}
	return checkUpdateLinks(path, info)
}

func checkUpdatePath(path, canonical string) error {
	if err := checkUpdateTarget(path); err != nil {
		return err
	}
	current, err := CanonicalPath(path)
	if err != nil {
		return err
	}
	if current != canonical {
		return ErrFileChanged
	}
	return nil
}

func lockFileUpdate(ctx context.Context, path string) (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "claudecode", "file-locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	key := sha256.Sum256([]byte(path))
	// Fixed stripes bound disk usage; collisions only serialize unrelated files.
	return Lock(ctx, filepath.Join(dir, fmt.Sprintf("%02x.lock", key[0])))
}

func createNewReplacement(dir string) (*os.File, error) {
	// O_EXCL protects the temporary name, and OpenFile respects the user's
	// umask/default ACL. Chmod(0644) on a 0600 temp would bypass a strict umask.
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	name := filepath.Join(dir, fmt.Sprintf(".claude-write-%x", id))
	return os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0644)
}
