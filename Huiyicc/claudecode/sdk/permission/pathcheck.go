package permission

import (
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// pathCommands lists commands whose file arguments are path-validated
// (SUPPORTED_PATH_COMMANDS).
var pathCommands = map[string]bool{
	"cd": true, "ls": true, "find": true, "mkdir": true, "touch": true,
	"rm": true, "rmdir": true, "mv": true, "cp": true, "cat": true,
	"head": true, "tail": true, "sort": true, "uniq": true, "wc": true,
	"cut": true, "paste": true, "column": true, "tr": true, "file": true,
	"stat": true, "diff": true, "awk": true, "strings": true, "hexdump": true,
	"od": true, "base64": true, "nl": true, "grep": true, "rg": true,
	"sed": true, "git": true, "jq": true, "sha256sum": true, "sha1sum": true,
	"md5sum": true,
}

// commandOperationType classifies path commands as read/write/create
// (COMMAND_OPERATION_TYPE).
var commandOperationType = map[string]string{
	"cd": "read", "ls": "read", "find": "read", "cat": "read", "head": "read",
	"tail": "read", "sort": "read", "uniq": "read", "wc": "read", "cut": "read",
	"paste": "read", "column": "read", "tr": "read", "file": "read",
	"stat": "read", "diff": "read", "awk": "read", "strings": "read",
	"hexdump": "read", "od": "read", "base64": "read", "nl": "read",
	"grep": "read", "rg": "read", "git": "read", "jq": "read",
	"sha256sum": "read", "sha1sum": "read", "md5sum": "read",
	"mkdir": "create", "touch": "create",
	"rm": "write", "rmdir": "write", "mv": "write", "cp": "write", "sed": "write",
}

// commandValidators reject flag forms that bypass path extraction
// (COMMAND_VALIDATOR).
var commandValidators = map[string]func(args []string) bool{
	"mv": noFlagArgs,
	"cp": noFlagArgs,
}

func noFlagArgs(args []string) bool {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return false
		}
	}
	return true
}

// filterOutFlags extracts positional arguments past `--`
// (filterOutFlags).
func filterOutFlags(args []string) []string {
	var out []string
	afterDoubleDash := false
	for _, arg := range args {
		switch {
		case afterDoubleDash:
			out = append(out, arg)
		case arg == "--":
			afterDoubleDash = true
		case !strings.HasPrefix(arg, "-"):
			out = append(out, arg)
		}
	}
	return out
}

// parsePatternCommand extracts paths from "pattern paths..." commands
// (parsePatternCommand).
func parsePatternCommand(args []string, flagsWithArgs map[string]bool, defaults []string) []string {
	var paths []string
	patternFound := false
	afterDoubleDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDoubleDash && arg == "--" {
			afterDoubleDash = true
			continue
		}
		if !afterDoubleDash && strings.HasPrefix(arg, "-") {
			flag := strings.SplitN(arg, "=", 2)[0]
			switch flag {
			case "-e", "--regexp", "-f", "--file":
				patternFound = true
			}
			if flagsWithArgs[flag] && !strings.Contains(arg, "=") && i+1 < len(args) {
				i++
			}
			continue
		}
		if !patternFound {
			patternFound = true
			continue
		}
		paths = append(paths, arg)
	}
	if len(paths) > 0 {
		return paths
	}
	return defaults
}

