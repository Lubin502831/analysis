// Package plan persists a session's plan and its approval state.
package plan

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/Huiyicc/claudecode/sdk/storage"
)

type status struct {
	Active       bool   `json:"active"`
	PreviousMode string `json:"previousMode"`
}

type State struct {
	mu               sync.Mutex
	path, statusPath string
	status           status
}

func Open(directory, sessionID string) (*State, error) {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\: .`) {
		return nil, fmt.Errorf("invalid session ID for plan state")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	resolved, err := storage.ResolveDirectory(directory)
	if err != nil {
		return nil, fmt.Errorf("resolve plan directory %s: %w", directory, err)
	}
	directory, err = filepath.Abs(resolved)
	if err != nil {
		return nil, err
	}
	s := &State{path: filepath.Join(directory, sessionID+".md"), statusPath: filepath.Join(directory, sessionID+".json")}
	data, err := os.ReadFile(s.statusPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &s.status); err != nil {
			return nil, fmt.Errorf("invalid plan state: %w", err)
		}
	}
	return s, nil
}

func (s *State) Path() string { return s.path }
func (s *State) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status.Active
}

func (s *State) save(next status) error {
	data, err := json.Marshal(next)
	if err == nil {
		err = storage.WriteFile(s.statusPath, data, 0600)
	}
	if err == nil {
		s.status = next
	}
	return err
}

func (s *State) Enter(previousMode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Active {
		return nil
	}
	if previousMode == "plan" || previousMode == "" {
		previousMode = "default"
	}
	return s.save(status{Active: true, PreviousMode: previousMode})
}

func (s *State) Exit() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.status.Active {
		return "", fmt.Errorf("not in plan mode")
	}
	mode := s.status.PreviousMode
	if mode == "" || mode == "plan" {
		mode = "default"
	}
	return mode, s.save(status{PreviousMode: mode})
}

// ApplyModes folds a permission-update batch into one durable transition.
// A failed save preserves the previous active/return-mode state.
func (s *State) ApplyModes(initial string, modes []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.status
	current := initial
	for _, mode := range modes {
		if mode == "plan" && !next.Active {
			previous := current
			if previous == "" || previous == "plan" {
				previous = "default"
			}
			next = status{Active: true, PreviousMode: previous}
		} else if mode != "plan" {
			next.Active = false
		}
		current = mode
	}
	if next == s.status {
		return nil
	}
	return s.save(next)
}

// AllowsWrite permits only the dedicated regular plan file. Resolving the
// parent as well prevents a replaced directory from redirecting the write.
func (s *State) AllowsWrite(path, cwd string) bool {
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path = filepath.Clean(path)
	equal := func(a, b string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	parent, err := storage.ResolveDirectory(filepath.Dir(path))
	if err != nil || !equal(parent, filepath.Dir(s.path)) {
		return false
	}
	if !equal(filepath.Join(parent, filepath.Base(path)), s.path) {
		return false
	}
	info, err := os.Lstat(path)
	return os.IsNotExist(err) || (err == nil && info.Mode().IsRegular())
}

func (s *State) Read() (string, error) {
	if !s.AllowsWrite(s.path, "") {
		return "", fmt.Errorf("plan file must be a regular file at %s", s.path)
	}
	f, err := os.Open(s.path)
	if err != nil {
		return "", fmt.Errorf("write your plan to %s before requesting approval: %w", s.path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return "", err
	}
	if len(data) > 1<<20 {
		return "", fmt.Errorf("plan exceeds 1 MiB")
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("plan file is empty")
	}
	return string(data), nil
}
