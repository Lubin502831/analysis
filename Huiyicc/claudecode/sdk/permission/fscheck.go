package permission

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/config"
	"github.com/Huiyicc/claudecode/sdk/storage"
)

// Dangerous files protected from auto-editing (DANGEROUS_FILES).
var dangerousFiles = map[string]bool{
	".gitconfig": true, ".gitmodules": true, ".bashrc": true,
	".bash_profile": true, ".zshrc": true, ".zprofile": true,
	".profile": true, ".ripgreprc": true, ".mcp.json": true,
	".claude.json": true,
}

// Dangerous directories protected from auto-editing (DANGEROUS_DIRECTORIES).
var dangerousDirectories = []string{".git", ".vscode", ".idea", ".claude"}

// NormalizeCaseForComparison lowercases a path for case-insensitive
// comparison (normalizeCaseForComparison).
func NormalizeCaseForComparison(p string) string {
	return strings.ToLower(p)
}

// ExpandPath expands a leading ~ to the home directory (expandPath).
func ExpandPath(p string, roots ...PathRoots) string {
	if p == "~" {
		return pathRoots(roots...).HomeDir
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		return filepath.Join(pathRoots(roots...).HomeDir, p[2:])
	}
	return p
}

// pathsForPermissionCheck returns the original path plus its
// symlink-resolved form when it differs (getPathsForPermissionCheck).
func pathsForPermissionCheck(p string) []string {
	expanded := ExpandPath(p)
	if !filepath.IsAbs(expanded) {
		if abs, err := filepath.Abs(expanded); err == nil {
			expanded = abs
		}
	}
	paths := []string{expanded}
	if resolved, err := storage.CanonicalPath(expanded); err == nil && resolved != expanded {
		paths = append(paths, resolved)
	}
	return paths
}

var dosDeviceSuffixRe = regexp.MustCompile(`(?i)\.(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$`)
var tripleDotRe = regexp.MustCompile(`(^|/|\\)\.{3,}(/|\\|$)`)
var trailingDotSpaceRe = regexp.MustCompile(`[.\s]+$`)
var tildeDigitRe = regexp.MustCompile(`~\d`)

// hasSuspiciousWindowsPathPattern detects Windows canonicalization bypass
// patterns (hasSuspiciousWindowsPathPattern). The ADS colon and UNC checks
// are Windows-interpreted syntax and only apply there; 8.3 names, long
// path prefixes, trailing dots, device names, and triple dots apply on all
// platforms (NTFS can mount anywhere).
func hasSuspiciousWindowsPathPattern(p string) bool {
	if runtime.GOOS == "windows" {
		if len(p) > 2 {
			if idx := strings.Index(p[2:], ":"); idx != -1 {
				return true
			}
		}
		if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
			return true
		}
	}
	if tildeDigitRe.MatchString(p) {
		return true
	}
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) ||
		strings.HasPrefix(p, `//?/`) || strings.HasPrefix(p, `//./`) {
		return true
	}
	if trailingDotSpaceRe.MatchString(p) {
		return true
	}
	if dosDeviceSuffixRe.MatchString(p) {
		return true
	}
	if tripleDotRe.MatchString(p) {
		return true
	}
	return false
}

// isClaudeSettingsPath matches .claude/settings.json and settings.local.json
// files anywhere, plus this session's settings file paths
// (isClaudeSettingsPath).
func isClaudeSettingsPath(p string, cwd string, roots ...PathRoots) bool {
	expanded := ExpandPath(p, roots...)
	normalized := NormalizeCaseForComparison(expanded)
	sep := string(os.PathSeparator)
	if strings.HasSuffix(normalized, sep+".claude"+sep+"settings.json") ||
		strings.HasSuffix(normalized, sep+".claude"+sep+"settings.local.json") {
		return true
	}
	settingsPaths := []string{
		filepath.Join(pathRoots(roots...).ConfigDir, "settings.json"),
		config.ProjectSettingsPath(cwd),
		config.LocalSettingsPath(cwd),
		filepath.Join(pathRoots(roots...).ManagedDir, "managed-settings.json"),
	}
	for _, settingsPath := range settingsPaths {
		if settingsPath != "" && NormalizeCaseForComparison(settingsPath) == normalized {
			return true
		}
	}
	return false
}

