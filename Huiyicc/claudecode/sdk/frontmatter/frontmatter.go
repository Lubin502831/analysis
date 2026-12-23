// Package frontmatter parses YAML frontmatter from markdown files,
// mirroring src/utils/frontmatterParser.ts.
package frontmatter

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// SplitPathsLimited bounds brace expansion before allocating the Cartesian
// product. Lazy instruction loading must not turn a short paths field into an
// unbounded pattern list.
func SplitPathsLimited(input any, limit int) ([]string, error) {
	if limit <= 0 || limit > 65536 {
		return nil, fmt.Errorf("invalid paths expansion limit")
	}
	var result []string
	work := 0
	var expand func(string, int) error
	expand = func(pattern string, depth int) error {
		work++
		if depth > 32 || work > limit*64 || len(result) >= limit || len(pattern) > 8192 {
			return fmt.Errorf("paths expansion exceeds its resource limit")
		}
		m := braceGroup.FindStringSubmatch(pattern)
		if m == nil {
			if pattern != "" {
				result = append(result, pattern)
			}
			return nil
		}
		for _, alt := range strings.Split(m[2], ",") {
			if err := expand(m[1]+strings.TrimSpace(alt)+m[3], depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	var visit func(any, int) error
	visit = func(value any, depth int) error {
		work++
		if depth > 16 || work > limit*64 {
			return fmt.Errorf("paths nesting or expansion exceeds its resource limit")
		}
		switch v := value.(type) {
		case nil:
			return nil
		case []any:
			for _, item := range v {
				if err := visit(item, depth+1); err != nil {
					return err
				}
			}
		case []string:
			for _, item := range v {
				if err := visit(item, depth+1); err != nil {
					return err
				}
			}
		case string:
			start, braces := 0, 0
			for i, char := range v {
				if char == '{' {
					braces++
				}
				if char == '}' {
					braces--
				}
				if char == ',' && braces == 0 {
					if err := expand(strings.TrimSpace(v[start:i]), 0); err != nil {
						return err
					}
					start = i + 1
				}
			}
			return expand(strings.TrimSpace(v[start:]), 0)
		default:
			return fmt.Errorf("paths must be a string or a list of strings, got %T", value)
		}
		return nil
	}
	if err := visit(input, 0); err != nil {
		return nil, err
	}
	return result, nil
}

var frontmatterRegex = regexp.MustCompile(`(?s)\A---\s*\n(.*?)---\s*\n?`)

var yamlSpecialChars = regexp.MustCompile("[{}\\[\\]*&#!|>%@`]|: ")

var keyValueLine = regexp.MustCompile(`^([a-zA-Z_-]+):\s+(.+)$`)

// Parsed is the result of splitting a markdown document into its frontmatter
// map and body content.
type Parsed struct {
	Frontmatter map[string]any
	Content     string
	Err         error
}

// Parse extracts the leading `---` frontmatter block. Invalid YAML is exposed
// in Err so callers that load instructions can reject invalid conditions.
func Parse(markdown string) Parsed {
	loc := frontmatterRegex.FindStringSubmatchIndex(markdown)
	if loc == nil {
		return Parsed{Frontmatter: map[string]any{}, Content: markdown}
	}
	fmText := markdown[loc[2]:loc[3]]
	content := markdown[loc[1]:]

	fm := map[string]any{}
	var parseErr error
	if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
		if err := yaml.Unmarshal([]byte(quoteProblematicValues(fmText)), &fm); err != nil {
			fm = map[string]any{}
			parseErr = err
		}
	}
	if fm == nil {
		fm = map[string]any{}
	}
	return Parsed{Frontmatter: fm, Content: content, Err: parseErr}
}

// quoteProblematicValues double-quotes values containing YAML indicator
// characters so glob patterns like src/*.{ts,tsx} survive parsing.
func quoteProblematicValues(frontmatterText string) string {
	lines := strings.Split(frontmatterText, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		m := keyValueLine.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		key, value := m[1], m[2]
		if (strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`)) ||
			(strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'")) {
			out = append(out, line)
			continue
		}
		if yamlSpecialChars.MatchString(value) {
			escaped := strings.ReplaceAll(value, `\`, `\\`)
			escaped = strings.ReplaceAll(escaped, `"`, `\"`)
			out = append(out, key+`: "`+escaped+`"`)
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// SplitPaths splits a comma-separated path list while respecting braces and
// expands brace patterns, e.g. "a, src/*.{ts,tsx}" → ["a", "src/*.ts",
// "src/*.tsx"]. A pre-split list is accepted as-is element-wise.
func SplitPaths(input any) []string {
	switch v := input.(type) {
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, SplitPaths(item)...)
		}
		return out
	case []string:
		var out []string
		for _, item := range v {
			out = append(out, SplitPaths(item)...)
		}
		return out
	case string:
		return splitAndExpand(v)
	default:
		return nil
	}
}

func splitAndExpand(input string) []string {
	var parts []string
	var current strings.Builder
	braceDepth := 0
	for _, char := range input {
		switch {
		case char == '{':
			braceDepth++
			current.WriteRune(char)
		case char == '}':
			braceDepth--
			current.WriteRune(char)
		case char == ',' && braceDepth == 0:
			if trimmed := strings.TrimSpace(current.String()); trimmed != "" {
				parts = append(parts, trimmed)
			}
			current.Reset()
		default:
			current.WriteRune(char)
		}
	}
	if trimmed := strings.TrimSpace(current.String()); trimmed != "" {
		parts = append(parts, trimmed)
	}

	var out []string
	for _, part := range parts {
		out = append(out, expandBraces(part)...)
	}
	return out
}

var braceGroup = regexp.MustCompile(`^([^{]*)\{([^}]+)\}(.*)$`)

// expandBraces expands a single brace group recursively, e.g.
// "{a,b}/{c,d}" → ["a/c", "a/d", "b/c", "b/d"].
func expandBraces(pattern string) []string {
	m := braceGroup.FindStringSubmatch(pattern)
	if m == nil {
		return []string{pattern}
	}
	prefix, alternatives, suffix := m[1], m[2], m[3]
	var out []string
	for _, alt := range strings.Split(alternatives, ",") {
		out = append(out, expandBraces(prefix+strings.TrimSpace(alt)+suffix)...)
	}
	return out
}
