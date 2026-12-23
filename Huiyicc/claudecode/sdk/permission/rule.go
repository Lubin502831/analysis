package permission

import "strings"

// RuleValue is the content of a permission rule: a tool name plus optional
// content matched by the tool's own checkPermissions (PermissionRuleValue).
type RuleValue struct {
	ToolName    string
	RuleContent string
	HasContent  bool
}

// Rule is one parsed permission rule with its source and behavior
// (PermissionRule).
type Rule struct {
	Source     string
	Behavior   string // allow | deny | ask
	Value      RuleValue
	RuleString string // original wire form, used for removal round-trips
}

// legacyToolNameAliases maps renamed tools to their canonical names
// (LEGACY_TOOL_NAME_ALIASES in permissionRuleParser.ts).
var legacyToolNameAliases = map[string]string{
	"Task":            "Agent",
	"KillShell":       "TaskStop",
	"AgentOutputTool": "TaskOutput",
	"BashOutputTool":  "TaskOutput",
}

func normalizeLegacyToolName(name string) string {
	if canonical, ok := legacyToolNameAliases[name]; ok {
		return canonical
	}
	return name
}

// EscapeRuleContent escapes parentheses and backslashes so the content
// round-trips through ParseRuleValue (escapeRuleContent).
func EscapeRuleContent(content string) string {
	content = strings.ReplaceAll(content, `\`, `\\`)
	content = strings.ReplaceAll(content, `(`, `\(`)
	content = strings.ReplaceAll(content, `)`, `\)`)
	return content
}

// UnescapeRuleContent reverses EscapeRuleContent (unescapeRuleContent).
func UnescapeRuleContent(content string) string {
	content = strings.ReplaceAll(content, `\(`, `(`)
	content = strings.ReplaceAll(content, `\)`, `)`)
	content = strings.ReplaceAll(content, `\\`, `\`)
	return content
}

// findFirstUnescaped returns the index of the first occurrence of ch not
// preceded by an odd number of backslashes, or -1.
func findFirstUnescaped(s string, ch byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == ch && !isEscapedAt(s, i) {
			return i
		}
	}
	return -1
}

func findLastUnescaped(s string, ch byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ch && !isEscapedAt(s, i) {
			return i
		}
	}
	return -1
}

func isEscapedAt(s string, i int) bool {
	backslashes := 0
	for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
		backslashes++
	}
	return backslashes%2 == 1
}

// ParseRuleValue parses "Tool" or "Tool(content)" with escaped parentheses
// (permissionRuleValueFromString). Malformed shapes fall back to treating the
// whole string as a tool name.
func ParseRuleValue(ruleString string) RuleValue {
	open := findFirstUnescaped(ruleString, '(')
	if open == -1 {
		return RuleValue{ToolName: normalizeLegacyToolName(ruleString)}
	}
	close := findLastUnescaped(ruleString, ')')
	if close == -1 || close <= open || close != len(ruleString)-1 {
		return RuleValue{ToolName: normalizeLegacyToolName(ruleString)}
	}
	toolName := ruleString[:open]
	rawContent := ruleString[open+1 : close]
	if toolName == "" {
		return RuleValue{ToolName: normalizeLegacyToolName(ruleString)}
	}
	if rawContent == "" || rawContent == "*" {
		return RuleValue{ToolName: normalizeLegacyToolName(toolName)}
	}
	return RuleValue{
		ToolName:    normalizeLegacyToolName(toolName),
		RuleContent: UnescapeRuleContent(rawContent),
		HasContent:  true,
	}
}

// RuleValueToString serializes a RuleValue back to wire form
// (permissionRuleValueToString).
func RuleValueToString(value RuleValue) string {
	if !value.HasContent {
		return value.ToolName
	}
	return value.ToolName + "(" + EscapeRuleContent(value.RuleContent) + ")"
}
