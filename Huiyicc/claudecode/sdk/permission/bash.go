package permission

import (
	"regexp"
	"strings"
)

const bashToolName = "Bash"

// maxSubcommands caps split fanout before falling back to ask
// (MAX_SUBCOMMANDS_FOR_SECURITY_CHECK).
const maxSubcommands = 50

// maxSuggestedRules caps per-prompt rule suggestions for compounds
// (MAX_SUGGESTED_RULES_FOR_COMPOUND).
const maxSuggestedRules = 5

var controlCharRe = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]`)

// acceptEditsAllowedCommands are auto-allowed filesystem commands in
// acceptEdits mode (ACCEPT_EDITS_ALLOWED_COMMANDS).
var acceptEditsAllowedCommands = map[string]bool{
	"mkdir": true, "touch": true, "rm": true, "rmdir": true, "mv": true,
	"cp": true, "sed": true,
}

// CheckBashCommand is the Bash tool's checkPermissions ladder
// (bashToolHasPermission, public-build path over parser-derived commands).
// isReadOnly runs the tool's read-only classifier on a subcommand text.
func CheckBashCommand(command string, cwd string, c *ToolContext, isReadOnly func(string) bool) Decision {
	parse := ParseBashCommand(command)

	if parse.ParseFailed {
		if early := checkEarlyExitDeny(command, c); early != nil {
			return *early
		}
		return Ask("Command contains malformed syntax that cannot be parsed: " + command)
	}
	if parse.TooComplexReason != "" {
		if early := checkEarlyExitDeny(command, c); early != nil {
			return *early
		}
		return Decision{
			Behavior: BehaviorAsk,
			Reason:   ReasonOther,
			Message:  CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: parse.TooComplexReason}),
		}
	}

	// Security gate: control characters and expansion syntax in unquoted
	// heredoc bodies (bashCommandIsSafe core).
	if controlCharRe.MatchString(command) {
		return Ask("Command contains non-printable control characters that could be used to bypass security checks")
	}
	for _, body := range parse.HeredocBodies {
		if strings.Contains(body, "$") || strings.Contains(body, "`") {
			return Ask("Command substitution in heredoc bodies requires approval")
		}
	}

	// Exact-match rules over the full command.
	exactResult, exactDecided := bashExactMatch(command, c)
	if exactDecided && (exactResult.Behavior == BehaviorDeny || exactResult.Behavior == BehaviorAsk) {
		return exactResult
	}

	// Pipelines: check each segment recursively, then validate the original
	// command's redirects.
	if len(parse.PipeSegments) >= 2 {
		return checkPipeSegments(parse, command, cwd, c, isReadOnly)
	}

	subcommands := filterCdCwdSubcommands(parse.Commands, cwd)
	if len(subcommands) > maxSubcommands {
		return Decision{
			Behavior: BehaviorAsk,
			Reason:   ReasonOther,
			Message:  CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: "Command splits into too many subcommands to safety-check individually"}),
		}
	}

	cdCount := 0
	for _, sub := range subcommands {
		if IsNormalizedCdCommand(sub.Text) {
			cdCount++
		}
	}
	if cdCount > 1 {
		return Decision{
			Behavior: BehaviorAsk,
			Reason:   ReasonOther,
			Message:  CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: "Multiple directory changes in one command require approval for clarity"}),
		}
	}
	compoundHasCd := cdCount > 0
	if compoundHasCd {
		for _, sub := range subcommands {
			if IsNormalizedGitCommand(sub.Text) {
				return Decision{
					Behavior: BehaviorAsk,
					Reason:   ReasonOther,
					Message:  CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: "Compound commands with cd and git require approval to prevent bare repository attacks"}),
				}
			}
		}
	}

	decisions := make([]Decision, len(subcommands))
	for i, sub := range subcommands {
		decisions[i] = bashCheckSubcommand(sub, command, cwd, c, compoundHasCd, isReadOnly)
	}

	for _, decision := range decisions {
		if decision.Behavior == BehaviorDeny {
			return Decision{
				Behavior: BehaviorDeny,
				Message:  "Permission to use Bash with command " + command + " has been denied.",
				Reason:   ReasonSubcommands,
			}
		}
	}

	askSubresult := -1
	nonAllowCount := 0
	for i, decision := range decisions {
		if decision.Behavior != BehaviorAllow {
			nonAllowCount++
			if askSubresult == -1 && decision.Behavior == BehaviorAsk {
				askSubresult = i
			}
		}
	}
	if askSubresult != -1 && nonAllowCount == 1 {
		return decisions[askSubresult]
	}

	if exactDecided && exactResult.Behavior == BehaviorAllow {
		return exactResult
	}

	allAllowed := nonAllowCount == 0
	if allAllowed {
		return Decision{
			Behavior: BehaviorAllow,
			Reason:   ReasonSubcommands,
		}
	}

	// A single subcommand returns its own decision with its message
	// (checkCommandAndSuggestRules single-command path).
	if len(subcommands) == 1 {
		return decisions[0]
	}

	// Collect rule suggestions across non-allow subcommands.
	seen := map[string]bool{}
	var rules []RuleValue
	for i, decision := range decisions {
		if decision.Behavior == BehaviorAllow {
			continue
		}
		suggestions := decision.Suggestions
		if len(suggestions) == 0 && decision.Behavior == BehaviorAsk {
			suggestions = suggestionForExactCommand(bashToolName, subcommands[i].Text)
		}
		for _, update := range suggestions {
			for _, rule := range update.Rules {
				key := RuleValueToString(rule)
				if !seen[key] {
					seen[key] = true
					rules = append(rules, rule)
				}
			}
		}
	}
	decision := Decision{
		Behavior: BehaviorPassthrough,
		Message:  multipleOperationsMessage(subcommands, decisions),
		Reason:   ReasonSubcommands,
	}
	if askSubresult != -1 {
		decision.Behavior = BehaviorAsk
	}
	if len(rules) > 0 {
		if len(rules) > maxSuggestedRules {
			rules = rules[:maxSuggestedRules]
		}
		decision.Suggestions = []Update{{
			Type:        "addRules",
			Destination: SourceLocal,
			Behavior:    BehaviorAllow,
			Rules:       rules,
		}}
	}
	return decision
}

