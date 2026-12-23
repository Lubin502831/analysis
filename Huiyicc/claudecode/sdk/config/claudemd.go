package config

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Huiyicc/claudecode/sdk/frontmatter"
	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
	"github.com/Huiyicc/claudecode/sdk/storage"
	"github.com/gobwas/glob"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// MaxMemoryCharacterCount is the recommended instruction size, not a hard cap.
const MaxMemoryCharacterCount = 40000

const (
	MaxMemoryFileBytes  = 1 << 20
	MaxMemoryTotalBytes = 8 << 20
	MaxMemoryFiles      = 1024
	maxMemoryEntries    = 8192
)

// MemoryType classifies a memory file by loading scope.
type MemoryType string

const (
	MemoryManaged MemoryType = "Managed"
	MemoryUser    MemoryType = "User"
	MemoryProject MemoryType = "Project"
	MemoryLocal   MemoryType = "Local"
)

// FileInfo is one loaded memory file.
type FileInfo struct {
	Path                   string
	Type                   MemoryType
	Content                string
	Parent                 string
	Globs                  []string
	ContentDiffersFromDisk bool
	RawContent             string
	Timestamp              int64
	TriggerPath            string
}

// MemoryOptions controls memory file discovery for one session.
type MemoryOptions struct {
	Environment          *runtimeenv.Environment
	Cwd                  string
	Settings             *Settings
	IncludeExternal      bool
	AdditionalDirs       []string
	DisableUserSource    bool
	DisableProjectSource bool
	DisableLocalSource   bool
	ConfigDir            string
	Home                 string
	ManagedDir           string
	Context              context.Context
	// ReadAllowed is used by lazy loading to respect current file permissions.
	ReadAllowed func(path string, kind MemoryType) bool
	SeenPaths   map[string]bool
}

// textFileExtensions lists extensions allowed for @include directives,
// preventing binary files from being loaded (src/utils/claudemd.ts).
var textFileExtensions = map[string]bool{
	".md": true, ".txt": true, ".text": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".xml": true, ".csv": true,
	".html": true, ".htm": true, ".css": true, ".scss": true, ".sass": true, ".less": true,
	".js": true, ".ts": true, ".tsx": true, ".jsx": true, ".mjs": true, ".cjs": true, ".mts": true, ".cts": true,
	".py": true, ".pyi": true, ".pyw": true,
	".rb": true, ".erb": true, ".rake": true,
	".go":   true,
	".rs":   true,
	".java": true, ".kt": true, ".kts": true, ".scala": true,
	".c": true, ".cpp": true, ".cc": true, ".cxx": true, ".h": true, ".hpp": true, ".hxx": true,
	".cs":    true,
	".swift": true,
	".sh":    true, ".bash": true, ".zsh": true, ".fish": true, ".ps1": true, ".bat": true, ".cmd": true,
	".env": true, ".ini": true, ".cfg": true, ".conf": true, ".config": true, ".properties": true,
	".sql": true, ".graphql": true, ".gql": true,
	".proto": true,
	".vue":   true, ".svelte": true, ".astro": true,
	".ejs": true, ".hbs": true, ".pug": true, ".jade": true,
	".php": true, ".pl": true, ".pm": true, ".lua": true, ".r": true, ".R": true,
	".dart": true, ".ex": true, ".exs": true, ".erl": true, ".hrl": true,
	".clj": true, ".cljs": true, ".cljc": true, ".edn": true,
	".hs": true, ".lhs": true, ".elm": true, ".ml": true, ".mli": true,
	".f": true, ".f90": true, ".f95": true, ".for": true,
	".cmake": true, ".make": true, ".makefile": true, ".gradle": true, ".sbt": true,
	".rst": true, ".adoc": true, ".asciidoc": true, ".org": true, ".tex": true, ".latex": true,
	".lock": true,
	".log":  true, ".diff": true, ".patch": true,
}

const maxIncludeDepth = 5

var includeRegex = regexp.MustCompile(`(?:^|\s)@((?:[^\s\\]|\\ )+)`)
var invalidPathStart = regexp.MustCompile(`^[#%^&*()]+`)
var plainPathStart = regexp.MustCompile(`^[a-zA-Z0-9._-]`)

type memoryLoader struct {
	opts                              *MemoryOptions
	processedPaths                    map[string]bool
	compiled                          []*glob.Pattern
	err                               error
	bytesRead, filesRead, entriesRead int
	fileCache                         map[string]parsedMemory
	dirCache                          map[string][]os.DirEntry
}

type parsedMemory struct {
	info     FileInfo
	includes []string
}

