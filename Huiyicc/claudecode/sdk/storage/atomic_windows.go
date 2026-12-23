//go:build windows

package storage

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Windows readers without FILE_SHARE_DELETE temporarily prevent replacement.
// Retry only the already prepared state file; never remove the destination or
// retry preparation. Permanent ACL denial still fails within a bounded delay.
func renameState(from, to string) error {
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		err := os.Rename(from, to)
		if err == nil || (!errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION)) || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}