// multipleOperationsMessage renders the compound-command ask message
// (createPermissionRequestMessage subcommandResults branch).
func multipleOperationsMessage(subcommands []SimpleCommand, decisions []Decision) string {
	var needsApproval []string
	for i, decision := range decisions {
		if decision.Behavior == BehaviorAsk || decision.Behavior == BehaviorPassthrough {
			display := subcommands[i].Text
			if stripped := stripOutputRedirectionText(display); stripped != display {
				display = stripped
			}
			needsApproval = append(needsApproval, display)
		}
	}
	if len(needsApproval) == 0 {
		return "This Bash command contains multiple operations that require approval"
	}
	pluralPart := "parts"
	pluralVerb := "require"
	if len(needsApproval) == 1 {
		pluralPart = "part"
		pluralVerb = "requires"
	}
	return "This Bash command contains multiple operations. The following " + pluralPart + " " + pluralVerb + " approval: " + strings.Join(needsApproval, ", ")
}

// checkEarlyExitDeny honors exact and prefix deny/ask rules before a
// too-complex ask (checkEarlyExitDeny).
func checkEarlyExitDeny(command string, c *ToolContext) *Decision {
	exactResult, exactDecided := bashExactMatch(command, c)
	if exactDecided {
		return &exactResult
	}
	if matched := matchingRulesForContent(command, c, BehaviorDeny); len(matched) > 0 {
		rule := matched[0]
		return &Decision{
			Behavior: BehaviorDeny,
			Message:  "Permission to use Bash with command " + command + " has been denied.",
			Reason:   ReasonRule,
			Rule:     &rule,
		}
	}
	return nil
}