// MemoryFiles loads all memory files in the documented order: managed,
// user, then each directory from the filesystem root down to cwd.
func MemoryFiles(opts MemoryOptions) []FileInfo {
	files, _ := LoadMemoryFiles(opts)
	return files
}

// LoadMemoryFiles is the production entrypoint: existing but unreadable or
// oversized instructions are reported instead of silently discarded.
func LoadMemoryFiles(opts MemoryOptions) ([]FileInfo, error) {
	loader := &memoryLoader{
		opts:           &opts,
		processedPaths: map[string]bool{},
	}
	loader.compileExcludes()

	var files []FileInfo

	managedDir := opts.ManagedDir
	if managedDir == "" {
		managedDir = ManagedDir()
	}
	files = append(files, loader.processFile(filepath.Join(managedDir, "CLAUDE.md"), MemoryManaged, opts.IncludeExternal, 0, "")...)
	files = append(files, loader.processRules(filepath.Join(managedDir, ".claude", "rules"), MemoryManaged, opts.IncludeExternal, map[string]bool{})...)

	if !opts.DisableUserSource {
		configDir := opts.ConfigDir
		if configDir == "" {
			configDir = ConfigDir()
		}
		files = append(files, loader.processFile(filepath.Join(configDir, "CLAUDE.md"), MemoryUser, true, 0, "")...)
		files = append(files, loader.processRules(filepath.Join(configDir, "rules"), MemoryUser, true, map[string]bool{})...)
	}

	for _, dir := range dirChainFromRoot(opts.Cwd) {
		if !opts.DisableProjectSource {
			files = append(files, loader.processFile(filepath.Join(dir, "CLAUDE.md"), MemoryProject, opts.IncludeExternal, 0, "")...)
			files = append(files, loader.processFile(filepath.Join(dir, ".claude", "CLAUDE.md"), MemoryProject, opts.IncludeExternal, 0, "")...)
			files = append(files, loader.processRules(filepath.Join(dir, ".claude", "rules"), MemoryProject, opts.IncludeExternal, map[string]bool{})...)
		}
		if !opts.DisableLocalSource {
			files = append(files, loader.processFile(filepath.Join(dir, "CLAUDE.local.md"), MemoryLocal, opts.IncludeExternal, 0, "")...)
		}
	}

	if !opts.DisableProjectSource && IsEnvTruthy(opts.Environment.Get("CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD")) {
		for _, dir := range opts.AdditionalDirs {
			files = append(files, loader.processFile(filepath.Join(dir, "CLAUDE.md"), MemoryProject, opts.IncludeExternal, 0, "")...)
			files = append(files, loader.processFile(filepath.Join(dir, ".claude", "CLAUDE.md"), MemoryProject, opts.IncludeExternal, 0, "")...)
			files = append(files, loader.processRules(filepath.Join(dir, ".claude", "rules"), MemoryProject, opts.IncludeExternal, map[string]bool{})...)
		}
	}

	return files, loader.err
}

// LargeFiles returns the memory files exceeding the injection character
// limit.
func LargeFiles(files []FileInfo) []FileInfo {
	var out []FileInfo
	for _, file := range files {
		if len(file.Content) > MaxMemoryCharacterCount {
			out = append(out, file)
		}
	}
	return out
}