// extractPaths pulls path arguments for one path command
// (PATH_EXTRACTORS).
func extractPaths(command string, args []string, roots ...PathRoots) []string {
	switch command {
	case "cd":
		if len(args) == 0 {
			return []string{pathRoots(roots...).HomeDir}
		}
		return []string{strings.Join(args, " ")}
	case "ls":
		paths := filterOutFlags(args)
		if len(paths) > 0 {
			return paths
		}
		return []string{"."}
	case "find":
		return extractFindPaths(args)
	case "tr":
		hasDelete := false
		for _, a := range args {
			if a == "-d" || a == "--delete" || (strings.HasPrefix(a, "-") && strings.Contains(a, "d")) {
				hasDelete = true
			}
		}
		nonFlags := filterOutFlags(args)
		skip := 2
		if hasDelete {
			skip = 1
		}
		if len(nonFlags) > skip {
			return nonFlags[skip:]
		}
		return nil
	case "grep":
		flagsWithArgs := map[string]bool{
			"-e": true, "--regexp": true, "-f": true, "--file": true,
			"--exclude": true, "--include": true, "--exclude-dir": true,
			"--include-dir": true, "-m": true, "--max-count": true,
			"-A": true, "--after-context": true, "-B": true,
			"--before-context": true, "-C": true, "--context": true,
		}
		paths := parsePatternCommand(args, flagsWithArgs, nil)
		if len(paths) == 0 {
			for _, a := range args {
				switch a {
				case "-r", "-R", "--recursive":
					return []string{"."}
				}
			}
		}
		return paths
	case "rg":
		flagsWithArgs := map[string]bool{
			"-e": true, "--regexp": true, "-f": true, "--file": true,
			"-t": true, "--type": true, "-T": true, "--type-not": true,
			"-g": true, "--glob": true, "-m": true, "--max-count": true,
			"--max-depth": true, "-r": true, "--replace": true,
			"-A": true, "--after-context": true, "-B": true,
			"--before-context": true, "-C": true, "--context": true,
		}
		return parsePatternCommand(args, flagsWithArgs, []string{"."})
	case "sed":
		return extractSedPaths(args)
	case "jq":
		return extractJqPaths(args)
	case "git":
		if len(args) >= 1 && args[0] == "diff" && containsString(args, "--no-index") {
			filePaths := filterOutFlags(args[1:])
			if len(filePaths) > 2 {
				filePaths = filePaths[:2]
			}
			return filePaths
		}
		return nil
	default:
		return filterOutFlags(args)
	}
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

var findNewerRe = regexp.MustCompile(`^-newer[acmBt][acmtB]$`)

func extractFindPaths(args []string) []string {
	var paths []string
	pathFlags := map[string]bool{
		"-newer": true, "-anewer": true, "-cnewer": true, "-mnewer": true,
		"-samefile": true, "-path": true, "-wholename": true, "-ilname": true,
		"-lname": true, "-ipath": true, "-iwholename": true,
	}
	foundNonGlobalFlag := false
	afterDoubleDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if afterDoubleDash {
			paths = append(paths, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			switch arg {
			case "-H", "-L", "-P":
				continue
			}
			foundNonGlobalFlag = true
			if pathFlags[arg] || findNewerRe.MatchString(arg) {
				if i+1 < len(args) {
					paths = append(paths, args[i+1])
					i++
				}
			}
			continue
		}
		if !foundNonGlobalFlag {
			paths = append(paths, arg)
		}
	}
	if len(paths) > 0 {
		return paths
	}
	return []string{"."}
}

func extractSedPaths(args []string) []string {
	var paths []string
	skipNext := false
	scriptFound := false
	afterDoubleDash := false
	for i := 0; i < len(args); i++ {
		if skipNext {
			skipNext = false
			continue
		}
		arg := args[i]
		if !afterDoubleDash && arg == "--" {
			afterDoubleDash = true
			continue
		}
		if !afterDoubleDash && strings.HasPrefix(arg, "-") {
			switch {
			case arg == "-f" || arg == "--file":
				if i+1 < len(args) {
					paths = append(paths, args[i+1])
					skipNext = true
				}
				scriptFound = true
			case arg == "-e" || arg == "--expression":
				skipNext = true
				scriptFound = true
			case strings.Contains(arg, "e") || strings.Contains(arg, "f"):
				scriptFound = true
			}
			continue
		}
		if !scriptFound {
			scriptFound = true
			continue
		}
		paths = append(paths, arg)
	}
	return paths
}

func extractJqPaths(args []string) []string {
	var paths []string
	flagsWithArgs := map[string]bool{
		"-e": true, "--expression": true, "-f": true, "--from-file": true,
		"--arg": true, "--argjson": true, "--slurpfile": true, "--rawfile": true,
		"--args": true, "--jsonargs": true, "-L": true, "--library-path": true,
		"--indent": true, "--tab": true,
	}
	filterFound := false
	afterDoubleDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !afterDoubleDash && arg == "--" {
			afterDoubleDash = true
			continue
		}
		if !afterDoubleDash && strings.HasPrefix(arg, "-") {
			flag := strings.SplitN(arg, "=", 2)[0]
			if flag == "-e" || flag == "--expression" {
				filterFound = true
			}
			if flagsWithArgs[flag] && !strings.Contains(arg, "=") && i+1 < len(args) {
				i++
			}
			continue
		}
		if !filterFound {
			filterFound = true
			continue
		}
		paths = append(paths, arg)
	}
	return paths
}