// bashExactMatch applies exact-command rules (bashToolCheckExactMatchPermission).
// The second return reports a non-passthrough decision. Allow rules only
// strip SAFE env prefixes (HackerOne #3543050); deny/ask strip all.
func bashExactMatch(command string, c *ToolContext) (Decision, bool) {
	trimmed := strings.TrimSpace(command)
	if deny := matchingRulesForContentMode(trimmed, c, BehaviorDeny, "exact", true, true); len(deny) > 0 {
		rule := deny[0]
		return Decision{
			Behavior: BehaviorDeny,
			Message:  "Permission to use Bash with command " + trimmed + " has been denied.",
			Reason:   ReasonRule,
			Rule:     &rule,
		}, true
	}
	if ask := matchingRulesForContentMode(trimmed, c, BehaviorAsk, "exact", true, true); len(ask) > 0 {
		rule := ask[0]
		return Decision{
			Behavior: BehaviorAsk,
			Message:  CreatePermissionRequestMessage(bashToolName, nil),
			Reason:   ReasonRule,
			Rule:     &rule,
		}, true
	}
	if allow := matchingRulesForContentMode(trimmed, c, BehaviorAllow, "exact", false, true); len(allow) > 0 {
		rule := allow[0]
		return Decision{Behavior: BehaviorAllow, Reason: ReasonRule, Rule: &rule}, true
	}
	return Decision{
		Behavior:    BehaviorAsk,
		Message:     CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: "This command requires approval"}),
		Reason:      ReasonOther,
		Suggestions: suggestionForExactCommand(bashToolName, trimmed),
	}, false
}

// matchingRulesForContent matches rule contents against a command with
// wrapper and env-var stripping (filterRulesByContentsMatchingInput). Mode
// "exact" matches exact rules only; "prefix" also applies prefix/wildcard
// rules. Deny/ask rules strip ALL leading env vars and skip the compound
// guard so they cannot be bypassed; allow rules keep both restrictions.
func matchingRulesForContent(command string, c *ToolContext, behavior string) []Rule {
	skipCompound := behavior == BehaviorDeny || behavior == BehaviorAsk
	return matchingRulesForContentMode(command, c, behavior, "prefix", skipCompound, skipCompound)
}

func matchingRulesForContentMode(command string, c *ToolContext, behavior string, matchMode string, stripAllEnvVars bool, skipCompoundCheck bool) []Rule {
	rules := c.RulesByContent(bashToolName, behavior)
	if len(rules) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(command)
	withoutRedirections := stripOutputRedirectionText(trimmed)

	var candidates []string
	if matchMode == "exact" {
		candidates = []string{trimmed}
		if withoutRedirections != trimmed {
			candidates = append(candidates, withoutRedirections)
		}
	} else {
		candidates = []string{withoutRedirections}
	}
	withWrappers := make([]string, 0, len(candidates)*2)
	for _, cmd := range candidates {
		withWrappers = append(withWrappers, cmd)
		if stripped := StripSafeWrappers(cmd); stripped != cmd {
			withWrappers = append(withWrappers, stripped)
		}
	}
	candidates = withWrappers

	if stripAllEnvVars {
		seen := map[string]bool{}
		for _, cmd := range candidates {
			seen[cmd] = true
		}
		for i := 0; i < len(candidates); i++ {
			for _, variant := range []string{StripAllLeadingEnvVars(candidates[i]), StripSafeWrappers(candidates[i])} {
				if variant != "" && !seen[variant] {
					seen[variant] = true
					candidates = append(candidates, variant)
				}
			}
		}
	}

	compound := !skipCompoundCheck && len(SplitCommand(trimmed)) > 1
	var matched []Rule
	for _, entry := range rules {
		if ruleMatchesCandidates(entry.Content, candidates, matchMode, compound) {
			matched = append(matched, entry.Rule)
		}
	}
	return matched
}

// ruleMatchesCandidates applies one rule content to the candidate commands
// (filterRulesByContentsMatchingInput inner switch).
func ruleMatchesCandidates(content string, candidates []string, matchMode string, compound bool) bool {
	shellRule := ParseShellRule(content)
	for _, cmd := range candidates {
		if cmd == "" {
			continue
		}
		switch shellRule.Type {
		case "exact":
			if shellRule.Command == cmd {
				return true
			}
		case "prefix":
			switch matchMode {
			case "exact":
				if shellRule.Prefix == cmd {
					return true
				}
			case "prefix":
				if compound {
					continue
				}
				if cmd == shellRule.Prefix || strings.HasPrefix(cmd, shellRule.Prefix+" ") {
					return true
				}
				xargs := "xargs " + shellRule.Prefix
				if cmd == xargs || strings.HasPrefix(cmd, xargs+" ") {
					return true
				}
			}
		case "wildcard":
			if matchMode == "exact" {
				continue
			}
			if compound {
				continue
			}
			if MatchWildcardPattern(shellRule.Pattern, cmd) {
				return true
			}
		}
	}
	return false
}