// dirChainFromRoot lists cwd's ancestor chain ordered from the topmost
// ancestor down to cwd. The filesystem root itself is excluded, matching the
// original's upward walk.
func dirChainFromRoot(cwd string) []string {
	cleaned := filepath.Clean(cwd)
	volume := filepath.VolumeName(cleaned)
	root := volume + string(filepath.Separator)

	var dirs []string
	current := cleaned
	for current != root && len(current) > len(root) {
		dirs = append(dirs, current)
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	for i, j := 0, len(dirs)-1; i < j; i, j = i+1, j-1 {
		dirs[i], dirs[j] = dirs[j], dirs[i]
	}
	return dirs
}

func normalizePathForComparison(path string) string {
	normalized := filepath.Clean(path)
	if os.PathSeparator == '\\' {
		normalized = strings.ToLower(normalized)
	}
	return normalized
}

func (l *memoryLoader) compileExcludes() {
	if l.opts.Settings == nil || len(l.opts.Settings.ClaudeMdExcludes) == 0 {
		return
	}
	for _, pattern := range l.opts.Settings.ClaudeMdExcludes {
		normalized := strings.ReplaceAll(pattern, "\\", "/")
		compiled, err := glob.Compile(normalized, '/')
		if err != nil {
			l.err = fmt.Errorf("invalid claudeMdExcludes pattern %q: %w", pattern, err)
			continue
		}
		l.compiled = append(l.compiled, compiled)
	}
}

func (l *memoryLoader) isExcluded(path string, memType MemoryType) bool {
	if memType != MemoryUser && memType != MemoryProject && memType != MemoryLocal {
		return false
	}
	if len(l.compiled) == 0 {
		return false
	}
	normalized := strings.ReplaceAll(path, "\\", "/")
	for _, compiled := range l.compiled {
		if compiled.Match(normalized) {
			return true
		}
	}
	return false
}

// processFile loads one memory file and its @include tree, parents before
// children.
func (l *memoryLoader) processFile(path string, memType MemoryType, includeExternal bool, depth int, parent string) []FileInfo {
	return l.processFileFiltered(path, memType, includeExternal, depth, parent, nil)
}

func (l *memoryLoader) processFileFiltered(path string, memType MemoryType, includeExternal bool, depth int, parent string, filter func(FileInfo) bool) []FileInfo {
	if !l.ready() {
		return nil
	}
	normalized := normalizePathForComparison(path)
	if l.processedPaths[normalized] || l.opts.SeenPaths[normalized] || depth >= maxIncludeDepth {
		return nil
	}
	if l.isExcluded(path, memType) {
		return nil
	}
	resolved := path
	if real, err := storage.CanonicalPath(path); err == nil {
		resolved = real
	}
	realKey := normalizePathForComparison(resolved)
	if l.processedPaths[realKey] || l.opts.SeenPaths[realKey] || l.isExcluded(resolved, memType) {
		return nil
	}
	if l.opts.ReadAllowed != nil && !l.opts.ReadAllowed(path, memType) {
		return nil
	}
	info, includes := l.readMemoryFile(path, resolved, memType)
	if info == nil || strings.TrimSpace(info.Content) == "" {
		return nil
	}
	if filter != nil && !filter(*info) {
		return nil
	}
	l.processedPaths[normalized], l.processedPaths[realKey] = true, true
	if parent != "" {
		info.Parent = parent
	}

	files := []FileInfo{*info}
	for _, includePath := range includes {
		if !includeExternal && !memoryPathWithin(l.opts.Cwd, includePath) {
			continue
		}
		files = append(files, l.processFile(includePath, memType, includeExternal, depth+1, path)...)
	}
	return files
}

// readMemoryFile reads and preprocesses one file. Discovery caches are bounded
// by the same file/byte/entry budgets and discarded at the end of each batch.
func (l *memoryLoader) readMemoryFile(path, includeBase string, memType MemoryType) (*FileInfo, []string) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != "" && !textFileExtensions[ext] {
		return nil, nil
	}
	key := normalizePathForComparison(includeBase)
	if cached, ok := l.fileCache[key]; ok {
		info := cached.info
		info.Path, info.Type = path, memType
		return &info, cached.includes
	}
	stat, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		l.err = fmt.Errorf("reading instructions %q: %w", path, err)
		return nil, nil
	}
	if !stat.Mode().IsRegular() {
		l.err = fmt.Errorf("instructions %q are not a regular file", path)
		return nil, nil
	}
	if stat.Size() > MaxMemoryFileBytes || l.filesRead >= MaxMemoryFiles {
		l.err = fmt.Errorf("instruction resource limit reached at %q (1 MiB per file, 1024 files)", path)
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		l.err = err
		return nil, nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxMemoryFileBytes+1))
	if err != nil {
		l.err = fmt.Errorf("reading instructions %q: %w", path, err)
		return nil, nil
	}
	l.filesRead++
	l.bytesRead += len(raw)
	if len(raw) > MaxMemoryFileBytes || l.bytesRead > MaxMemoryTotalBytes {
		l.err = fmt.Errorf("instruction resource limit reached at %q (1 MiB per file, 8 MiB per discovery)", path)
		return nil, nil
	}
	if !utf8.Valid(raw) || strings.IndexByte(string(raw), 0) >= 0 {
		l.err = fmt.Errorf("instructions %q must be UTF-8 text", path)
		return nil, nil
	}
	rawContent := string(raw)

	parsed := frontmatter.Parse(rawContent)
	if parsed.Err != nil {
		l.err = fmt.Errorf("invalid instruction frontmatter in %q: %w", path, parsed.Err)
		return nil, nil
	}
	content := parsed.Content
	patterns, err := frontmatter.SplitPathsLimited(parsed.Frontmatter["paths"], 1024)
	if err != nil {
		l.err = fmt.Errorf("instruction paths in %q: %w", path, err)
		return nil, nil
	}
	globs := normalizeMemoryPatterns(patterns)

	stripped, _ := stripBlockHTMLComments(content)
	includes := extractIncludePaths(stripped, includeBase, l.opts.Home)

	info := &FileInfo{
		Path:      path,
		Type:      memType,
		Globs:     globs,
		Content:   stripped,
		Timestamp: stat.ModTime().UnixMilli(),
	}
	if stripped != rawContent {
		info.ContentDiffersFromDisk = true
		info.RawContent = rawContent
	}
	if l.fileCache == nil {
		l.fileCache = map[string]parsedMemory{}
	}
	l.fileCache[key] = parsedMemory{info: *info, includes: includes}
	return info, includes
}