var globPatternRe = regexp.MustCompile(`[*?\[\]{}]`)
var windowsDriveRootRe = regexp.MustCompile(`^[A-Za-z]:/?$`)
var windowsDriveChildRe = regexp.MustCompile(`^[A-Za-z]:/[^/]+$`)

// expandTilde expands a leading ~ (expandTilde).
func expandTilde(p string, roots ...PathRoots) string {
	if p == "~" {
		return pathRoots(roots...).HomeDir
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(pathRoots(roots...).HomeDir, p[2:])
	}
	return p
}

// isDangerousRemovalPath matches rm/rmdir targets that always require
// approval (isDangerousRemovalPath).
func isDangerousRemovalPath(resolvedPath string, roots ...PathRoots) bool {
	forward := strings.ReplaceAll(resolvedPath, `\`, "/")
	forward = regexpSlashRuns.ReplaceAllString(forward, "/")
	if forward == "*" || strings.HasSuffix(forward, "/*") {
		return true
	}
	normalized := forward
	if normalized != "/" {
		normalized = strings.TrimSuffix(normalized, "/")
	}
	if normalized == "/" || windowsDriveRootRe.MatchString(normalized) {
		return true
	}
	normalizedHome := strings.ReplaceAll(pathRoots(roots...).HomeDir, `\`, "/")
	if normalized == normalizedHome {
		return true
	}
	if idx := strings.LastIndex(normalized, "/"); idx == 0 && len(normalized) > 1 {
		return true
	}
	if windowsDriveChildRe.MatchString(normalized) {
		return true
	}
	return false
}

var regexpSlashRuns = regexp.MustCompile(`/+`)

// pathCheckResult carries validatePath's outcome.
type pathCheckResult struct {
	allowed  bool
	resolved string
	decision *Decision
}

// validatePath resolves and validates one path argument (validatePath).
func validatePath(p string, cwd string, c *ToolContext, operationType string) pathCheckResult {
	clean := expandTilde(strings.Trim(p, `"'`), c.PathRoots())
	if strings.HasPrefix(clean, `\\`) || strings.HasPrefix(clean, "//") {
		return pathCheckResult{false, clean, &Decision{Behavior: BehaviorAsk, Message: "UNC network paths require manual approval", Reason: ReasonOther}}
	}
	if strings.HasPrefix(clean, "~") {
		return pathCheckResult{false, clean, &Decision{Behavior: BehaviorAsk, Message: "Tilde expansion variants (~user, ~+, ~-) in paths require manual approval", Reason: ReasonOther}}
	}
	if strings.Contains(clean, "$") || strings.Contains(clean, "%") || strings.HasPrefix(clean, "=") {
		return pathCheckResult{false, clean, &Decision{Behavior: BehaviorAsk, Message: "Shell expansion syntax in paths requires manual approval", Reason: ReasonOther}}
	}
	if globPatternRe.MatchString(clean) {
		if operationType == "write" || operationType == "create" {
			return pathCheckResult{false, clean, &Decision{Behavior: BehaviorAsk, Message: "Glob patterns are not allowed in write operations. Please specify an exact file path.", Reason: ReasonOther}}
		}
		return validateGlobBase(clean, cwd, c, operationType)
	}
	absolute := clean
	if !filepath.IsAbs(absolute) {
		// Unix-style "/x" paths are drive-rooted on Windows, not cwd-rooted
		// (Node path.resolve semantics).
		if runtime.GOOS == "windows" && strings.HasPrefix(absolute, "/") {
			absolute = filepath.VolumeName(cwd) + absolute
		} else {
			absolute = filepath.Join(cwd, absolute)
		}
	}
	resolved := resolveForCheck(absolute)
	result := isPathAllowed(resolved, c, operationType)
	return pathCheckResult{result.allowed, resolved, result.decision}
}

// validateGlobBase validates the static base directory of a glob pattern
// (validateGlobPattern).
func validateGlobBase(clean string, cwd string, c *ToolContext, operationType string) pathCheckResult {
	base := clean
	if idx := globPatternRe.FindStringIndex(clean); idx != nil {
		before := clean[:idx[0]]
		sepIdx := strings.LastIndex(before, "/")
		if sepIdx == -1 {
			base = "."
		} else if sepIdx == 0 {
			base = "/"
		} else {
			base = before[:sepIdx]
		}
	}
	absolute := base
	if !filepath.IsAbs(absolute) {
		absolute = filepath.Join(cwd, absolute)
	}
	resolved := resolveForCheck(absolute)
	result := isPathAllowed(resolved, c, operationType)
	return pathCheckResult{result.allowed, resolved, result.decision}
}

// resolveForCheck canonicalizes the path lexically; symlinks are resolved
// when the path exists (safeResolvePath approximation).
func resolveForCheck(absolute string) string {
	resolved := filepath.Clean(absolute)
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		return real
	}
	return resolved
}

