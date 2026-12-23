// Package config resolves configuration paths and loads settings and memory
// files, mirroring src/utils/envUtils.ts, src/utils/env.ts and
// src/utils/settings/.
package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// HomeDir returns the user home directory.
func HomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return home
}

// ConfigDir returns CLAUDE_CONFIG_DIR or ~/.claude.
func ConfigDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(HomeDir(), ".claude")
}

// GlobalClaudeFile returns ~/.claude.json (or the legacy
// $CLAUDE_CONFIG_DIR/.config.json when present).
func GlobalClaudeFile() string {
	configDir := ConfigDir()
	legacy := filepath.Join(configDir, ".config.json")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	base := os.Getenv("CLAUDE_CONFIG_DIR")
	if base == "" {
		base = HomeDir()
	}
	return filepath.Join(base, ".claude.json")
}

// ManagedDir returns the enterprise managed-settings directory per platform
// (src/utils/settings/managedPath.ts).
func ManagedDir() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode"
	case "windows":
		return `C:\Program Files\ClaudeCode`
	default:
		return "/etc/claude-code"
	}
}

// UserSettingsPath returns the user-scope settings file path.
func UserSettingsPath() string {
	return filepath.Join(ConfigDir(), "settings.json")
}

// ProjectSettingsPath returns the project-scope settings file path under
// cwd.
func ProjectSettingsPath(cwd string) string {
	return filepath.Join(cwd, ".claude", "settings.json")
}

// LocalSettingsPath returns the gitignored project-local settings file path
// under cwd.
func LocalSettingsPath(cwd string) string {
	return filepath.Join(cwd, ".claude", "settings.local.json")
}

// ManagedSettingsPath returns the managed settings file path.
func ManagedSettingsPath() string {
	return filepath.Join(ManagedDir(), "managed-settings.json")
}

// ManagedSettingsDropInDir returns the drop-in directory merged
// alphabetically on top of managed-settings.json.
func ManagedSettingsDropInDir() string {
	return filepath.Join(ManagedDir(), "managed-settings.d")
}

// UserMemoryPath returns ~/.claude/CLAUDE.md.
func UserMemoryPath() string {
	return filepath.Join(ConfigDir(), "CLAUDE.md")
}

// UserRulesDir returns ~/.claude/rules.
func UserRulesDir() string {
	return filepath.Join(ConfigDir(), "rules")
}

// ManagedMemoryPath returns the managed CLAUDE.md path.
func ManagedMemoryPath() string {
	return filepath.Join(ManagedDir(), "CLAUDE.md")
}

// ManagedRulesDir returns the managed rules directory.
func ManagedRulesDir() string {
	return filepath.Join(ManagedDir(), ".claude", "rules")
}

// IsEnvTruthy reports whether an environment variable holds one of the
// truthy spellings 1/true/yes/on (src/utils/envUtils.ts).
func IsEnvTruthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
