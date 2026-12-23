package tools

import (
	"os"
	"path/filepath"
	"strings"
)

func homeDirectory(scope *Context) string {
	if scope != nil && scope.HomeDir != "" {
		return scope.HomeDir
	}
	home, _ := os.UserHomeDir()
	return home
}

// ResolvePath is shared by policy checks and file operations, so both act on
// the same absolute path even when the process runs in another directory.
func ResolvePath(path string, scope *Context) string {
	path = strings.TrimSpace(path)
	if path == "~" {
		path = homeDirectory(scope)
	} else if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		path = filepath.Join(homeDirectory(scope), path[2:])
	}
	if !filepath.IsAbs(path) {
		cwd := ""
		if scope != nil {
			cwd = scope.CWD
		}
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

func (call *CallContext) ResolvePath(path string) string {
	var scope *Context
	if call != nil {
		scope = call.Query
	}
	return ResolvePath(path, scope)
}
