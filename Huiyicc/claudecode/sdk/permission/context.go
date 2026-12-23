package permission

import (
	"strings"
	"sync"
)

// Rule sources in resolution order: settings files first, then runtime
// sources (PERMISSION_RULE_SOURCES).
const (
	SourceUser    = "userSettings"
	SourceProject = "projectSettings"
	SourceLocal   = "localSettings"
	SourceFlag    = "flagSettings"
	SourcePolicy  = "policySettings"
	SourceCLIArg  = "cliArg"
	SourceCommand = "command"
	SourceSession = "session"
)

var ruleSources = []string{
	SourceUser, SourceProject, SourceLocal, SourceFlag, SourcePolicy,
	SourceCLIArg, SourceCommand, SourceSession,
}

// AdditionalDir is one extra directory inside the permission scope
// (AdditionalWorkingDirectory).
type AdditionalDir struct {
	Path   string
	Source string
}

// ToolContext is the mutable permission state threaded through checks
// (ToolPermissionContext).
type ToolContext struct {
	mu   sync.RWMutex
	Mode string
	// AdditionalWorkingDirectories extends the working-path scope.
	AdditionalWorkingDirectories map[string]AdditionalDir
	// AllowRules/DenyRules/AskRules map rule source to wire-form rules.
	AllowRules map[string][]string
	DenyRules  map[string][]string
	AskRules   map[string][]string
	// IsBypassPermissionsModeAvailable gates plan-mode fallback to bypass.
	IsBypassPermissionsModeAvailable bool
	// ShouldAvoidPermissionPrompts marks headless/SDK runs where ask becomes
	// an automatic denial.
	ShouldAvoidPermissionPrompts bool
	// OriginalCwd is the session start directory (getOriginalCwd()).
	OriginalCwd  string
	roots        PathRoots
	memoryAccess func(path string, write bool) bool
}

func (c *ToolContext) SetMemoryAccess(check func(string, bool) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memoryAccess = check
}
func (c *ToolContext) memoryAllowed(path string, write bool) bool {
	c.mu.RLock()
	check := c.memoryAccess
	c.mu.RUnlock()
	return check != nil && check(path, write)
}

func NewToolContext(mode string, originalCwd string, roots ...PathRoots) *ToolContext {
	return &ToolContext{
		Mode:                         mode,
		AdditionalWorkingDirectories: map[string]AdditionalDir{},
		AllowRules:                   map[string][]string{},
		DenyRules:                    map[string][]string{},
		AskRules:                     map[string][]string{},
		OriginalCwd:                  originalCwd,
		roots:                        pathRoots(roots...),
	}
}

// WorkingDirectories returns the original cwd plus every additional
// directory (allWorkingDirectories).
func (c *ToolContext) WorkingDirectories() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	dirs := []string{c.OriginalCwd}
	for _, dir := range c.AdditionalWorkingDirectories {
		dirs = append(dirs, dir.Path)
	}
	return dirs
}

func rulesFor(c *ToolContext, behavior string) []Rule {
	c.mu.RLock()
	defer c.mu.RUnlock()
	bySource := c.AllowRules
	switch behavior {
	case BehaviorDeny:
		bySource = c.DenyRules
	case BehaviorAsk:
		bySource = c.AskRules
	}
	var rules []Rule
	for _, source := range ruleSources {
		for _, ruleString := range bySource[source] {
			rules = append(rules, Rule{
				Source:     source,
				Behavior:   behavior,
				Value:      ParseRuleValue(ruleString),
				RuleString: ruleString,
			})
		}
	}
	return rules
}

// Runtime updates must use these methods because tool permissions run in parallel.
func (c *ToolContext) CurrentMode() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Mode
}

func (c *ToolContext) SetMode(mode string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Mode = mode
}

func (c *ToolContext) SetAllowRules(source string, rules []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.AllowRules[source] = append([]string(nil), rules...)
}

func (c *ToolContext) AddAllowRules(source string, rules ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rule := range rules {
		found := false
		for _, existing := range c.AllowRules[source] {
			found = found || existing == rule
		}
		if !found {
			c.AllowRules[source] = append(c.AllowRules[source], rule)
		}
	}
}

