package permission

import (
	"path"
	"strings"
)

// gitignorePattern is one compiled gitignore pattern line.
type gitignorePattern struct {
	negated    bool
	dirOnly    bool
	anchored   bool
	segments   []string
	rawPattern string
}

// CompileGitignore parses one gitignore pattern (ignore().add semantics).
func CompileGitignore(pattern string) *gitignorePattern {
	p := &gitignorePattern{rawPattern: pattern}
	s := pattern
	if strings.HasPrefix(s, "!") {
		p.negated = true
		s = s[1:]
	}
	// Trailing spaces are stripped unless escaped; leading spaces are kept.
	for strings.HasSuffix(s, " ") && !isEscapedAt(s, len(s)-1) {
		s = s[:len(s)-1]
	}
	if s == "" {
		return nil
	}
	if strings.HasSuffix(s, "/") {
		p.dirOnly = true
		s = strings.TrimSuffix(s, "/")
	}
	if s == "" {
		return nil
	}
	if strings.Contains(s, "/") {
		p.anchored = true
		s = strings.TrimPrefix(s, "/")
	}
	p.segments = strings.Split(s, "/")
	return p
}

// matchSegments matches a complete path. Ancestor-directory propagation is
// handled by Match, including gitignore's parent-exclusion negation rule.
func matchSegments(segments []string, parts []string) bool {
	type position struct{ pattern, path int }
	cache := map[position]bool{}
	var match func(int, int) bool
	match = func(pi, ti int) bool {
		key := position{pi, ti}
		if value, ok := cache[key]; ok {
			return value
		}
		var value bool
		switch {
		case pi == len(segments):
			value = ti == len(parts)
		case segments[pi] == "**":
			if pi == len(segments)-1 {
				// A trailing /** matches descendants, not the directory itself.
				value = ti < len(parts)
			} else {
				value = match(pi+1, ti) || (ti < len(parts) && match(pi, ti+1))
			}
		case ti < len(parts) && globMatchSegment(segments[pi], parts[ti]):
			value = match(pi+1, ti+1)
		}
		cache[key] = value
		return value
	}
	return match(0, 0)
}

// globMatchSegment matches one path segment: * and ? wildcards, character
// classes; no cross-segment matching.
func globMatchSegment(pattern, s string) bool {
	patternRunes, inputRunes := []rune(pattern), []rune(s)
	pi, si := 0, 0
	starPat, starStr := -1, 0
	for si < len(inputRunes) {
		if pi < len(patternRunes) {
			switch patternRunes[pi] {
			case '*':
				starPat, starStr = pi, si
				pi++
				continue
			case '?':
				pi++
				si++
				continue
			case '[':
				end := pi + 1
				for end < len(patternRunes) && patternRunes[end] != ']' {
					end++
				}
				if end < len(patternRunes) {
					if classMatch(patternRunes[pi+1:end], inputRunes[si]) {
						pi = end + 1
						si++
						continue
					}
				} else if inputRunes[si] == '[' {
					pi++
					si++
					continue
				}
			default:
				if patternRunes[pi] == '\\' && pi+1 < len(patternRunes) {
					if patternRunes[pi+1] == inputRunes[si] {
						pi += 2
						si++
						continue
					}
				} else if patternRunes[pi] == inputRunes[si] {
					pi++
					si++
					continue
				}
			}
		}
		if starPat >= 0 {
			starStr++
			si = starStr
			pi = starPat + 1
			continue
		}
		return false
	}
	for pi < len(patternRunes) && patternRunes[pi] == '*' {
		pi++
	}
	return pi == len(patternRunes)
}

func classMatch(class []rune, c rune) bool {
	negate := false
	if len(class) > 0 && (class[0] == '!' || class[0] == '^') {
		negate = true
		class = class[1:]
	}
	matched := false
	for i := 0; i < len(class); i++ {
		if i+2 < len(class) && class[i+1] == '-' {
			if c >= class[i] && c <= class[i+2] {
				matched = true
			}
			i += 2
			continue
		}
		if class[i] == c {
			matched = true
		}
	}
	return matched != negate
}

// GitignoreMatcher evaluates ordered patterns and propagates excluded parent
// directories. A negated child cannot re-include an excluded parent.
type GitignoreMatcher struct {
	patterns []*gitignorePattern
}

// NewGitignoreMatcher compiles pattern lines, skipping blanks and comments.
func NewGitignoreMatcher(patterns []string) *GitignoreMatcher {
	m := &GitignoreMatcher{}
	for _, line := range patterns {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if compiled := CompileGitignore(line); compiled != nil {
			m.patterns = append(m.patterns, compiled)
		}
	}
	return m
}

// Patterns returns the raw pattern lines in compile order.
func (m *GitignoreMatcher) Patterns() []string {
	out := make([]string, 0, len(m.patterns))
	for _, pattern := range m.patterns {
		out = append(out, pattern.rawPattern)
	}
	return out
}

// Match reports whether path (POSIX-style, relative to the pattern root) is
// ignored and returns the winning pattern's index, or -1 when not ignored
// (ig.test().ignored + igResult.rule).
func (m *GitignoreMatcher) Match(p string) (bool, int) {
	p = strings.TrimPrefix(p, "./")
	if p == "" {
		return false, -1
	}
	isDir := strings.HasSuffix(p, "/")
	p = strings.TrimSuffix(p, "/")
	parts := strings.Split(p, "/")
	winner := -1
	ignored := false
	for end := 1; end <= len(parts); end++ {
		winner, ignored = -1, false
		for idx, pattern := range m.patterns {
			if pattern.matches(parts[:end], end < len(parts) || isDir) {
				winner = idx
				ignored = !pattern.negated
			}
		}
		if ignored {
			return true, winner
		}
	}
	return ignored && winner >= 0, winner
}

func (p *gitignorePattern) matches(parts []string, isDir bool) bool {
	if p.dirOnly && !isDir {
		return false
	}
	if p.anchored {
		return matchSegments(p.segments, parts)
	}
	return matchFromAnywhere(p, parts)
}

// matchFromAnywhere tries the pattern against every trailing sub-path
// (unanchored patterns match at any depth).
func matchFromAnywhere(p *gitignorePattern, parts []string) bool {
	for start := 0; start < len(parts); start++ {
		if matchSegments(p.segments, parts[start:]) {
			return true
		}
	}
	return false
}

// normalizeSlashPath converts a path to forward slashes for pattern matching
// (toPosixPath).
func normalizeSlashPath(p string) string {
	return strings.ReplaceAll(p, "\\", "/")
}

// dirOf returns the POSIX directory portion of a path.
func dirOf(p string) string {
	p = normalizeSlashPath(p)
	dir := path.Dir(p)
	if dir == "." && !strings.HasPrefix(p, ".") {
		return ""
	}
	return dir
}