// stripOutputRedirectionText removes trailing static output redirections
// from a command text for rule matching (extractOutputRedirections +
// splitCommand redirection stripping).
func stripOutputRedirectionText(command string) string {
	parse := ParseBashCommand(command)
	if parse.ParseFailed || len(parse.Commands) != 1 {
		return command
	}
	cmd := parse.Commands[0]
	if len(cmd.RedirectSpans) == 0 {
		return command
	}
	end := len(command)
	for i := len(cmd.RedirectSpans) - 1; i >= 0; i-- {
		span := cmd.RedirectSpans[i]
		if !span.Output || span.End > end || span.Start < 0 {
			continue
		}
		if span.End == end {
			end = span.Start
		}
	}
	return strings.TrimSpace(command[:end])
}

// filterCdCwdSubcommands drops `cd ${cwd}` prefixes the model prepends,
// in both native and POSIX path forms on Windows
// (filterCdCwdSubcommands).
func filterCdCwdSubcommands(commands []SimpleCommand, cwd string) []SimpleCommand {
	cwdMingw := strings.ReplaceAll(cwd, "\\", "/")
	var out []SimpleCommand
	for _, cmd := range commands {
		if cmd.Text == "cd "+cwd || cmd.Text == "cd "+cwdMingw {
			continue
		}
		out = append(out, cmd)
	}
	return out
}

// bashCheckSubcommand runs the per-subcommand ladder
// (bashToolCheckPermission).
func bashCheckSubcommand(sub SimpleCommand, fullCommand string, cwd string, c *ToolContext, compoundHasCd bool, isReadOnly func(string) bool) Decision {
	command := sub.Text

	if deny := matchingRulesForContentMode(command, c, BehaviorDeny, "prefix", true, true); len(deny) > 0 {
		rule := deny[0]
		return Decision{
			Behavior: BehaviorDeny,
			Message:  "Permission to use Bash with command " + fullCommand + " has been denied.",
			Reason:   ReasonRule,
			Rule:     &rule,
		}
	}
	if ask := matchingRulesForContentMode(command, c, BehaviorAsk, "prefix", true, true); len(ask) > 0 {
		rule := ask[0]
		return Decision{
			Behavior: BehaviorAsk,
			Message:  CreatePermissionRequestMessage(bashToolName, nil),
			Reason:   ReasonRule,
			Rule:     &rule,
		}
	}

	var redirects []BashRedirect
	redirects = append(redirects, sub.Redirects...)
	if result := checkPathConstraints(command, cwd, c, compoundHasCd, redirects, nil); result.Behavior != BehaviorPassthrough {
		return result
	}

	if allow := matchingRulesForContentMode(command, c, BehaviorAllow, "exact", false, true); len(allow) > 0 {
		rule := allow[0]
		return Decision{Behavior: BehaviorAllow, Reason: ReasonRule, Rule: &rule}
	}
	if allow := matchingRulesForContentMode(command, c, BehaviorAllow, "prefix", false, false); len(allow) > 0 {
		rule := allow[0]
		return Decision{Behavior: BehaviorAllow, Reason: ReasonRule, Rule: &rule}
	}

	// Dangerous sed operations (e/w commands) are blocked in every mode
	// before the mode auto-allow (checkSedConstraints).
	if sed := checkSedConstraints(command, c); sed.Behavior != BehaviorPassthrough {
		return sed
	}

	// acceptEdits mode auto-allows filesystem commands
	// (checkPermissionMode).
	if c.CurrentMode() == ModeAcceptEdits {
		tokens := strings.Fields(StripSafeWrappers(command))
		if len(tokens) > 0 && acceptEditsAllowedCommands[tokens[0]] {
			return Decision{Behavior: BehaviorAllow, Reason: ReasonMode}
		}
	}

	if isReadOnly != nil && isReadOnly(command) {
		return Decision{Behavior: BehaviorAllow, Reason: ReasonOther}
	}

	result := Decision{
		Behavior:    BehaviorPassthrough,
		Message:     CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: "This command requires approval"}),
		Reason:      ReasonOther,
		Suggestions: suggestionForExactCommand(bashToolName, command),
	}
	return result
}

