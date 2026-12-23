package storage

import (
	"context"
	"fmt"
	"os"
	"time"
)

// TryLock distinguishes actual ownership contention from filesystem latency.
// Opening a lock file can be slow; it must not be mistaken for a held lock by
// a short wall-clock timeout. The caller's cancellation is still honored.
// A nil release with no error means another owner holds the lock.
func TryLock(ctx context.Context, path string) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		f.Close()
		return nil, err
	}
	locked, err := tryLock(f)
	if err != nil || !locked {
		f.Close()
		return nil, err
	}
	return func() { unlock(f); f.Close() }, nil
}

// Lock acquires an OS file lock. The kernel releases it on process exit, so
// crashes do not leave stale lock files that block subsequent sessions.
func Lock(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			f.Close()
			return nil, err
		}
		locked, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if locked {
			return func() { unlock(f); f.Close() }, nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
