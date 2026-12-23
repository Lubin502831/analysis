package permission

import (
	"regexp"
	"strings"
)

// SafeEnvVars cannot execute code or load libraries, so command prefixes may
// strip them for rule matching (SAFE_ENV_VARS).
var safeEnvVars = map[string]bool{
	"GOEXPERIMENT": true, "GOOS": true, "GOARCH": true, "CGO_ENABLED": true,
	"GO111MODULE": true, "RUST_BACKTRACE": true, "RUST_LOG": true,
	"NODE_ENV": true, "PYTHONUNBUFFERED": true, "PYTHONDONTWRITEBYTECODE": true,
	"PYTEST_DISABLE_PLUGIN_AUTOLOAD": true, "PYTEST_DEBUG": true,
	"ANTHROPIC_API_KEY": true, "LANG": true, "LANGUAGE": true, "LC_ALL": true,
	"LC_CTYPE": true, "LC_TIME": true, "CHARSET": true, "TERM": true,
	"COLORTERM": true, "NO_COLOR": true, "FORCE_COLOR": true, "TZ": true,
	"LS_COLORS": true, "LSCOLORS": true, "GREP_COLOR": true, "GREP_COLORS": true,
	"GCC_COLORS": true, "TIME_STYLE": true, "BLOCK_SIZE": true, "BLOCKSIZE": true,
}

var envVarAssignRe = regexp.MustCompile(`^[A-Za-z_]\w*=`)
var subcommandShapeRe = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// stripCommentLines removes whole-line comments (stripCommentLines).
func stripCommentLines(command string) string {
	lines := strings.Split(command, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		kept = append(kept, line)
	}
	if len(kept) == 0 {
		return command
	}
	return strings.Join(kept, "\n")
}

// safeWrapperRes strip wrapper commands that exec their arguments. Horizontal
// whitespace only; \s would match command separators (SAFE_WRAPPER_PATTERNS).
var safeWrapperRes = []*regexp.Regexp{
	regexp.MustCompile(`^timeout[ \t]+(?:(?:--(?:foreground|preserve-status|verbose)|--(?:kill-after|signal)=[A-Za-z0-9_.+-]+|--(?:kill-after|signal)[ \t]+[A-Za-z0-9_.+-]+|-v|-[ks][ \t]+[A-Za-z0-9_.+-]+|-[ks][A-Za-z0-9_.+-]+)[ \t]+)*(?:--[ \t]+)?\d+(?:\.\d+)?[smhd]?[ \t]+`),
	regexp.MustCompile(`^time[ \t]+(?:--[ \t]+)?`),
	regexp.MustCompile(`^nice(?:[ \t]+-n[ \t]+-?\d+|[ \t]+-\d+)?[ \t]+(?:--[ \t]+)?`),
	regexp.MustCompile(`^stdbuf(?:[ \t]+-[ioe][LN0-9]+)+[ \t]+(?:--[ \t]+)?`),
	regexp.MustCompile(`^nohup[ \t]+(?:--[ \t]+)?`),
}

var safeEnvVarRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=([A-Za-z0-9_./:-]+)[ \t]+`)

// StripSafeWrappers strips safe env prefixes and wrapper commands for rule
// matching (stripSafeWrappers).
func StripSafeWrappers(command string) string {
	stripped := command
	for {
		next := stripCommentLines(stripped)
		if match := safeEnvVarRe.FindStringSubmatch(next); match != nil && safeEnvVars[match[1]] {
			next = safeEnvVarRe.ReplaceAllString(next, "")
		}
		if next == stripped {
			break
		}
		stripped = next
	}
	for {
		next := stripCommentLines(stripped)
		for _, pattern := range safeWrapperRes {
			next = pattern.ReplaceAllString(next, "")
		}
		if next == stripped {
			break
		}
		stripped = next
	}
	return strings.TrimSpace(stripped)
}

// denyEnvVarRe matches one leading env assignment with broader value syntax
// for deny-rule stripping (stripAllLeadingEnvVars).
var denyEnvVarRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*(?:\[[^\]]*\])?)\+?=(?:'[^'\n\r]*'|"(?:\\.|[^"$` + "`" + `\\\n\r])*"|\\.|[^ \t\n\r$` + "`" + `;|&()<>\\'"])*[ \t]+`)

// StripAllLeadingEnvVars strips every leading env assignment regardless of
// the variable name so deny rules cannot be bypassed with FOO=bar prefixes
// (stripAllLeadingEnvVars).
func StripAllLeadingEnvVars(command string) string {
	stripped := command
	for {
		next := stripCommentLines(stripped)
		match := denyEnvVarRe.FindStringSubmatch(next)
		if match == nil {
			if next == stripped {
				break
			}
			stripped = next
			continue
		}
		stripped = strings.TrimSpace(next[len(match[0]):])
		if strings.TrimSpace(next) == stripped {
			break
		}
	}
	return strings.TrimSpace(stripped)
}

// GetSimpleCommandPrefix extracts "cmd subcommand" when the second token
// looks like a subcommand (getSimpleCommandPrefix).
func GetSimpleCommandPrefix(command string) (string, bool) {
	tokens := strings.Fields(command)
	if len(tokens) == 0 {
		return "", false
	}
	i := 0
	for i < len(tokens) && envVarAssignRe.MatchString(tokens[i]) {
		name := strings.SplitN(tokens[i], "=", 2)[0]
		if !safeEnvVars[name] {
			return "", false
		}
		i++
	}
	remaining := tokens[i:]
	if len(remaining) < 2 {
		return "", false
	}
	if !subcommandShapeRe.MatchString(remaining[1]) {
		return "", false
	}
	return remaining[0] + " " + remaining[1], true
}

// extractPrefixBeforeHeredoc extracts a stable prefix before a heredoc
// operator (extractPrefixBeforeHeredoc).
func extractPrefixBeforeHeredoc(command string) (string, bool) {
	idx := strings.Index(command, "<<")
	if idx <= 0 {
		return "", false
	}
	before := strings.TrimSpace(command[:idx])
	if before == "" {
		return "", false
	}
	if prefix, ok := GetSimpleCommandPrefix(before); ok {
		return prefix, true
	}
	tokens := strings.Fields(before)
	i := 0
	for i < len(tokens) && envVarAssignRe.MatchString(tokens[i]) {
		name := strings.SplitN(tokens[i], "=", 2)[0]
		if !safeEnvVars[name] {
			return "", false
		}
		i++
	}
	if i >= len(tokens) {
		return "", false
	}
	end := i + 2
	if end > len(tokens) {
		end = len(tokens)
	}
	prefix := strings.Join(tokens[i:end], " ")
	if prefix == "" {
		return "", false
	}
	return prefix, true
}