type allowedResult struct {
	allowed  bool
	decision *Decision
}

// isPathAllowed runs deny rules, safety checks, working-directory, and
// allow rules over a resolved path (isPathAllowed).
func isPathAllowed(resolved string, c *ToolContext, operationType string) allowedResult {
	permissionType := "read"
	if operationType != "read" {
		permissionType = "edit"
	}
	if denyRule := MatchingRuleForInput(resolved, c, permissionType, BehaviorDeny); denyRule != nil {
		return allowedResult{false, &Decision{Behavior: BehaviorDeny, Reason: ReasonRule, Rule: denyRule}}
	}
	if operationType != "read" {
		safety := CheckPathSafetyForAutoEdit(resolved, c.OriginalCwd, c.PathRoots())
		if !safety.Safe {
			return allowedResult{false, &Decision{Behavior: BehaviorAsk, Message: safety.Message, Reason: ReasonSafetyCheck}}
		}
	}
	inWorkingDir := PathInAllowedWorkingPath(resolved, c)
	if inWorkingDir {
		if operationType == "read" || c.CurrentMode() == ModeAcceptEdits {
			return allowedResult{true, nil}
		}
	}
	if allowRule := MatchingRuleForInput(resolved, c, permissionType, BehaviorAllow); allowRule != nil {
		return allowedResult{true, &Decision{Behavior: BehaviorAllow, Reason: ReasonRule, Rule: allowRule}}
	}
	return allowedResult{false, nil}
}

// checkDangerousRemovalPaths blocks rm/rmdir against critical directories
// (checkDangerousRemovalPaths).
func checkDangerousRemovalPaths(command string, args []string, cwd string) *Decision {
	for _, p := range extractPaths(command, args) {
		clean := expandTilde(strings.Trim(p, `"'`))
		absolute := clean
		if !filepath.IsAbs(absolute) {
			absolute = filepath.Join(cwd, clean)
		}
		if isDangerousRemovalPath(absolute) {
			message := "Dangerous " + command + " operation detected: '" + absolute + "'\n\nThis command would remove a critical system directory. This requires explicit approval and cannot be auto-allowed by permission rules."
			return &Decision{Behavior: BehaviorAsk, Message: message, Reason: ReasonOther}
		}
	}
	return nil
}

// checkPathConstraints validates path arguments and output redirections of
// a command (checkPathConstraints over AST-derived data).
func checkPathConstraints(command string, cwd string, c *ToolContext, compoundCommandHasCd bool, redirects []BashRedirect, commands []SimpleCommand) Decision {
	var redirections []BashRedirect
	dangerousRedirection := false
	for _, r := range redirects {
		if r.Op == "" {
			continue
		}
		if r.TargetComplex {
			dangerousRedirection = true
			break
		}
		redirections = append(redirections, r)
	}
	if dangerousRedirection {
		return Ask("Shell expansion syntax in paths requires manual approval")
	}
	if result := validateOutputRedirections(redirections, cwd, c, compoundCommandHasCd); result.Behavior != BehaviorPassthrough {
		return result
	}
	var check func(baseCmd string, args []string) Decision
	check = func(baseCmd string, args []string) Decision {
		return validateSinglePathCommand(baseCmd, args, cwd, c, compoundCommandHasCd)
	}
	if commands != nil {
		for _, cmd := range commands {
			argv := stripWrappersFromArgv(cmd.Argv)
			if len(argv) == 0 {
				continue
			}
			if !pathCommands[argv[0]] {
				continue
			}
			if result := check(argv[0], argv[1:]); result.Behavior == BehaviorAsk || result.Behavior == BehaviorDeny {
				return result
			}
		}
		return Passthrough("All path commands validated successfully")
	}
	for _, cmd := range SplitCommand(command) {
		stripped := StripSafeWrappers(cmd)
		argv := splitArgv(stripped)
		if len(argv) == 0 || !pathCommands[argv[0]] {
			continue
		}
		if result := check(argv[0], argv[1:]); result.Behavior == BehaviorAsk || result.Behavior == BehaviorDeny {
			return result
		}
	}
	return Passthrough("All path commands validated successfully")
}

