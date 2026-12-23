package permission

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

const (
	maxUpdates       = 128
	maxUpdateEntries = 500
	maxUpdateString  = 8192
)

// WireSuggestions is shared by SDK prompts and PermissionRequest hooks.
// It preserves absent versus explicitly empty rule content.
func WireSuggestions(updates []Update) []map[string]any {
	var out []map[string]any
	for _, update := range updates {
		switch update.Destination {
		case SourceUser, SourceProject, SourceLocal, SourceSession, SourceCLIArg:
		default:
			continue
		}
		value := map[string]any{"type": update.Type, "destination": update.Destination}
		switch update.Type {
		case "addRules", "replaceRules", "removeRules":
			rules := []map[string]string{}
			for _, rule := range update.Rules {
				raw := map[string]string{"toolName": rule.ToolName}
				if rule.HasContent {
					raw["ruleContent"] = rule.RuleContent
				}
				rules = append(rules, raw)
			}
			value["rules"], value["behavior"] = rules, update.Behavior
		case "setMode":
			value["mode"] = update.Mode
		case "addDirectories", "removeDirectories":
			value["directories"] = append([]string{}, update.Directories...)
		default:
			continue
		}
		out = append(out, value)
	}
	return out
}

// ParseUpdates follows the public discriminated union. Unknown object fields
// are ignored for forward compatibility; required fields never accept null.
// Callers may ignore a malformed batch while retaining its single-use allow.
func ParseUpdates(raw json.RawMessage) ([]Update, error) {
	if len(raw) > 8<<20 {
		return nil, fmt.Errorf("updatedPermissions exceeds 8 MiB")
	}
	var entries []json.RawMessage
	if err := decodeArray(raw, &entries); err != nil {
		return nil, fmt.Errorf("updatedPermissions: %w", err)
	}
	if len(entries) > maxUpdates {
		return nil, fmt.Errorf("updatedPermissions exceeds %d operations", maxUpdates)
	}
	updates := make([]Update, 0, len(entries))
	for i, entry := range entries {
		update, err := parseUpdate(entry)
		if err != nil {
			return nil, fmt.Errorf("updatedPermissions[%d]: %w", i, err)
		}
		updates = append(updates, update)
	}
	return updates, ValidateUpdates(updates)
}

func parseUpdate(raw json.RawMessage) (Update, error) {
	var u Update
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return u, fmt.Errorf("update must be an object")
	}
	if err := decodeString(fields["type"], &u.Type); err != nil {
		return u, fmt.Errorf("type: %w", err)
	}
	if err := decodeString(fields["destination"], &u.Destination); err != nil {
		return u, fmt.Errorf("destination: %w", err)
	}
	switch u.Type {
	case "addRules", "replaceRules", "removeRules":
		if err := decodeString(fields["behavior"], &u.Behavior); err != nil {
			return u, fmt.Errorf("behavior: %w", err)
		}
		var rules []json.RawMessage
		if err := decodeArray(fields["rules"], &rules); err != nil {
			return u, fmt.Errorf("rules: %w", err)
		}
		for _, raw := range rules {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
				return u, fmt.Errorf("rule must be an object")
			}
			var rule RuleValue
			if err := decodeString(fields["toolName"], &rule.ToolName); err != nil {
				return u, fmt.Errorf("toolName: %w", err)
			}
			if content, ok := fields["ruleContent"]; ok {
				rule.HasContent = true
				if err := decodeString(content, &rule.RuleContent); err != nil {
					return u, fmt.Errorf("ruleContent: %w", err)
				}
			}
			u.Rules = append(u.Rules, rule)
		}
	case "setMode":
		if err := decodeString(fields["mode"], &u.Mode); err != nil {
			return u, fmt.Errorf("mode: %w", err)
		}
	case "addDirectories", "removeDirectories":
		var dirs []json.RawMessage
		if err := decodeArray(fields["directories"], &dirs); err != nil {
			return u, fmt.Errorf("directories: %w", err)
		}
		for _, raw := range dirs {
			var dir string
			if err := decodeString(raw, &dir); err != nil {
				return u, fmt.Errorf("directory: %w", err)
			}
			u.Directories = append(u.Directories, dir)
		}
	}
	return u, nil
}

func decodeString(raw json.RawMessage, value *string) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, value) != nil {
		return fmt.Errorf("must be a string")
	}
	return nil
}

func decodeArray(raw json.RawMessage, value any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, value) != nil {
		return fmt.Errorf("must be an array")
	}
	return nil
}

// ValidateUpdates also protects non-wire callers and the settings writer.
func ValidateUpdates(updates []Update) error {
	if len(updates) > maxUpdates {
		return fmt.Errorf("permission update limit reached (%d)", maxUpdates)
	}
	entries := 0
	for _, u := range updates {
		switch u.Destination {
		case SourceUser, SourceProject, SourceLocal, SourceSession, SourceCLIArg:
		default:
			return fmt.Errorf("invalid permission update destination %q", u.Destination)
		}
		switch u.Type {
		case "addRules", "replaceRules", "removeRules":
			if u.Behavior != BehaviorAllow && u.Behavior != BehaviorAsk && u.Behavior != BehaviorDeny {
				return fmt.Errorf("invalid rule behavior %q", u.Behavior)
			}
			for _, rule := range u.Rules {
				// Tool names must round-trip through the settings rule syntax.
				if rule.ToolName == "" || strings.ContainsAny(rule.ToolName, "()\\") || strings.IndexFunc(rule.ToolName, unicode.IsSpace) >= 0 {
					return fmt.Errorf("invalid permission rule tool name")
				}
				if err := validateUpdateString(RuleValueToString(rule)); err != nil {
					return err
				}
			}
			entries += len(u.Rules)
		case "setMode":
			if PermissionModeFromString(u.Mode) != u.Mode {
				return fmt.Errorf("unknown permission mode %q", u.Mode)
			}
		case "addDirectories", "removeDirectories":
			for _, dir := range u.Directories {
				if err := validateUpdateString(dir); err != nil {
					return err
				}
			}
			entries += len(u.Directories)
		default:
			return fmt.Errorf("unknown permission update type %q", u.Type)
		}
	}
	if entries > maxUpdateEntries {
		return fmt.Errorf("permission updates exceed %d rule/directory entries", maxUpdateEntries)
	}
	return nil
}

func validateUpdateString(value string) error {
	if len(value) > maxUpdateString || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return fmt.Errorf("permission entry must contain at most %d bytes and no control characters", maxUpdateString)
	}
	return nil
}
