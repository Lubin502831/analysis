package permission

import (
	"context"
	"fmt"
)

// Update is one public PermissionUpdate operation. ParseUpdates decodes its SDK
// representation, preserving absent versus explicitly empty ruleContent.
type Update struct {
	Type        string
	Destination string
	Rules       []RuleValue
	Behavior    string
	Mode        string
	Directories []string
}

func SupportsPersistence(destination string) bool {
	return destination == SourceLocal || destination == SourceUser || destination == SourceProject
}

func rulesMapFor(c *ToolContext, behavior string) map[string][]string {
	switch behavior {
	case BehaviorDeny:
		return c.DenyRules
	case BehaviorAsk:
		return c.AskRules
	default:
		return c.AllowRules
	}
}

// ApplyUpdate returns an independent context; the receiver is not mutated.
func ApplyUpdate(c *ToolContext, update Update) *ToolContext {
	return ApplyUpdates(c, []Update{update})
}

func ApplyUpdates(c *ToolContext, updates []Update) *ToolContext {
	next := c.clone()
	for _, update := range updates {
		applyUpdate(next, update)
	}
	return next
}

func applyUpdate(next *ToolContext, update Update) {
	switch update.Type {
	case "setMode":
		next.Mode = update.Mode
	case "addRules", "replaceRules", "removeRules":
		m := rulesMapFor(next, update.Behavior)
		m[update.Destination] = updateList(m[update.Destination], ruleStrings(update.Rules), update.Type, normalizeRuleEntry)
	case "addDirectories":
		for _, dir := range update.Directories {
			next.AdditionalWorkingDirectories[dir] = AdditionalDir{Path: dir, Source: update.Destination}
		}
	case "removeDirectories":
		for _, dir := range update.Directories {
			delete(next.AdditionalWorkingDirectories, dir)
		}
	}
}

// CommitUpdates serializes parallel SDK decisions with all other permission
// mutations. The same context pointer remains valid for captured callbacks.
// commit must not call methods on c; it runs with the permission lock held and
// must save durable state before returning. On failure nothing is published.
func (c *ToolContext) CommitUpdates(ctx context.Context, updates []Update, commit func(before, next *ToolContext) error) error {
	if err := ValidateUpdates(updates); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	before := c.cloneLocked()
	next := ApplyUpdates(before, updates)
	for _, source := range []string{SourceUser, SourceProject, SourceLocal, SourceSession, SourceCLIArg} {
		count := func(p *ToolContext) int {
			return len(p.AllowRules[source]) + len(p.DenyRules[source]) + len(p.AskRules[source])
		}
		if count(next) > maxUpdateEntries && count(next) > count(before) {
			return fmt.Errorf("permission rule limit reached (%d per source)", maxUpdateEntries)
		}
	}
	if len(next.AdditionalWorkingDirectories) > maxUpdateEntries && len(next.AdditionalWorkingDirectories) > len(before.AdditionalWorkingDirectories) {
		return fmt.Errorf("additional directory limit reached (%d)", maxUpdateEntries)
	}
	if commit != nil {
		if err := commit(before, next); err != nil {
			return err
		}
	}
	// Once commit succeeds, publishing cannot fail (including on cancellation).
	c.Mode = next.Mode
	c.AllowRules, c.DenyRules, c.AskRules = next.AllowRules, next.DenyRules, next.AskRules
	c.AdditionalWorkingDirectories = next.AdditionalWorkingDirectories
	return nil
}

func (c *ToolContext) clone() *ToolContext {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cloneLocked()
}

func (c *ToolContext) cloneLocked() *ToolContext {
	next := NewToolContext(c.Mode, c.OriginalCwd, c.roots)
	next.memoryAccess = c.memoryAccess
	next.IsBypassPermissionsModeAvailable = c.IsBypassPermissionsModeAvailable
	next.ShouldAvoidPermissionPrompts = c.ShouldAvoidPermissionPrompts
	for k, v := range c.AdditionalWorkingDirectories {
		next.AdditionalWorkingDirectories[k] = v
	}
	copyRulesMap(next.AllowRules, c.AllowRules)
	copyRulesMap(next.DenyRules, c.DenyRules)
	copyRulesMap(next.AskRules, c.AskRules)
	return next
}

func copyRulesMap(dst, src map[string][]string) {
	for k, v := range src {
		dst[k] = append([]string{}, v...)
	}
}

func ruleStrings(rules []RuleValue) []string {
	out := make([]string, 0, len(rules))
	for _, rule := range rules {
		rule.ToolName = normalizeLegacyToolName(rule.ToolName)
		out = append(out, RuleValueToString(rule))
	}
	return out
}

func normalizeRuleEntry(entry string) string { return RuleValueToString(ParseRuleValue(entry)) }

func updateList(existing, values []string, operation string, key func(string) string) []string {
	if operation == "replaceRules" {
		existing = nil
	}
	result := make([]string, 0, len(existing)+len(values))
	seen := map[string]bool{}
	if operation == "removeRules" || operation == "removeDirectories" {
		for _, value := range values {
			seen[key(value)] = true
		}
		for _, value := range existing {
			if !seen[key(value)] {
				result = append(result, value)
			}
		}
		return result
	}
	for _, list := range [][]string{existing, values} {
		for _, value := range list {
			if !seen[key(value)] {
				result = append(result, value)
				seen[key(value)] = true
			}
		}
	}
	return result
}