// UpdateSessionRule changes only runtime rules; settings and policy rules keep
// their source and precedence. It reports whether an entry changed.
func (c *ToolContext) UpdateSessionRule(behavior, rule string, remove bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	bySource := rulesMapFor(c, behavior)
	rules := bySource[SourceSession]
	for i, existing := range rules {
		if existing == rule {
			if !remove {
				return false
			}
			bySource[SourceSession] = append(rules[:i:i], rules[i+1:]...)
			return true
		}
	}
	if remove {
		return false
	}
	bySource[SourceSession] = append(rules, rule)
	return true
}

// Snapshot isolates agent permission changes from the parent session.
func (c *ToolContext) Snapshot() *ToolContext { return c.clone() }

// AllowRulesAll/DenyRulesAll/AskRulesAll enumerate rules across sources in
// source order (getAllowRules/getDenyRules/getAskRules).
func (c *ToolContext) AllowRulesAll() []Rule { return rulesFor(c, BehaviorAllow) }
func (c *ToolContext) DenyRulesAll() []Rule  { return rulesFor(c, BehaviorDeny) }
func (c *ToolContext) AskRulesAll() []Rule   { return rulesFor(c, BehaviorAsk) }

// toolMatchesRule reports whether a whole-tool rule (no content) matches the
// tool name (toolMatchesRule): exact match, mcp__server server-level rules
// covering every tool of that server, and mcp__server__* wildcards.
func toolMatchesRule(toolName string, rule Rule) bool {
	if rule.Value.HasContent {
		return false
	}
	if rule.Value.ToolName == toolName {
		return true
	}
	ruleServer, ruleTool, ruleIsMCP := splitMCPName(rule.Value.ToolName)
	toolServer, toolTool, toolIsMCP := splitMCPName(toolName)
	if !ruleIsMCP || !toolIsMCP {
		return false
	}
	return ruleServer == toolServer && (ruleTool == "" || ruleTool == "*" || ruleTool == toolTool)
}

// splitMCPName parses "mcp__server__tool" (mcpInfoFromString). The tool part
// is empty for server-level names. The final return is false when the name
// is not an MCP name.
func splitMCPName(name string) (server string, tool string, ok bool) {
	if len(name) < 5 || name[:5] != "mcp__" {
		return "", "", false
	}
	rest := name[5:]
	if rest == "" {
		return "", "", false
	}
	idx := strings.Index(rest, "__")
	if idx == -1 {
		return rest, "", true
	}
	if idx == 0 || idx+2 == len(rest) {
		return "", "", false
	}
	return rest[:idx], rest[idx+2:], true
}

// RuleForTool finds the first whole-tool rule of the behavior matching the
// tool (toolAlwaysAllowedRule/getDenyRuleForTool/getAskRuleForTool).
func (c *ToolContext) RuleForTool(toolName string, behavior string) *Rule {
	for _, rule := range rulesFor(c, behavior) {
		if toolMatchesRule(toolName, rule) {
			matched := rule
			return &matched
		}
	}
	return nil
}

// RulesByContent maps rule content to its rule for a given tool and behavior
// (getRuleByContentsForToolName).
// ContentRule pairs rule content with its rule, in source order.
type ContentRule struct {
	Content string
	Rule    Rule
}

func (c *ToolContext) RulesByContent(toolName string, behavior string) []ContentRule {
	var out []ContentRule
	for _, rule := range rulesFor(c, behavior) {
		if rule.Value.ToolName == toolName && rule.Value.HasContent && rule.Behavior == behavior {
			out = append(out, ContentRule{Content: rule.Value.RuleContent, Rule: rule})
		}
	}
	return out
}

// PermissionModeFromString validates a mode string, defaulting to "default"
// (permissionModeFromString).
func PermissionModeFromString(s string) string {
	switch s {
	case ModeDefault, ModeAcceptEdits, ModePlan, ModeDontAsk, ModeBypassPermissions:
		return s
	default:
		return ModeDefault
	}
}

// PermissionModeTitle returns the display title (permissionModeTitle).
func PermissionModeTitle(mode string) string {
	switch mode {
	case ModePlan:
		return "Plan Mode"
	case ModeAcceptEdits:
		return "Accept edits"
	case ModeBypassPermissions:
		return "Bypass Permissions"
	case ModeDontAsk:
		return "Don't Ask"
	default:
		return "Default"
	}
}
