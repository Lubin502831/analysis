package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
)

var ErrFileChanged = errors.New("file changed; read it again before modifying it")

// FileVersion identifies the raw bytes and the file that supplied them. Never
// use mtime alone as proof that a file is unchanged (editors can preserve it).
// Versions are immutable and local to the process, not persistent snapshots.
type FileVersion struct {
	Digest [sha256.Size]byte
	Info   os.FileInfo
}

func (v *FileVersion) Equal(other *FileVersion) bool {
	return v != nil && other != nil && v.Info != nil && other.Info != nil &&
		v.Digest == other.Digest && os.SameFile(v.Info, other.Info) &&
		v.Info.Size() == other.Info.Size() && v.Info.Mode() == other.Info.Mode()
}

// ReadFileVersion reads a bounded regular file and checks that the pathname
// still refers to the opened file. The digest includes BOMs and line endings.
func ReadFileVersion(ctx context.Context, path string, limit int64) ([]byte, *FileVersion, error) {
	var data bytes.Buffer
	version, err := inspectFile(ctx, path, limit, &data)
	if err != nil {
		return nil, nil, err
	}
	return data.Bytes(), version, nil
}

func inspectFile(ctx context.Context, path string, limit int64, dst io.Writer) (*FileVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("a regular file is required: %s", path)
	}
	if before.Size() > limit {
		return nil, fmt.Errorf("file exceeds the %d byte limit: %s", limit, path)
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrFileChanged
		}
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, ErrFileChanged
	}
	hash := sha256.New()
	var out io.Writer = hash
	if dst != nil {
		out = io.MultiWriter(hash, dst)
	}
	n, err := io.Copy(out, io.LimitReader(contextReader{ctx, f}, limit+1))
	if err != nil {
		return nil, err
	}
	if n > limit {
		return nil, fmt.Errorf("file exceeds the %d byte limit: %s", limit, path)
	}
	after, err := f.Stat()
	if err != nil {
		return nil, err
	}
	current, err := os.Stat(path)
	if err != nil {
		return nil, ErrFileChanged
	}
	if n != info.Size() || !sameReadMetadata(info, after) || !sameReadMetadata(info, current) {
		return nil, ErrFileChanged
	}
	return &FileVersion{Digest: [sha256.Size]byte(hash.Sum(nil)), Info: info}, nil
}

func sameReadMetadata(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