// checkPipeSegments validates pipeline segments recursively
// (segmentedCommandPermissionResult).
func checkPipeSegments(parse *BashParse, command string, cwd string, c *ToolContext, isReadOnly func(string) bool) Decision {
	segments := parse.PipeSegments

	segmentCdCount := 0
	for _, segment := range segments {
		if IsNormalizedCdCommand(strings.TrimSpace(segment)) {
			segmentCdCount++
		}
	}
	if segmentCdCount > 1 {
		return Decision{
			Behavior: BehaviorAsk,
			Reason:   ReasonOther,
			Message:  CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: "Multiple directory changes in one command require approval for clarity"}),
		}
	}
	subHasCd := false
	subHasGit := false
	for _, segment := range segments {
		for _, sub := range SplitCommand(segment) {
			sub = strings.TrimSpace(sub)
			if IsNormalizedCdCommand(sub) {
				subHasCd = true
			}
			if IsNormalizedGitCommand(sub) {
				subHasGit = true
			}
		}
	}
	if subHasCd && subHasGit {
		return Decision{
			Behavior: BehaviorAsk,
			Reason:   ReasonOther,
			Message:  CreatePermissionRequestMessage(bashToolName, &Decision{Reason: ReasonOther, Message: "Compound commands with cd and git require approval to prevent bare repository attacks"}),
		}
	}

	results := make([]Decision, len(segments))
	for i, segment := range segments {
		results[i] = CheckBashCommand(segment, cwd, c, isReadOnly)
	}
	for _, result := range results {
		if result.Behavior == BehaviorDeny {
			return Decision{
				Behavior: BehaviorDeny,
				Message:  result.Message,
				Reason:   ReasonSubcommands,
			}
		}
	}
	allAllowed := true
	for _, result := range results {
		if result.Behavior != BehaviorAllow {
			allAllowed = false
		}
	}
	if allAllowed {
		if redirects := allRedirects(parse); len(redirects) > 0 {
			if result := validateOutputRedirections(redirects, cwd, c, commandHasAnyCd(command)); result.Behavior != BehaviorPassthrough {
				return result
			}
		}
		return Decision{Behavior: BehaviorAllow, Reason: ReasonSubcommands}
	}
	var suggestions []Update
	for _, result := range results {
		if result.Behavior != BehaviorAllow {
			suggestions = append(suggestions, result.Suggestions...)
		}
	}
	decision := Decision{
		Behavior: BehaviorAsk,
		Message:  CreatePermissionRequestMessage(bashToolName, nil),
		Reason:   ReasonSubcommands,
	}
	if len(suggestions) > 0 {
		decision.Suggestions = suggestions
	}
	return decision
}

func allRedirects(parse *BashParse) []BashRedirect {
	var out []BashRedirect
	for _, cmd := range parse.Commands {
		out = append(out, cmd.Redirects...)
	}
	return out
}

// commandHasAnyCd reports any cd in the compound command
// (commandHasAnyCd).
func commandHasAnyCd(command string) bool {
	for _, sub := range SplitCommand(command) {
		if IsNormalizedCdCommand(strings.TrimSpace(sub)) {
			return true
		}
	}
	return false
}

// CreatePermissionRequestMessage builds the permission prompt message
// (createPermissionRequestMessage, public subset).
func CreatePermissionRequestMessage(toolName string, decision *Decision) string {
	if decision != nil {
		switch decision.Reason {
		case ReasonRule:
			if decision.Rule != nil {
				ruleString := RuleValueToString(decision.Rule.Value)
				return "Permission rule '" + ruleString + "' from " + decision.Rule.Source + " requires approval for this " + toolName + " command"
			}
		case ReasonSubcommands:
			if decision.Message != "" {
				return decision.Message
			}
		case ReasonOther, ReasonWorkingDir, ReasonSafetyCheck:
			if decision.Message != "" {
				return decision.Message
			}
		}
	}
	return "Claude requested permissions to use " + toolName + ", but you haven't granted it yet."
}
