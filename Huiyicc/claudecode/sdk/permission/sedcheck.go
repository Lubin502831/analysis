package permission

import (
	"regexp"
	"strings"
)

// sedAllowedFlagsPattern1 are flags allowed for line-printing sed
// (isLinePrintingCommand allowedFlags).
var sedAllowedFlagsPattern1 = map[string]bool{
	"-n": true, "--quiet": true, "--silent": true, "-E": true,
	"--regexp-extended": true, "-r": true, "-z": true,
	"--zero-terminated": true, "--posix": true,
}

// sedValidateFlags reports whether every flag is in the allowlist
// (validateFlagsAgainstAllowlist: long flags match exactly, short flags may
// combine allowed letters).
func sedValidateFlags(flags []string, allowed map[string]bool) bool {
	for _, flag := range flags {
		if allowed[flag] {
			continue
		}
		if strings.HasPrefix(flag, "--") {
			return false
		}
		for i := 0; i < len(flag); i++ {
			letter := "-" + string(flag[i])
			if !allowed[letter] {
				return false
			}
		}
	}
	return true
}

var sedPrintCmdRe = regexp.MustCompile(`^(\d+|\d+,\d+)?p$`)
var sedSubstStartRe = regexp.MustCompile(`^s/(.*)$`)
var sedSubstFlagsRe = regexp.MustCompile(`^[gpimIM]*[1-9]?[gpimIM]*$`)

// sedArgs splits a sed command into flags, expressions, and the raw
// argument list (extractSedExpressions + flag collection). The second
// return is false for dangerous flag combinations or parse failures.
func sedArgs(command string) (flags []string, expressions []string, ok bool) {
	trimmed := strings.TrimSpace(command)
	if trimmed != "sed" && !strings.HasPrefix(trimmed, "sed ") {
		return nil, nil, false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "sed"))
	// Dangerous fused flag combinations (-ew, -we, ...).
	if sedFusedFlagRe.MatchString(rest) {
		return nil, nil, false
	}
	args := splitArgv(rest)
	if args == nil {
		return nil, nil, false
	}
	foundEFlag := false
	foundExpression := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") && arg != "--" && arg != "" {
			flags = append(flags, arg)
			switch {
			case arg == "-e" || arg == "--expression":
				if i+1 < len(args) {
					foundEFlag = true
					expressions = append(expressions, args[i+1])
					i++
				}
			case strings.HasPrefix(arg, "--expression="):
				foundEFlag = true
				expressions = append(expressions, strings.TrimPrefix(arg, "--expression="))
			case strings.HasPrefix(arg, "-e="):
				foundEFlag = true
				expressions = append(expressions, strings.TrimPrefix(arg, "-e="))
			}
			continue
		}
		if !foundEFlag && !foundExpression {
			expressions = append(expressions, arg)
			foundExpression = true
			continue
		}
	}
	return flags, expressions, true
}

var sedFusedFlagRe = regexp.MustCompile(`-e[wWe]|-w[eE]`)

// sedHasFileArgs reports file operands beyond the expression
// (hasFileArgs).
func sedHasFileArgs(command string) bool {
	_, _, ok := sedArgs(command)
	if !ok {
		return true
	}
	trimmed := strings.TrimSpace(command)
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "sed"))
	args := splitArgv(rest)
	if args == nil {
		return true
	}
	argCount := 0
	hasEFlag := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "" {
			continue
		}
		if arg == "-e" || arg == "--expression" {
			hasEFlag = true
			i++
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		argCount++
		if hasEFlag || argCount > 1 {
			return true
		}
	}
	return false
}

// sedIsLinePrinting matches -n with only print expressions
// (isLinePrintingCommand).
func sedIsLinePrinting(command string, expressions []string) bool {
	flags, _, ok := sedArgs(command)
	if !ok {
		return false
	}
	if !sedValidateFlags(flags, sedAllowedFlagsPattern1) {
		return false
	}
	hasN := false
	for _, flag := range flags {
		if flag == "-n" || flag == "--quiet" || flag == "--silent" {
			hasN = true
			break
		}
		if strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && strings.Contains(flag, "n") {
			hasN = true
			break
		}
	}
	if !hasN || len(expressions) == 0 {
		return false
	}
	for _, expr := range expressions {
		for _, part := range strings.Split(expr, ";") {
			if !sedPrintCmdRe.MatchString(strings.TrimSpace(part)) {
				return false
			}
		}
	}
	return true
}

// sedIsSubstitution matches one s/pattern/replacement/flags expression
// (isSubstitutionCommand).
func sedIsSubstitution(command string, expressions []string, hasFileArgs bool, allowFileWrites bool) bool {
	if !allowFileWrites && hasFileArgs {
		return false
	}
	flags, _, ok := sedArgs(command)
	if !ok {
		return false
	}
	allowed := map[string]bool{"-E": true, "--regexp-extended": true, "-r": true, "--posix": true}
	if allowFileWrites {
		allowed["-i"] = true
		allowed["--in-place"] = true
	}
	if !sedValidateFlags(flags, allowed) {
		return false
	}
	if len(expressions) != 1 {
		return false
	}
	expr := strings.TrimSpace(expressions[0])
	match := sedSubstStartRe.FindStringSubmatch(expr)
	if match == nil {
		return false
	}
	rest := match[1]
	delimiters := 0
	lastDelimiter := -1
	for i := 0; i < len(rest); i++ {
		if rest[i] == '\\' {
			i++
			continue
		}
		if rest[i] == '/' {
			delimiters++
			lastDelimiter = i
		}
	}
	if delimiters != 2 {
		return false
	}
	return sedSubstFlagsRe.MatchString(rest[lastDelimiter+1:])
}

