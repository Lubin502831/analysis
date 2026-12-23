package llm

import (
	"strings"

	"github.com/Huiyicc/claudecode/sdk/runtimeenv"
)

// ModelAllowed checks availableModels for user-selected models. Nil is
// unrestricted; an explicitly empty list permits only the default selection.
// Family aliases may be narrowed by version entries (modelAllowlist.ts).
func ModelAllowed(model string, available []string, envs ...*runtimeenv.Environment) bool {
	if available == nil {
		return true
	}
	model = strings.ToLower(strings.TrimSpace(model))
	alias := func(name string) bool {
		switch strings.TrimSuffix(name, "[1m]") {
		case "opus", "sonnet", "haiku", "best", "opusplan":
			return true
		}
		return false
	}
	resolved := model
	if alias(model) {
		resolved = strings.ToLower(ParseUserSpecifiedModel(model, envs...))
	}
	entries := make([]string, len(available))
	for i, entry := range available {
		entries[i] = strings.ToLower(strings.TrimSpace(entry))
	}
	family := func(name string) bool { return name == "opus" || name == "sonnet" || name == "haiku" }
	narrowed := func(name string) bool {
		for _, entry := range entries {
			if family(entry) {
				continue
			}
			if index := strings.Index(entry, name); index >= 0 {
				after := index + len(name)
				if after == len(entry) || entry[after] == '-' {
					return true
				}
			}
		}
		return false
	}
	prefixMatches := func(name, prefix string) bool {
		return prefix != "" && strings.HasPrefix(name, prefix) && (len(name) == len(prefix) || name[len(prefix)] == '-')
	}
	for _, entry := range entries {
		if entry == "" {
			continue
		}
		if family(entry) {
			if !narrowed(entry) && (model == entry || strings.Contains(resolved, entry)) {
				return true
			}
			continue
		}
		if model == entry || resolved == entry || alias(entry) && strings.ToLower(ParseUserSpecifiedModel(entry, envs...)) == resolved {
			return true
		}
		if prefixMatches(resolved, entry) || (!strings.HasPrefix(entry, "claude-") && prefixMatches(resolved, "claude-"+entry)) {
			return true
		}
	}
	return false
}