// splitArgv tokenizes a single command string for path extraction
// (parseCommandArguments).
func splitArgv(cmd string) []string {
	parse := ParseBashCommand(cmd)
	if parse.ParseFailed || len(parse.Commands) == 0 {
		return nil
	}
	return parse.Commands[0].Argv
}

// actionVerbs describe what each path command does, for block messages
// (ACTION_VERBS).
var actionVerbs = map[string]string{
	"cd": "change directories to", "ls": "list files in",
	"find": "search files in", "mkdir": "create directories in",
	"touch": "create or modify files in", "rm": "remove files from",
	"rmdir": "remove directories from", "mv": "move files to/from",
	"cp": "copy files to/from", "cat": "concatenate files from",
	"head": "read the beginning of files from", "tail": "read the end of files from",
	"sort": "sort contents of files from", "uniq": "filter duplicate lines from files in",
	"wc": "count lines/words/bytes in files from", "cut": "extract columns from files in",
	"paste": "merge files from", "column": "format files from",
	"tr": "transform text from files in", "file": "examine file types in",
	"stat": "read file stats from", "diff": "compare files from",
	"awk": "process text from files in", "strings": "extract strings from files in",
	"hexdump": "display hex dump of files from", "od": "display octal dump of files from",
	"base64": "encode/decode files from", "nl": "number lines in files from",
	"grep": "search for patterns in files from", "rg": "search for patterns in files from",
	"sed": "edit files in", "git": "access files with git from",
	"jq": "process JSON from files in", "sha256sum": "compute SHA-256 checksums for files in",
	"sha1sum": "compute SHA-1 checksums for files in", "md5sum": "compute MD5 checksums for files in",
}

// formatDirectoryList renders working directories for messages
// (formatDirectoryList): up to five quoted entries, then ", and N more".
func formatDirectoryList(directories []string) string {
	const maxToList = 5
	quote := func(list []string) string {
		parts := make([]string, 0, len(list))
		for _, dir := range list {
			parts = append(parts, "'"+dir+"'")
		}
		return strings.Join(parts, ", ")
	}
	if len(directories) <= maxToList {
		return quote(directories)
	}
	return quote(directories[:maxToList]) + ", and " + strconv.Itoa(len(directories)-maxToList) + " more"
}

// createReadRuleSuggestion suggests a session Read rule for a directory
// (createReadRuleSuggestion). The root directory is too broad to suggest.
func createReadRuleSuggestion(dirPath string) []Update {
	pathForPattern := normalizeSlashPath(ExpandPath(dirPath))
	if pathForPattern == "/" {
		return nil
	}
	ruleContent := pathForPattern
	if strings.HasPrefix(pathForPattern, "/") {
		ruleContent = "/" + pathForPattern
	}
	return []Update{{
		Type:        "addRules",
		Destination: SourceSession,
		Behavior:    BehaviorAllow,
		Rules:       []RuleValue{{ToolName: "Read", RuleContent: ruleContent + "/**", HasContent: true}},
	}}
}

// blockedPathSuggestions builds the ask-decision suggestions for a blocked
// path (createPathChecker ask branch).
func blockedPathSuggestions(blockedPath string, operationType string) []Update {
	var suggestions []Update
	if blockedPath != "" {
		dirPath := dirOf(blockedPath)
		if operationType == "read" {
			suggestions = append(suggestions, createReadRuleSuggestion(dirPath)...)
		} else {
			suggestions = append(suggestions, Update{
				Type:        "addDirectories",
				Destination: SourceSession,
				Directories: []string{dirPath},
			})
		}
	}
	if operationType == "write" || operationType == "create" {
		suggestions = append(suggestions, Update{
			Type:        "setMode",
			Destination: SourceSession,
			Mode:        ModeAcceptEdits,
		})
	}
	return suggestions
}