// processRules walks a rules directory recursively and returns every .md
// rule without path conditions (conditional rules load on demand).
func (l *memoryLoader) processRules(rulesDir string, memType MemoryType, includeExternal bool, visitedDirs map[string]bool) []FileInfo {
	return l.walkRules(rulesDir, memType, includeExternal, visitedDirs, func(file FileInfo) bool { return len(file.Globs) == 0 }, 0)
}

func (l *memoryLoader) walkRules(rulesDir string, memType MemoryType, includeExternal bool, visitedDirs map[string]bool, filter func(FileInfo) bool, depth int, ancestors ...[]os.FileInfo) []FileInfo {
	if !l.ready() {
		return nil
	}
	stat, err := os.Stat(rulesDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		l.err = fmt.Errorf("reading instruction directory %q: %w", rulesDir, err)
		return nil
	}
	if !stat.IsDir() {
		l.err = fmt.Errorf("instruction rules path %q is not a directory", rulesDir)
		return nil
	}
	var parents []os.FileInfo
	if len(ancestors) > 0 {
		parents = ancestors[0]
	}
	for _, parent := range parents {
		if os.SameFile(parent, stat) {
			return nil
		}
	}
	parents = append(append([]os.FileInfo{}, parents...), stat)
	resolved, err := storage.ResolvePath(rulesDir)
	if err != nil {
		resolved = rulesDir
	}
	key := normalizePathForComparison(resolved)
	if visitedDirs[key] {
		return nil
	}
	if depth > 64 {
		l.err = fmt.Errorf("instruction directory depth exceeds 64 at %q", rulesDir)
		return nil
	}
	entries, cached := l.dirCache[key]
	if !cached {
		dir, err := os.Open(rulesDir)
		if err != nil {
			l.err = err
			return nil
		}
		entries, err = dir.ReadDir(maxMemoryEntries - l.entriesRead + 1)
		dir.Close()
		if err != nil && err != io.EOF {
			l.err = err
			return nil
		}
		l.entriesRead += len(entries)
		if l.entriesRead > maxMemoryEntries {
			l.err = fmt.Errorf("instruction directory scan exceeds %d entries", maxMemoryEntries)
			return nil
		}
		if l.dirCache == nil {
			l.dirCache = map[string][]os.DirEntry{}
		}
		l.dirCache[key] = entries
	}
	visitedDirs[key] = true

	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	var files []FileInfo
	for _, name := range names {
		if !l.ready() {
			break
		}
		entryPath := filepath.Join(rulesDir, name)
		info, err := os.Stat(entryPath)
		if err != nil {
			if !os.IsNotExist(err) {
				l.err = fmt.Errorf("reading instruction entry %q: %w", entryPath, err)
			}
			continue
		}
		if info.IsDir() {
			files = append(files, l.walkRules(entryPath, memType, includeExternal, visitedDirs, filter, depth+1, parents)...)
			continue
		}
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		files = append(files, l.processFileFiltered(entryPath, memType, includeExternal, 0, "", filter)...)
	}
	return files
}

func (l *memoryLoader) ready() bool {
	if l.err == nil && l.opts.Context != nil {
		l.err = l.opts.Context.Err()
	}
	return l.err == nil
}

// Compare both lexical and physical forms, preventing an @include symlink
// from silently widening the project's external-include policy.
func memoryPathWithin(root, path string) bool {
	realRoot, err := storage.CanonicalPath(root)
	if err != nil {
		return false
	}
	if !pathWithin(root, path) && !pathWithin(realRoot, path) {
		return false
	}
	realPath, err := storage.CanonicalPath(path)
	if err != nil {
		return false
	}
	return pathWithin(realRoot, realPath)
}

