//go:build windows

package storage

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func openForWriteCheck(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY, 0)
}

func checkUpdateLinks(path string, _ os.FileInfo) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if info.NumberOfLinks > 1 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("file updates do not replace hard links or reparse points: %s", path)
	}
	return nil
}

func prepareReplacement(_ string, f *os.File, _ *FileVersion) error {
	return f.Chmod(0644)
}

func commitReplacement(tmp, path string, exists bool) error {
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if !exists {
		// No REPLACE_EXISTING: a concurrently created file must survive.
		return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
	}
	// ReplaceFile preserves the target's DACL and other Windows metadata. Do
	// not fall back to MoveFileEx or ignore ACL/metadata merge failures.
	ok, _, callErr := replaceFileW.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), 0, 0, 0, 0)
	if ok == 0 {
		return fmt.Errorf("replace file: %w", callErr)
	}
	return nil
}