// validateSinglePathCommand applies the path checker to one command
// (validateSinglePathCommandArgv).
func validateSinglePathCommand(baseCmd string, args []string, cwd string, c *ToolContext, compoundCommandHasCd bool) Decision {
	operationType, known := commandOperationType[baseCmd]
	if !known {
		return Passthrough("Command '" + baseCmd + "' is not a path-restricted command")
	}
	if validator := commandValidators[baseCmd]; validator != nil && !validator(args) {
		message := baseCmd + " with flags requires manual approval to ensure path safety. For security, Claude Code cannot automatically validate " + baseCmd + " commands that use flags, as some flags like --target-directory=PATH can bypass path validation."
		return Decision{Behavior: BehaviorAsk, Message: message, Reason: ReasonOther}
	}
	if compoundCommandHasCd && operationType != "read" {
		message := "Commands that change directories and perform write operations require explicit approval to ensure paths are evaluated correctly. For security, Claude Code cannot automatically determine the final working directory when 'cd' is used in compound commands."
		return Decision{Behavior: BehaviorAsk, Message: message, Reason: ReasonOther}
	}
	for _, p := range extractPaths(baseCmd, args, c.PathRoots()) {
		result := validatePath(p, cwd, c, operationType)
		if !result.allowed {
			if result.decision != nil {
				if result.decision.Reason == ReasonRule {
					return *result.decision
				}
				message := result.decision.Message
				if message == "" {
					message = blockedPathMessage(baseCmd, result.resolved, c)
				}
				return Decision{
					Behavior:    BehaviorAsk,
					Message:     message,
					Reason:      result.decision.Reason,
					Rule:        result.decision.Rule,
					Suggestions: blockedPathSuggestions(result.resolved, operationType),
				}
			}
			return Decision{
				Behavior:    BehaviorAsk,
				Message:     blockedPathMessage(baseCmd, result.resolved, c),
				Suggestions: blockedPathSuggestions(result.resolved, operationType),
			}
		}
	}
	return Passthrough("Path validation passed for " + baseCmd + " command")
}

// blockedPathMessage renders the working-directory block message
// (validateCommandPaths blocked branch).
func blockedPathMessage(command string, resolvedPath string, c *ToolContext) string {
	verb := actionVerbs[command]
	if verb == "" {
		verb = "access files in"
	}
	dirList := formatDirectoryList(c.WorkingDirectories())
	return command + " in '" + resolvedPath + "' was blocked. For security, Claude Code may only " + verb + " the allowed working directories for this session: " + dirList + "."
}

// validateOutputRedirections validates redirect targets
// (validateOutputRedirections).
func validateOutputRedirections(redirections []BashRedirect, cwd string, c *ToolContext, compoundCommandHasCd bool) Decision {
	if compoundCommandHasCd && len(redirections) > 0 {
		message := "Commands that change directories and write via output redirection require explicit approval to ensure paths are evaluated correctly. For security, Claude Code cannot automatically determine the final working directory when 'cd' is used in compound commands."
		return Decision{Behavior: BehaviorAsk, Message: message, Reason: ReasonOther}
	}
	for _, redirection := range redirections {
		if redirection.Target == "/dev/null" {
			continue
		}
		result := validatePath(redirection.Target, cwd, c, "create")
		if !result.allowed {
			if result.decision != nil {
				if result.decision.Reason == ReasonRule {
					return *result.decision
				}
				message := result.decision.Message
				if message == "" {
					message = blockedRedirectionMessage(result.resolved, c)
				}
				return Decision{
					Behavior: BehaviorAsk,
					Message:  message,
					Reason:   result.decision.Reason,
					Suggestions: []Update{{
						Type:        "addDirectories",
						Destination: SourceSession,
						Directories: []string{dirOf(result.resolved)},
					}},
				}
			}
			return Decision{
				Behavior:    BehaviorAsk,
				Message:     blockedRedirectionMessage(result.resolved, c),
				Suggestions: []Update{{Type: "addDirectories", Destination: SourceSession, Directories: []string{dirOf(result.resolved)}}},
			}
		}
	}
	return Passthrough("No unsafe redirections found")
}

func blockedRedirectionMessage(resolvedPath string, c *ToolContext) string {
	dirList := formatDirectoryList(c.WorkingDirectories())
	return "Output redirection to '" + resolvedPath + "' was blocked. For security, Claude Code may only write to files in the allowed working directories for this session: " + dirList + "."
}