// isClaudeConfigFilePath matches settings files and the .claude/commands,
// .claude/agents, .claude/skills directories of the project
// (isClaudeConfigFilePath).
func isClaudeConfigFilePath(p string, cwd string, roots ...PathRoots) bool {
	if isClaudeSettingsPath(p, cwd, roots...) {
		return true
	}
	for _, sub := range []string{"commands", "agents", "skills"} {
		dir := filepath.Join(cwd, ".claude", sub)
		if PathInWorkingPath(p, dir) {
			return true
		}
	}
	return false
}

// isDangerousFilePathToAutoEdit matches dangerous directories and files
// (isDangerousFilePathToAutoEdit).
func isDangerousFilePathToAutoEdit(p string) bool {
	absolutePath := ExpandPath(p)
	segments := strings.Split(absolutePath, string(os.PathSeparator))
	if strings.HasPrefix(absolutePath, `\\`) || strings.HasPrefix(absolutePath, `//`) {
		return true
	}
	for i, segment := range segments {
		normalized := NormalizeCaseForComparison(segment)
		for _, dir := range dangerousDirectories {
			if normalized != dir {
				continue
			}
			if dir == ".claude" && i+1 < len(segments) &&
				NormalizeCaseForComparison(segments[i+1]) == "worktrees" {
				break
			}
			return true
		}
	}
	if len(segments) > 0 {
		fileName := NormalizeCaseForComparison(segments[len(segments)-1])
		if dangerousFiles[fileName] {
			return true
		}
	}
	return false
}

// PathSafety is the outcome of CheckPathSafetyForAutoEdit.
type PathSafety struct {
	Safe    bool
	Message string
}

// CheckPathSafetyForAutoEdit runs the bypass-immune path safety checks on
// the original and symlink-resolved forms (checkPathSafetyForAutoEdit).
func CheckPathSafetyForAutoEdit(p string, cwd string, roots ...PathRoots) PathSafety {
	p = ExpandPath(p, roots...)
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	paths := pathsForPermissionCheck(p)
	for _, pathToCheck := range paths {
		if hasSuspiciousWindowsPathPattern(pathToCheck) {
			return PathSafety{Safe: false, Message: "Claude requested permissions to write to " + p + ", which contains a suspicious Windows path pattern that requires manual approval."}
		}
	}
	for _, pathToCheck := range paths {
		if isClaudeConfigFilePath(pathToCheck, cwd, roots...) {
			return PathSafety{Safe: false, Message: "Claude requested permissions to write to " + p + ", but you haven't granted it yet."}
		}
	}
	for _, pathToCheck := range paths {
		if isDangerousFilePathToAutoEdit(pathToCheck) {
			return PathSafety{Safe: false, Message: "Claude requested permissions to edit " + p + " which is a sensitive file."}
		}
	}
	return PathSafety{Safe: true}
}

// PathInWorkingPath reports whether path is inside workingPath
// (pathInWorkingPath). Comparison is case-insensitive with traversal
// rejection.
func PathInWorkingPath(p string, workingPath string) bool {
	absolutePath := ExpandPath(p)
	absoluteWorkingPath := ExpandPath(workingPath)
	if !filepath.IsAbs(absolutePath) {
		if abs, err := filepath.Abs(absolutePath); err == nil {
			absolutePath = abs
		}
	}
	if !filepath.IsAbs(absoluteWorkingPath) {
		if abs, err := filepath.Abs(absoluteWorkingPath); err == nil {
			absoluteWorkingPath = abs
		}
	}
	normalizedPath := NormalizeCaseForComparison(normalizeSlashPath(absolutePath))
	normalizedWorking := NormalizeCaseForComparison(normalizeSlashPath(absoluteWorkingPath))
	rel := relativePosix(normalizedWorking, normalizedPath)
	if rel == "" {
		return true
	}
	if strings.HasPrefix(rel, "../") || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, "/")
}

func relativePosix(from, to string) string {
	if from == "" {
		return to
	}
	fromParts := strings.Split(strings.Trim(from, "/"), "/")
	toParts := strings.Split(strings.Trim(to, "/"), "/")
	i := 0
	for i < len(fromParts) && i < len(toParts) && fromParts[i] == toParts[i] {
		i++
	}
	var ups int
	for j := i; j < len(fromParts); j++ {
		if fromParts[j] != "" {
			ups++
		}
	}
	var relParts []string
	for j := 0; j < ups; j++ {
		relParts = append(relParts, "..")
	}
	relParts = append(relParts, toParts[i:]...)
	return strings.Join(relParts, "/")
}

