package permission

import (
	"regexp"
	"strings"
)

// ShellRule is one parsed Bash rule content (ShellPermissionRule).
type ShellRule struct {
	Type    string // exact | prefix | wildcard
	Command string // exact
	Prefix  string // prefix
	Pattern string // wildcard
}

var legacyPrefixRe = regexp.MustCompile(`^(.+):\*$`)

// ExtractRulePrefix extracts the prefix from legacy ":*" syntax
// (permissionRuleExtractPrefix).
func ExtractRulePrefix(rule string) (string, bool) {
	match := legacyPrefixRe.FindStringSubmatch(rule)
	if match == nil {
		return "", false
	}
	return match[1], true
}

// hasUnescapedWildcard reports unescaped * outside legacy ":*" syntax
// (hasWildcards).
func hasUnescapedWildcard(pattern string) bool {
	if strings.HasSuffix(pattern, ":*") {
		return false
	}
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '*' && !isEscapedAt(pattern, i) {
			return true
		}
	}
	return false
}

// wildcardPatternRe builds the anchored regex for a wildcard rule
// (matchWildcardPattern).
func wildcardPatternRe(pattern string, caseInsensitive bool) (*regexp.Regexp, error) {
	trimmed := strings.TrimSpace(pattern)
	var processed strings.Builder
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] == '\\' && i+1 < len(trimmed) {
			next := trimmed[i+1]
			if next == '*' {
				processed.WriteString("\x00S\x00")
				i++
				continue
			}
			if next == '\\' {
				processed.WriteString("\x00B\x00")
				i++
				continue
			}
		}
		processed.WriteByte(trimmed[i])
	}
	escaped := regexp.QuoteMeta(processed.String())
	escaped = strings.ReplaceAll(escaped, `\*`, `.*`)
	escaped = strings.ReplaceAll(escaped, "\x00S\x00", `\*`)
	escaped = strings.ReplaceAll(escaped, "\x00B\x00", `\\`)
	unescaped := 0
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] == '*' && !isEscapedAt(trimmed, i) {
			unescaped++
		}
	}
	// A trailing " *" that is the only wildcard matches both "cmd arg" and
	// bare "cmd", aligning with prefix-rule semantics.
	if strings.HasSuffix(escaped, `.*`) && strings.HasSuffix(escaped[:len(escaped)-2], " ") && unescaped == 1 {
		escaped = escaped[:len(escaped)-3] + `( .*)?`
	}
	flags := "(?s)"
	if caseInsensitive {
		flags = "(?si)"
	}
	return regexp.Compile(flags + "^" + escaped + "$")
}

// MatchWildcardPattern matches a command against a wildcard rule pattern
// (matchWildcardPattern).
func MatchWildcardPattern(pattern, command string) bool {
	re, err := wildcardPatternRe(pattern, false)
	if err != nil {
		return false
	}
	return re.MatchString(command)
}

// ParseShellRule parses rule content into a structured shell rule
// (parsePermissionRule).
func ParseShellRule(rule string) ShellRule {
	if prefix, ok := ExtractRulePrefix(rule); ok {
		return ShellRule{Type: "prefix", Prefix: prefix}
	}
	if hasUnescapedWildcard(rule) {
		return ShellRule{Type: "wildcard", Pattern: rule}
	}
	return ShellRule{Type: "exact", Command: rule}
}

// suggestionForExactCommand builds the "don't ask again" suggestion for a
// command (suggestionForExactCommand in bashPermissions.ts).
func suggestionForExactCommand(toolName, command string) []Update {
	if prefix, ok := extractPrefixBeforeHeredoc(command); ok {
		return suggestionForPrefix(toolName, prefix)
	}
	if strings.Contains(command, "\n") {
		firstLine := strings.TrimSpace(strings.SplitN(command, "\n", 2)[0])
		if firstLine != "" {
			return suggestionForPrefix(toolName, firstLine)
		}
	}
	if prefix, ok := GetSimpleCommandPrefix(command); ok {
		return suggestionForPrefix(toolName, prefix)
	}
	return []Update{{
		Type:        "addRules",
		Destination: SourceLocal,
		Behavior:    BehaviorAllow,
		Rules:       []RuleValue{{ToolName: toolName, RuleContent: command, HasContent: true}},
	}}
}

// suggestionForPrefix builds a prefix rule suggestion
// (suggestionForPrefix in shellRuleMatching.ts).
func suggestionForPrefix(toolName, prefix string) []Update {
	return []Update{{
		Type:        "addRules",
		Destination: SourceLocal,
		Behavior:    BehaviorAllow,
		Rules:       []RuleValue{{ToolName: toolName, RuleContent: prefix + ":*", HasContent: true}},
	}}
}