// stripWrappersFromArgv strips wrapper commands from parsed argv
// (stripWrappersFromArgv).
func stripWrappersFromArgv(argv []string) []string {
	a := argv
	for {
		if len(a) == 0 {
			return a
		}
		switch a[0] {
		case "time", "nohup":
			if len(a) > 1 && a[1] == "--" {
				a = a[2:]
			} else {
				a = a[1:]
			}
		case "timeout":
			i := skipTimeoutFlags(a)
			if i < 0 || i >= len(a) || !durationRe.MatchString(a[i]) {
				return a
			}
			a = a[i+1:]
		case "nice":
			switch {
			case len(a) > 2 && a[1] == "-n" && niceNumberRe.MatchString(a[2]):
				if len(a) > 3 && a[3] == "--" {
					a = a[4:]
				} else {
					a = a[3:]
				}
			case len(a) > 1 && legacyNiceRe.MatchString(a[1]):
				if len(a) > 2 && a[2] == "--" {
					a = a[3:]
				} else {
					a = a[2:]
				}
			default:
				if len(a) > 1 && a[1] == "--" {
					a = a[2:]
				} else {
					a = a[1:]
				}
			}
		case "stdbuf":
			i := skipStdbufFlags(a)
			if i < 0 {
				return a
			}
			a = a[i:]
		case "env":
			i := skipEnvFlags(a)
			if i < 0 {
				return a
			}
			a = a[i:]
		default:
			return a
		}
	}
}

var durationRe = regexp.MustCompile(`^\d+(\.\d+)?[smhd]?$`)
var niceNumberRe = regexp.MustCompile(`^-?\d+$`)
var legacyNiceRe = regexp.MustCompile(`^-\d+$`)
var timeoutFlagValueRe = regexp.MustCompile(`^[A-Za-z0-9_.+-]+$`)
var timeoutLongFlagRe = regexp.MustCompile(`^--(kill-after|signal)=[A-Za-z0-9_.+-]+$`)
var stdbufShortRe = regexp.MustCompile(`^-[ioe].`)
var stdbufLongRe = regexp.MustCompile(`^--(input|output|error)=`)

func skipTimeoutFlags(a []string) int {
	i := 1
	for i < len(a) {
		arg := a[i]
		var next string
		if i+1 < len(a) {
			next = a[i+1]
		}
		switch {
		case arg == "--foreground" || arg == "--preserve-status" || arg == "--verbose":
			i++
		case timeoutLongFlagRe.MatchString(arg):
			i++
		case (arg == "--kill-after" || arg == "--signal") && next != "" && timeoutFlagValueRe.MatchString(next):
			i += 2
		case arg == "--":
			return i + 1
		case strings.HasPrefix(arg, "--"):
			return -1
		case arg == "-v":
			i++
		case (arg == "-k" || arg == "-s") && next != "" && timeoutFlagValueRe.MatchString(next):
			i += 2
		case timeoutFusedShortRe.MatchString(arg):
			i++
		case strings.HasPrefix(arg, "-"):
			return -1
		default:
			return i
		}
	}
	return i
}

var timeoutFusedShortRe = regexp.MustCompile(`^-[ks][A-Za-z0-9_.+-]+$`)

func skipStdbufFlags(a []string) int {
	i := 1
	for i < len(a) {
		arg := a[i]
		switch {
		case stdbufFlagRe.MatchString(arg) && i+1 < len(a):
			i += 2
		case stdbufShortRe.MatchString(arg):
			i++
		case stdbufLongRe.MatchString(arg):
			i++
		case strings.HasPrefix(arg, "-"):
			return -1
		default:
			return i
		}
	}
	if i > 1 && i < len(a) {
		return i
	}
	return -1
}

var stdbufFlagRe = regexp.MustCompile(`^-[ioe]$`)

func skipEnvFlags(a []string) int {
	i := 1
	for i < len(a) {
		arg := a[i]
		switch {
		case strings.Contains(arg, "=") && !strings.HasPrefix(arg, "-"):
			i++
		case arg == "-i" || arg == "-0" || arg == "-v":
			i++
		case arg == "-u" && i+1 < len(a):
			i += 2
		case strings.HasPrefix(arg, "-"):
			return -1
		default:
			return i
		}
	}
	if i < len(a) {
		return i
	}
	return -1
}