// pathWithin reports whether path is inside the working directory.
func pathWithin(workingPath, path string) bool {
	rel, err := filepath.Rel(workingPath, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

var commentSpan = regexp.MustCompile(`<!--[\s\S]*?-->`)

// stripBlockHTMLComments removes whole-line HTML comment blocks, keeping any
// residue that follows the closing delimiter; unclosed comments are kept.
func stripBlockHTMLComments(content string) (string, bool) {
	if !strings.Contains(content, "<!--") {
		return content, false
	}
	source := []byte(content)
	doc := goldmark.DefaultParser().Parse(text.NewReader(source))
	var out strings.Builder
	previous := 0
	// Like marked's top-level token walk, preserve comments in code, inline
	// paragraphs and nested containers. Slice original bytes to retain CRLF.
	for node := doc.FirstChild(); node != nil; node = node.NextSibling() {
		block, ok := node.(*ast.HTMLBlock)
		if !ok || block.HTMLBlockType != ast.HTMLBlockType2 || block.Lines().Len() == 0 {
			continue
		}
		start := block.Lines().At(0).Start
		end := block.Lines().At(block.Lines().Len() - 1).Stop
		if block.HasClosure() {
			end = block.ClosureLine.Stop
		}
		// Include indentation in the HTML token so a removed block leaves no
		// whitespace-only line, while preserving the residue of mixed lines.
		start = strings.LastIndex(content[:start], "\n") + 1
		raw := content[start:end]
		if !strings.Contains(raw, "-->") {
			continue
		}
		out.WriteString(content[previous:start])
		if residue := commentSpan.ReplaceAllString(raw, ""); strings.TrimSpace(residue) != "" {
			out.WriteString(residue)
		}
		previous = end
	}
	if previous == 0 {
		return content, false
	}
	out.WriteString(content[previous:])
	return out.String(), true
}

// extractIncludePaths resolves @path references outside fenced code blocks
// and inline code spans, relative to basePath's directory. Paths keep their
// first-appearance order.
func extractIncludePaths(content string, basePath string, homes ...string) []string {
	seen := map[string]bool{}
	var out []string
	baseDir := filepath.Dir(basePath)
	linePaths := func(line string) {
		for _, path := range matchIncludePaths(line, baseDir, homes...) {
			if !seen[path] {
				seen[path] = true
				out = append(out, path)
			}
		}
	}

	source := []byte(content)
	doc := goldmark.DefaultParser().Parse(text.NewReader(source))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := node.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock, *ast.CodeSpan:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			linePaths(string(node.Segment.Value(source)))
		case *ast.HTMLBlock:
			raw := string(node.Text(source))
			if strings.HasPrefix(strings.TrimSpace(raw), "<!--") && strings.Contains(raw, "-->") {
				linePaths(commentSpan.ReplaceAllString(raw, ""))
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return out
}

// matchIncludePaths returns the resolved include paths referenced by one
// line of text.
func matchIncludePaths(line string, baseDir string, homes ...string) []string {
	var paths []string
	for _, m := range includeRegex.FindAllStringSubmatch(line, -1) {
		path := m[1]
		if path == "" {
			continue
		}
		if hash := strings.Index(path, "#"); hash != -1 {
			path = path[:hash]
		}
		if path == "" {
			continue
		}
		path = strings.ReplaceAll(path, `\ `, " ")

		isValid := strings.HasPrefix(path, "./") ||
			strings.HasPrefix(path, "~/") ||
			(strings.HasPrefix(path, "/") && path != "/") ||
			(!strings.HasPrefix(path, "@") &&
				!invalidPathStart.MatchString(path) &&
				plainPathStart.MatchString(path))
		if !isValid {
			continue
		}
		resolved := expandPath(path, baseDir, homes...)
		if resolved != "" {
			paths = append(paths, resolved)
		}
	}
	return paths
}

// expandPath resolves ~, ~/, /c/..., /..., ./, relative, and absolute
// include paths against baseDir. Rooted POSIX paths stay drive-relative on
// Windows, matching Node's path semantics.
func expandPath(path string, baseDir string, homes ...string) string {
	home := ""
	if len(homes) > 0 {
		home = homes[0]
	}
	if home == "" {
		home = HomeDir()
	}
	switch {
	case path == "~":
		return home
	case strings.HasPrefix(path, "~/"):
		return filepath.Join(home, path[2:])
	case strings.HasPrefix(path, "/"):
		if windowsDrivePath.MatchString(path) {
			drive := string(path[1]) + ":"
			return filepath.Join(drive, filepath.FromSlash(path[3:]))
		}
		return filepath.Clean(path)
	case filepath.IsAbs(path):
		return filepath.Clean(path)
	default:
		return filepath.Clean(filepath.Join(baseDir, path))
	}
}

var windowsDrivePath = regexp.MustCompile(`^/[a-zA-Z]/`)
