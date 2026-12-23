package runtimeenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// LookPath resolves an executable using the session's PATH and PATHEXT.
// Relative paths require an explicit working directory; they never consult
// the process CWD. A nil environment preserves exec.LookPath compatibility.
func (e *Environment) LookPath(name, cwd string) (string, error) {
	if e == nil {
		return exec.LookPath(name)
	}
	probe := func(path string) string {
		candidates := []string{path}
		if runtime.GOOS == "windows" && filepath.Ext(path) == "" {
			extensions := e.Get("PATHEXT")
			if extensions == "" {
				extensions = ".COM;.EXE;.BAT;.CMD"
			}
			candidates = nil
			for _, extension := range strings.Split(extensions, ";") {
				if strings.HasPrefix(extension, ".") && !strings.ContainsAny(extension, `/\\`) {
					candidates = append(candidates, path+extension)
				}
			}
		}
		for _, candidate := range candidates {
			info, err := os.Stat(candidate)
			if err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0111 != 0) {
				return candidate
			}
		}
		return ""
	}
	resolve := func(path string) (string, error) {
		if !filepath.IsAbs(path) {
			if !filepath.IsAbs(cwd) {
				return "", &exec.Error{Name: name, Err: exec.ErrDot}
			}
			path = filepath.Join(cwd, path)
		}
		if found := probe(filepath.Clean(path)); found != "" {
			return found, nil
		}
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	if filepath.IsAbs(name) || strings.ContainsAny(name, `/\\`) {
		return resolve(name)
	}
	for _, directory := range filepath.SplitList(e.Get("PATH")) {
		if directory == "" {
			directory = "."
		}
		if found, err := resolve(filepath.Join(directory, name)); err == nil {
			return found, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}