// PathInAllowedWorkingPath reports whether every resolved form of the path
// is inside at least one working directory (pathInAllowedWorkingPath).
func PathInAllowedWorkingPath(p string, c *ToolContext) bool {
	p = c.ResolvePath(p)
	if _, err := storage.CanonicalPath(ExpandPath(p)); err != nil {
		return false
	}
	paths := pathsForPermissionCheck(p)
	workingPaths := map[string][]string{}
	for _, dir := range c.WorkingDirectories() {
		workingPaths[dir] = pathsForPermissionCheck(c.ResolvePath(dir))
	}
	for _, pathToCheck := range paths {
		inside := false
		for _, candidates := range workingPaths {
			for _, workingPath := range candidates {
				if PathInWorkingPath(pathToCheck, workingPath) {
					inside = true
					break
				}
			}
			if inside {
				break
			}
		}
		if !inside {
			return false
		}
	}
	return true
}

// rootPathForSource maps a rule source to the root its absolute patterns
// resolve against (rootPathForSource).
func rootPathForSource(source string, cwd string, roots ...PathRoots) string {
	switch source {
	case SourceCLIArg, SourceCommand, SourceSession:
		return ExpandPath(cwd)
	case SourceUser:
		return pathRoots(roots...).ConfigDir
	case SourceProject:
		return filepath.Dir(config.ProjectSettingsPath(cwd))
	case SourceLocal:
		return filepath.Dir(config.LocalSettingsPath(cwd))
	case SourceFlag, SourcePolicy:
		return pathRoots(roots...).ManagedDir
	}
	return ExpandPath(cwd)
}

