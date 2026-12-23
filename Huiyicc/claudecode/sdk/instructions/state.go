// Package instructions tracks instruction files actually present in one
// conversation. Main sessions and agents have independent lazy-load state.
package instructions

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/config"
	"github.com/Huiyicc/claudecode/sdk/message"
	"github.com/Huiyicc/claudecode/sdk/permission"
)

type State struct {
	opts        config.MemoryOptions
	eager       map[string]bool
	loaded      map[string]bool
	bytesLoaded int
	eagerBytes  int
	filesLoaded int
	eagerFiles  int
}

func New(opts config.MemoryOptions, eager []config.FileInfo) *State {
	s := &State{opts: opts, eager: map[string]bool{}}
	for _, file := range eager {
		for _, key := range config.MemoryPathKeys(file.Path) {
			s.eager[key] = true
		}
		s.eagerBytes += len(file.Content)
		s.eagerFiles++
	}
	s.Begin(nil)
	return s
}

// Fork inherits startup instructions, not the main conversation's lazy dedup
// set: an agent must see the instructions for the files it independently reads.
func (s *State) Fork() *State {
	child := &State{opts: s.opts, eager: s.eager, eagerBytes: s.eagerBytes, eagerFiles: s.eagerFiles}
	child.Begin(nil)
	return child
}

// HasLoaded identifies instruction content already owned by the dedicated
// instruction loader, including includes outside conventional filenames.
func (s *State) HasLoaded(path string) bool { return s.seen(path) }

// Begin reconstructs dedup from the active transcript, including on resume or
// after compaction. It retains no growing list of every file ever accessed.
func (s *State) Begin(messages []message.Message) {
	s.loaded, s.bytesLoaded = maps.Clone(s.eager), s.eagerBytes
	s.filesLoaded = s.eagerFiles
	for _, msg := range messages {
		path, _ := msg.Additional()["instructionFile"].(string)
		if path == "" {
			continue
		}
		if s.seen(path) {
			continue
		}
		s.filesLoaded++
		for _, key := range config.MemoryPathKeys(path) {
			s.loaded[key] = true
		}
		if content, err := msg.UserContent(); err == nil {
			if content.Text != nil {
				s.bytesLoaded += len(*content.Text)
			}
			for _, block := range content.Blocks {
				if block.Text != nil {
					s.bytesLoaded += len(*block.Text)
				}
			}
		}
	}
}

func (s *State) Load(ctx context.Context, paths []string, permissions *permission.ToolContext) ([]config.FileInfo, error) {
	if permissions == nil {
		return nil, nil
	}
	var targets []string
	seen := map[string]bool{}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			path = filepath.Join(s.opts.Cwd, path)
		}
		path = filepath.Clean(path)
		if seen[path] || !permission.PathInAllowedWorkingPath(path, permissions) {
			continue
		}
		seen[path] = true
		targets = append(targets, path)
	}
	if len(targets) == 0 {
		return nil, nil
	}
	if len(targets) > config.MaxMemoryFiles {
		return nil, fmt.Errorf("instruction discovery exceeds 1024 target paths")
	}
	opts := s.opts
	opts.Context, opts.SeenPaths = ctx, s.loaded
	opts.ReadAllowed = func(path string, kind config.MemoryType) bool {
		// Conventional instruction sources include ancestor/global directories.
		// Discovery checks import boundaries; explicit deny/ask rules still apply.
		check := permissions.Snapshot()
		for _, key := range config.MemoryPathKeys(path) {
			dir := filepath.Dir(key)
			check.AdditionalWorkingDirectories[dir] = permission.AdditionalDir{Path: dir}
		}
		return permission.HasPermissionsToUseTool(check, "Read", map[string]any{"file_path": path}, func(map[string]any) permission.Decision { return permission.CheckReadPath(path, "Read", check) }).Behavior == permission.BehaviorAllow
	}
	files, err := config.LoadNestedMemory(opts, targets, func(patterns []string, relative string) bool {
		// npm ignore defaults to case-insensitive matching.
		folded := make([]string, len(patterns))
		for i, pattern := range patterns {
			folded[i] = strings.ToLower(pattern)
		}
		matched, _ := permission.NewGitignoreMatcher(folded).Match(strings.ToLower(relative))
		return matched
	})
	if err != nil {
		return nil, err
	}
	total := s.bytesLoaded
	for _, file := range files {
		total += len(instructionText(file))
	}
	if total > config.MaxMemoryTotalBytes || s.filesLoaded+len(files) > config.MaxMemoryFiles {
		return nil, fmt.Errorf("active instructions exceed 8 MiB or 1024 files; compact the conversation or narrow instruction sources")
	}
	return files, nil
}

func (s *State) Commit(file config.FileInfo) {
	if s.seen(file.Path) {
		return
	}
	for _, key := range config.MemoryPathKeys(file.Path) {
		s.loaded[key] = true
	}
	s.bytesLoaded += len(instructionText(file))
	s.filesLoaded++
}

func (s *State) seen(path string) bool {
	for _, key := range config.MemoryPathKeys(path) {
		if s.loaded[key] {
			return true
		}
	}
	return false
}

func instructionText(file config.FileInfo) string {
	return "<system-reminder>\nContents of " + file.Path + " (" + string(file.Type) + " instructions):\n\n" + file.Content + "\n</system-reminder>"
}

func Message(file config.FileInfo) (*message.Message, error) {
	msg, err := message.CreateUserMessage(instructionText(file), &message.UserMessageOptions{IsMeta: true})
	if err == nil {
		msg.SetAdditional("instructionFile", file.Path)
		msg.SetAdditional("instructionType", string(file.Type))
		if file.Parent != "" {
			msg.SetAdditional("instructionParent", file.Parent)
		}
		if len(file.Globs) > 0 {
			msg.SetAdditional("instructionGlobs", file.Globs)
		}
	}
	return msg, err
}