// sedDangerousRegexes is the conservative denylist
// (containsDangerousOperations).
var sedDangerousRegexes = []*regexp.Regexp{
	regexp.MustCompile(`[^\x01-\x7F]`),
	regexp.MustCompile(`^[!]`),
	regexp.MustCompile(`[/\d$]!`),
	regexp.MustCompile(`\d\s*~\s*\d|,\s*~\s*\d|\$\s*~\s*\d`),
	regexp.MustCompile(`^,`),
	regexp.MustCompile(`,\s*[+-]`),
	regexp.MustCompile(`s\\/`),
	regexp.MustCompile(`\\[|#%@]`),
	regexp.MustCompile(`\\\/.*[wW]`),
	regexp.MustCompile(`/[^/]*\s+[wWeE]`),
	regexp.MustCompile(`\n`),
}

// sedCommandIsAllowedByAllowlist gates sed commands in every mode
// (sedCommandIsAllowedByAllowlist).
func sedCommandIsAllowedByAllowlist(command string, allowFileWrites bool) bool {
	_, expressions, ok := sedArgs(command)
	if !ok {
		return false
	}
	hasFiles := sedHasFileArgs(command)
	isPattern1 := false
	if !allowFileWrites {
		isPattern1 = sedIsLinePrinting(command, expressions)
	}
	isPattern2 := sedIsSubstitution(command, expressions, hasFiles, allowFileWrites)
	if !isPattern1 && !isPattern2 {
		return false
	}
	if isPattern2 {
		for _, expr := range expressions {
			if strings.Contains(expr, ";") {
				return false
			}
		}
	}
	for _, expr := range expressions {
		if sedContainsDangerousOperations(expr) {
			return false
		}
	}
	return true
}

func sedContainsDangerousOperations(expression string) bool {
	cmd := strings.TrimSpace(expression)
	if cmd == "" {
		return false
	}
	for _, re := range sedDangerousRegexes {
		if re.MatchString(cmd) {
			return true
		}
	}
	// Curly braces (blocks).
	if strings.ContainsAny(cmd, "{}") {
		return true
	}
	// Comments: # not immediately after the s command.
	if idx := strings.Index(cmd, "#"); idx != -1 && !(idx > 0 && cmd[idx-1] == 's') {
		return true
	}
	// s command ending with dangerous flag chars must be a well-formed
	// substitution with clean flags.
	if len(cmd) >= 2 && cmd[0] == 's' && sedDangerousTailRe.MatchString(cmd) {
		parts, ok := sedSubstitutionParts(cmd)
		if !ok || strings.ContainsAny(parts[2], "wWeE") {
			return true
		}
	}
	// w/W write commands.
	if sedWriteCmdRe.MatchString(cmd) {
		return true
	}
	// e execute commands.
	if sedExecCmdRe.MatchString(cmd) {
		return true
	}
	// Substitution flags containing w or e.
	if parts, ok := sedSubstitutionParts(cmd); ok && strings.ContainsAny(parts[2], "wWeE") {
		return true
	}
	// y command followed by any dangerous letter anywhere.
	if sedYCmdRe.MatchString(cmd) {
		if sedYDangerousRe.MatchString(cmd) {
			return true
		}
	}
	return false
}

// sedSubstitutionParts splits "s<d>pattern<d>replacement<d>flags" by its
// delimiter, honoring backslash escapes (manual parse because RE2 lacks
// backreferences). Returns pattern, replacement, flags.
func sedSubstitutionParts(cmd string) ([3]string, bool) {
	var out [3]string
	if len(cmd) < 2 || cmd[0] != 's' {
		return out, false
	}
	delim := cmd[1]
	if delim == '\\' || delim == '\n' {
		return out, false
	}
	field := 0
	var current strings.Builder
	rest := cmd[2:]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '\\' && i+1 < len(rest) {
			current.WriteByte(rest[i])
			current.WriteByte(rest[i+1])
			i++
			continue
		}
		if rest[i] == delim {
			out[field] = current.String()
			current.Reset()
			field++
			if field > 2 {
				return out, false
			}
			continue
		}
		current.WriteByte(rest[i])
	}
	if field != 2 {
		return out, false
	}
	out[2] = current.String()
	return out, true
}

var sedDangerousTailRe = regexp.MustCompile(`[wWeE]$`)
var sedWriteCmdRe = regexp.MustCompile(`^([wW]|\d+\s*[wW]|\$\s*[wW]|/[^/]*/[IMim]*\s*[wW]|\d+,\d+\s*[wW]|\d+,\$\s*[wW]|/[^/]*/[IMim]*,/[^/]*/[IMim]*\s*[wW])\s*\S+`)
var sedExecCmdRe = regexp.MustCompile(`^(e|\d+\s*e|\$\s*e|/[^/]*/[IMim]*\s*e|\d+,\d+\s*e|\d+,\$\s*e|/[^/]*/[IMim]*,/[^/]*/[IMim]*\s*e)`)
var sedYCmdRe = regexp.MustCompile(`y([^\\\n])`)
var sedYDangerousRe = regexp.MustCompile(`[wWeE]`)

// checkSedConstraints blocks dangerous sed operations in every mode
// (checkSedConstraints).
func checkSedConstraints(command string, c *ToolContext) Decision {
	for _, sub := range SplitCommand(command) {
		trimmed := strings.TrimSpace(sub)
		base := strings.Fields(trimmed)
		if len(base) == 0 || base[0] != "sed" {
			continue
		}
		if !sedCommandIsAllowedByAllowlist(trimmed, c.CurrentMode() == ModeAcceptEdits) {
			return Decision{
				Behavior: BehaviorAsk,
				Message:  "sed command requires approval (contains potentially dangerous operations)",
				Reason:   ReasonOther,
			}
		}
	}
	return Passthrough("No dangerous sed operations detected")
}