// patternWithRoot resolves a rule pattern's anchor (patternWithRoot):
// "//x" → root "/", "~/x" → home root, "/x" → settings root, bare → no root.
func patternWithRoot(pattern, source, cwd string, roots ...PathRoots) (relativePattern string, root string, hasRoot bool) {
	switch {
	case strings.HasPrefix(pattern, "//"):
		trimmed := pattern[1:]
		if windowsDrivePatternRe.MatchString(trimmed) {
			drive := strings.ToUpper(trimmed[1:2])
			rest := strings.TrimPrefix(trimmed[2:], "/")
			return rest, drive + `:\`, true
		}
		return trimmed, "/", true
	case strings.HasPrefix(pattern, "~/"):
		return pattern[1:], pathRoots(roots...).HomeDir, true
	case strings.HasPrefix(pattern, "/"):
		return pattern, rootPathForSource(source, cwd, roots...), true
	default:
		return strings.TrimPrefix(pattern, "./"), "", false
	}
}

var windowsDrivePatternRe = regexp.MustCompile(`(?i)^/[a-z]/`)

// MatchingRuleForInput matches a path against Read/Edit rule patterns
// anchored per source (matchingRuleForInput). toolName is "Read" or "Edit".
func MatchingRuleForInput(p string, c *ToolContext, toolName string, behavior string) *Rule {
	absolute := c.ResolvePath(p)
	absolute = normalizeSlashPath(absolute)

	byContent := c.RulesByContent(toolName, behavior)
	// Group relative patterns by root.
	type rootGroup struct {
		root     string
		patterns []string
		original map[string]Rule
	}
	var groups []*rootGroup
	getGroup := func(root string) *rootGroup {
		for _, g := range groups {
			if g.root == root {
				return g
			}
		}
		g := &rootGroup{root: root, original: map[string]Rule{}}
		groups = append(groups, g)
		return g
	}
	for _, entry := range byContent {
		content, rule := entry.Content, entry.Rule
		relativePattern, root, hasRoot := patternWithRoot(content, rule.Source, c.OriginalCwd, c.PathRoots())
		if !hasRoot {
			root = c.OriginalCwd
		}
		g := getGroup(root)
		// The ignore library treats "path" as matching the path itself and
		// everything inside it; drop a "/**" suffix.
		adjusted := relativePattern
		if strings.HasSuffix(adjusted, "/**") {
			adjusted = adjusted[:len(adjusted)-3]
		}
		g.patterns = append(g.patterns, adjusted)
		g.original[adjusted] = rule
		g.original[relativePattern] = rule
	}

	for _, g := range groups {
		for _, root := range pathsForPermissionCheck(g.root) {
			rel := relativePosix(normalizeSlashPath(root), absolute)
			if strings.HasPrefix(rel, "../") || rel == ".." || rel == "" {
				continue
			}
			matcher := NewGitignoreMatcher(g.patterns)
			ignored, winner := matcher.Match(rel)
			if ignored && winner >= 0 && winner < len(g.patterns) {
				if rule, ok := g.original[g.patterns[winner]]; ok {
					return &rule
				}
			}
		}
	}
	return nil
}

// CheckReadPath is the Read/Glob/Grep permission ladder
// (checkReadPermissionForTool). toolName drives the default message.
func CheckReadPath(p string, toolName string, c *ToolContext) Decision {
	p = c.ResolvePath(p)
	paths := pathsForPermissionCheck(p)
	for _, pathToCheck := range paths {
		if strings.HasPrefix(pathToCheck, `\\`) || strings.HasPrefix(pathToCheck, "//") {
			return Ask("Claude requested permissions to read from " + p + ", which appears to be a UNC path that could access network resources.")
		}
	}
	for _, pathToCheck := range paths {
		if hasSuspiciousWindowsPathPattern(pathToCheck) {
			return Ask("Claude requested permissions to read from " + p + ", which contains a suspicious Windows path pattern that requires manual approval.")
		}
	}
	for _, pathToCheck := range paths {
		if denyRule := MatchingRuleForInput(pathToCheck, c, "Read", BehaviorDeny); denyRule != nil {
			return Decision{
				Behavior: BehaviorDeny,
				Message:  "Permission to read " + p + " has been denied.",
				Reason:   ReasonRule,
				Rule:     denyRule,
			}
		}
	}
	for _, pathToCheck := range paths {
		if askRule := MatchingRuleForInput(pathToCheck, c, "Read", BehaviorAsk); askRule != nil {
			return Decision{
				Behavior: BehaviorAsk,
				Message:  "Claude requested permissions to read from " + p + ", but you haven't granted it yet.",
				Reason:   ReasonRule,
				Rule:     askRule,
			}
		}
	}
	if c.memoryAllowed(p, false) {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonOther}
	}
	if edit := CheckWritePath(p, toolName, c, paths); edit.Behavior == BehaviorAllow {
		return edit
	}
	if PathInAllowedWorkingPath(p, c) {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonMode}
	}
	if allowRule := MatchingRuleForInput(p, c, "Read", BehaviorAllow); allowRule != nil {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonRule, Rule: allowRule}
	}
	return Decision{
		Behavior: BehaviorAsk,
		Message:  "Claude requested permissions to read from " + p + ", but you haven't granted it yet.",
		Reason:   ReasonWorkingDir,
	}
}

// CheckWritePath is the Edit/Write permission ladder
// (checkWritePermissionForTool).
func CheckWritePath(p string, toolName string, c *ToolContext, precomputed []string) Decision {
	p = c.ResolvePath(p)
	paths := precomputed
	if paths == nil {
		paths = pathsForPermissionCheck(p)
	}
	for _, pathToCheck := range paths {
		if denyRule := MatchingRuleForInput(pathToCheck, c, "Edit", BehaviorDeny); denyRule != nil {
			return Decision{
				Behavior: BehaviorDeny,
				Message:  "Permission to edit " + p + " has been denied.",
				Reason:   ReasonRule,
				Rule:     denyRule,
			}
		}
	}
	// Session-scoped .claude/** allow rules bypass the safety blocks for
	if c.memoryAllowed(p, true) {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonOther}
	}
	// Claude's own folder (checkWritePermissionForTool step 1.6).
	sessionAllow := matchingClaudeFolderSessionRule(p, c)
	if sessionAllow != nil {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonRule, Rule: sessionAllow}
	}
	safety := CheckPathSafetyForAutoEdit(p, c.OriginalCwd, c.PathRoots())
	if !safety.Safe {
		return Decision{
			Behavior: BehaviorAsk,
			Message:  safety.Message,
			Reason:   ReasonSafetyCheck,
		}
	}
	for _, pathToCheck := range paths {
		if askRule := MatchingRuleForInput(pathToCheck, c, "Edit", BehaviorAsk); askRule != nil {
			return Decision{
				Behavior: BehaviorAsk,
				Message:  "Claude requested permissions to write to " + p + ", but you haven't granted it yet.",
				Reason:   ReasonRule,
				Rule:     askRule,
			}
		}
	}
	if c.CurrentMode() == ModeAcceptEdits && PathInAllowedWorkingPath(p, c) {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonMode}
	}
	if allowRule := MatchingRuleForInput(p, c, "Edit", BehaviorAllow); allowRule != nil {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonRule, Rule: allowRule}
	}
	inWorking := PathInAllowedWorkingPath(p, c)
	decision := Decision{
		Behavior: BehaviorAsk,
		Message:  "Claude requested permissions to write to " + p + ", but you haven't granted it yet.",
	}
	if !inWorking {
		decision.Reason = ReasonWorkingDir
	}
	return decision
}

// matchingClaudeFolderSessionRule matches session allow rules scoped under
// .claude/** or ~/.claude/** (checkWritePermissionForTool step 1.6).
func matchingClaudeFolderSessionRule(p string, c *ToolContext) *Rule {
	byContent := c.RulesByContent("Edit", BehaviorAllow)
	sessionOnly := NewToolContext(c.CurrentMode(), c.OriginalCwd, c.PathRoots())
	sessionOnly.AllowRules[SourceSession] = nil
	for _, entry := range byContent {
		content, rule := entry.Content, entry.Rule
		if rule.Source != SourceSession {
			continue
		}
		scoped := strings.HasPrefix(content, "/.claude/") || strings.HasPrefix(content, "~/.claude/")
		if !scoped || strings.Contains(content, "..") || !strings.HasSuffix(content, "/**") {
			continue
		}
		sessionOnly.AllowRules[SourceSession] = []string{RuleValueToString(rule.Value)}
		if matched := MatchingRuleForInput(p, sessionOnly, "Edit", BehaviorAllow); matched != nil {
			return &rule
		}
	}
	return nil
}

// FileReadIgnorePatterns converts Read deny rules to gitignore patterns
// grouped by root (getFileReadIgnorePatterns). Roots map to resolved
// patterns for one search directory via NormalizePatternsToPath.
func FileReadIgnorePatterns(c *ToolContext) map[string][]string {
	byContent := c.RulesByContent("Read", BehaviorDeny)
	out := map[string][]string{}
	for _, entry := range byContent {
		relativePattern, root, hasRoot := patternWithRoot(entry.Content, entry.Rule.Source, c.OriginalCwd, c.PathRoots())
		key := ""
		if hasRoot {
			key = root
		}
		out[key] = append(out[key], relativePattern)
	}
	return out
}

// NormalizePatternsToPath re-roots pattern groups onto one search directory
// (normalizePatternsToPath). A nil-key group matches anywhere.
func NormalizePatternsToPath(patternsByRoot map[string][]string, root string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, pattern := range patternsByRoot[""] {
		add(pattern)
	}
	normalizedRoot := normalizeSlashPath(ExpandPath(root))
	for patternRoot, patterns := range patternsByRoot {
		if patternRoot == "" {
			continue
		}
		normalizedPatternRoot := normalizeSlashPath(ExpandPath(patternRoot))
		for _, pattern := range patterns {
			full := joinPosix(normalizedPatternRoot, pattern)
			if normalizedPatternRoot == normalizedRoot {
				add(pattern)
				continue
			}
			if strings.HasPrefix(full, normalizedRoot+"/") {
				add(full[len(normalizedRoot):])
				continue
			}
			rel := relativePosix(normalizedRoot, normalizedPatternRoot)
			if rel == "" || strings.HasPrefix(rel, "../") || rel == ".." {
				continue
			}
			add(joinPosix(rel, pattern))
		}
	}
	return out
}

// FileReadIgnoreMatcher builds the Read-deny matcher rooted at one search
// directory; nil when no deny rules apply.
func FileReadIgnoreMatcher(c *ToolContext, base string) *GitignoreMatcher {
	patterns := NormalizePatternsToPath(FileReadIgnorePatterns(c), base)
	if len(patterns) == 0 {
		return nil
	}
	return NewGitignoreMatcher(patterns)
}

func joinPosix(base, rel string) string {
	base = strings.TrimSuffix(base, "/")
	rel = strings.TrimPrefix(rel, "/")
	if base == "" {
		return rel
	}
	if rel == "" {
		return base
	}
	return base + "/" + rel
}
