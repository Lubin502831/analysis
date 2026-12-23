package permission

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// SimpleCommand is one atomic shell command extracted from a compound
// command (SimpleCommand in ast.ts).
type SimpleCommand struct {
	// Text is the command's source span; heredoc bodies are excluded.
	Text string
	// TextStart/TextEnd bound the raw-command span covered by Text.
	TextStart, TextEnd int
	// RedirectSpans bound output-redirect spans within Text for stripping
	// during rule matching.
	RedirectSpans []RedirectSpan
	// Argv holds resolved arguments; simple expansions keep their literal
	// text ("$VAR"), mirroring the shell-quote env callback.
	Argv []string
	// Assigns are leading VAR=value assignments.
	Assigns []string
	// Redirects are the command's redirections.
	Redirects []BashRedirect
}

// RedirectSpan bounds one redirect inside the raw command.
type RedirectSpan struct {
	Start, End int
	Output     bool
}

// BashRedirect is one shell redirection with a normalized output operator.
type BashRedirect struct {
	// Op is ">" or ">>" for output redirections, "" for input forms.
	Op string
	// Target is the resolved target text.
	Target string
	// TargetComplex marks expansion syntax in the target.
	TargetComplex bool
	// Heredoc marks a heredoc redirect.
	Heredoc bool
	// HeredocQuoted marks a heredoc whose body is literal text.
	HeredocQuoted bool
	// HeredocBody carries the extracted body for dangerous-syntax scans.
	HeredocBody string
}

// BashParse is the analysis result of one command string.
type BashParse struct {
	// Commands are the flattened simple commands in execution order.
	Commands []SimpleCommand
	// PipeSegments holds top-level pipeline segment texts; nil when the
	// command has no pipeline.
	PipeSegments []string
	// ParseFailed reports unparseable input.
	ParseFailed bool
	// TooComplexReason is set when the command uses structures that cannot
	// be statically analyzed (subshells, command substitution, loops...).
	TooComplexReason string
	// HasUnquotedHeredoc marks heredoc bodies subject to shell expansion.
	HasUnquotedHeredoc bool
	// HeredocBodies collects unquoted heredoc bodies for dangerous-syntax
	// scans.
	HeredocBodies []string
}

// srcText maps parse positions onto the raw command string.
type srcText struct{ s string }

func (ss srcText) span(a, b syntax.Pos) string {
	start, end := int(a.Offset()), int(b.Offset())
	if start < 0 || end > len(ss.s) || start > end {
		return ""
	}
	return ss.s[start:end]
}

// ParseBashCommand tokenizes a command into simple commands, pipeline
// segments, and complexity flags.
func ParseBashCommand(command string) *BashParse {
	result := &BashParse{}
	// syntax.Parser keeps mutable parse state and cannot be shared by tools.
	bashParser := syntax.NewParser(syntax.Variant(syntax.LangBash))
	file, err := bashParser.Parse(strings.NewReader(command), "")
	if err != nil {
		result.ParseFailed = true
		return result
	}
	src := srcText{command}
	for _, stmt := range file.Stmts {
		result.walkStmt(stmt, src, true)
		if result.TooComplexReason != "" {
			return result
		}
	}
	return result
}

// walkStmt flattens one statement into simple commands. topLevel marks
// pipeline boundaries eligible for PipeSegments.
func (p *BashParse) walkStmt(stmt *syntax.Stmt, src srcText, topLevel bool) {
	if p.TooComplexReason != "" {
		return
	}
	if stmt.Negated {
		p.walkStmt(&syntax.Stmt{Cmd: stmt.Cmd, Position: stmt.Cmd.Pos(), Redirs: stmt.Redirs}, src, false)
		return
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		p.collectCall(stmt, cmd, src)
	case *syntax.BinaryCmd:
		switch cmd.Op {
		case syntax.AndStmt, syntax.OrStmt:
			p.walkStmt(cmd.X, src, false)
			p.walkStmt(cmd.Y, src, false)
		case syntax.Pipe, syntax.PipeAll:
			if topLevel {
				p.PipeSegments = append(p.PipeSegments,
					p.stmtText(cmd.X, src), p.stmtText(cmd.Y, src))
			}
			p.walkStmt(cmd.X, src, false)
			p.walkStmt(cmd.Y, src, false)
		}
	case *syntax.Subshell:
		p.tooComplex("Contains subshell")
	case *syntax.Block:
		p.tooComplex("Contains command group")
	case *syntax.IfClause, *syntax.WhileClause, *syntax.ForClause,
		*syntax.CaseClause, *syntax.FuncDecl, *syntax.ArithmCmd,
		*syntax.TestClause, *syntax.CoprocClause, *syntax.LetClause:
		p.tooComplex("Contains shell control structure")
	case *syntax.DeclClause:
		// declare/local/export assignments parse as declarations; treat as
		// simple calls over their literal source spans.
		simple := SimpleCommand{Text: p.stmtText(stmt, src)}
		for _, assign := range cmd.Args {
			simple.Argv = append(simple.Argv, strings.TrimSpace(src.span(assign.Pos(), assign.End())))
		}
		for _, redir := range stmt.Redirs {
			p.collectRedirect(redir, &simple)
		}
		p.Commands = append(p.Commands, simple)
	case *syntax.TimeClause:
		p.walkStmt(cmd.Stmt, src, false)
	default:
		p.tooComplex("Unhandled shell construct")
	}
}

func (p *BashParse) tooComplex(reason string) {
	if p.TooComplexReason == "" {
		p.TooComplexReason = reason
	}
}

// stmtText returns the trimmed source span of a statement, excluding
// heredoc bodies.
func (p *BashParse) stmtText(stmt *syntax.Stmt, src srcText) string {
	if stmt == nil || stmt.Cmd == nil {
		return ""
	}
	text := strings.TrimSpace(src.span(stmt.Cmd.Pos(), stmt.Cmd.End()))
	for _, redir := range stmt.Redirs {
		end := redir.End()
		if redir.Hdoc != nil {
			// Keep the operator and delimiter, drop the body and its
			// closing line.
			end = redir.Word.End()
		}
		redirText := strings.TrimSpace(src.span(redir.Pos(), end))
		if redirText != "" {
			text += " " + redirText
		}
	}
	return strings.TrimSpace(text)
}

func (p *BashParse) collectCall(stmt *syntax.Stmt, call *syntax.CallExpr, src srcText) {
	cmd := SimpleCommand{Text: p.stmtText(stmt, src)}
	tooComplex := false
	for _, assign := range call.Assigns {
		cmd.Assigns = append(cmd.Assigns, src.span(assign.Pos(), assign.End()))
	}
	for _, arg := range call.Args {
		text, ok := wordToArg(arg)
		if !ok {
			tooComplex = true
			break
		}
		cmd.Argv = append(cmd.Argv, text)
	}
	if !tooComplex {
		for _, redir := range stmt.Redirs {
			p.collectRedirect(redir, &cmd)
		}
	}
	if tooComplex {
		p.tooComplex("Contains command substitution")
		return
	}
	cmd.TextStart = int(stmt.Cmd.Pos().Offset())
	cmd.TextEnd = int(stmt.Cmd.End().Offset())
	p.Commands = append(p.Commands, cmd)
}

func (p *BashParse) collectRedirect(redir *syntax.Redirect, cmd *SimpleCommand) {
	out := BashRedirect{}
	target := ""
	targetComplex := false
	if redir.Word != nil {
		var ok bool
		target, ok = wordToArg(redir.Word)
		targetComplex = !ok
	}
	end := redir.End()
	if redir.Hdoc != nil {
		end = redir.Word.End()
	}
	span := RedirectSpan{Start: int(redir.Pos().Offset()), End: int(end.Offset())}
	switch redir.Op {
	case syntax.Hdoc, syntax.DashHdoc:
		out.Heredoc = true
		out.HeredocQuoted = heredocDelimQuoted(redir)
		if redir.Hdoc != nil {
			out.HeredocBody, _ = wordToArg(redir.Hdoc)
		}
		if !out.HeredocQuoted {
			p.HasUnquotedHeredoc = true
			p.HeredocBodies = append(p.HeredocBodies, out.HeredocBody)
		}
	case syntax.RdrOut, syntax.RdrClob, syntax.RdrAll:
		out.Op = ">"
	case syntax.AppOut, syntax.AppAll:
		out.Op = ">>"
	case syntax.DplOut:
		if isAllDigits(target) {
			out.Op = ""
		} else {
			out.Op = ">"
		}
	default:
		out.Op = ""
	}
	out.Target = target
	out.TargetComplex = targetComplex
	span.Output = out.Op != "" || (redir.Op == syntax.DplOut && isAllDigits(target))
	cmd.RedirectSpans = append(cmd.RedirectSpans, span)
	cmd.Redirects = append(cmd.Redirects, out)
}

// heredocDelimQuoted reports a quoted or escaped heredoc delimiter, whose
// body is literal text (extractHeredocs quotedOnly semantics).
func heredocDelimQuoted(redir *syntax.Redirect) bool {
	if redir.Word == nil {
		return false
	}
	for _, part := range redir.Word.Parts {
		switch v := part.(type) {
		case *syntax.SglQuoted, *syntax.DblQuoted:
			return true
		case *syntax.Lit:
			if strings.Contains(v.Value, `\`) {
				return true
			}
		}
	}
	return false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// wordToArg resolves one word to its argument text. Simple parameter
// expansions keep "$name" literal text; other expansions report failure.
func wordToArg(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", true
	}
	var b strings.Builder
	for _, part := range w.Parts {
		text, ok := wordPartToArg(part)
		if !ok {
			return "", false
		}
		b.WriteString(text)
	}
	return b.String(), true
}

func wordPartToArg(part syntax.WordPart) (string, bool) {
	switch v := part.(type) {
	case *syntax.Lit:
		return v.Value, true
	case *syntax.SglQuoted:
		return v.Value, true
	case *syntax.DblQuoted:
		var b strings.Builder
		for _, inner := range v.Parts {
			text, ok := wordPartToArg(inner)
			if !ok {
				return "", false
			}
			b.WriteString(text)
		}
		return b.String(), true
	case *syntax.ParamExp:
		if paramExpSimple(v) {
			return "$" + v.Param.Value, true
		}
		return "", false
	default:
		// CmdSubst, ArithmExp, ProcSubst, ExtGlob and any other expansion
		// cannot be statically resolved.
		return "", false
	}
}

// paramExpSimple reports $name or ${name} without modifiers
// (ParamExp.simple).
func paramExpSimple(p *syntax.ParamExp) bool {
	return p.Param != nil && p.Flags == nil &&
		!p.Excl && !p.Length && !p.Width && !p.IsSet &&
		p.Split == syntax.OptUnset && p.GlobSubst == syntax.OptUnset && p.RcExpand == syntax.OptUnset &&
		p.NestedParam == nil && p.Index == nil &&
		len(p.Modifiers) == 0 && p.Slice == nil &&
		p.Repl == nil && p.Names == 0 && p.Exp == nil
}

// SplitCommand splits a command into subcommand texts via the parser,
// stripping trailing static output redirections
// (splitCommand_DEPRECATED semantics on parser-clean inputs).
func SplitCommand(command string) []string {
	parse := ParseBashCommand(command)
	var out []string
	for _, cmd := range parse.Commands {
		out = append(out, stripOutputRedirectionText(cmd.Text))
	}
	return out
}

// IsNormalizedGitCommand reports a git command after wrapper stripping
// (isNormalizedGitCommand).
func IsNormalizedGitCommand(command string) bool {
	if strings.HasPrefix(command, "git ") || command == "git" {
		return true
	}
	stripped := StripSafeWrappers(command)
	tokens := strings.Fields(stripped)
	if len(tokens) > 0 {
		if tokens[0] == "git" {
			return true
		}
		if tokens[0] == "xargs" {
			for _, token := range tokens {
				if token == "git" {
					return true
				}
			}
		}
	}
	return false
}

// IsNormalizedCdCommand reports cd/pushd/popd after wrapper stripping
// (isNormalizedCdCommand).
func IsNormalizedCdCommand(command string) bool {
	stripped := StripSafeWrappers(command)
	tokens := strings.Fields(stripped)
	if len(tokens) > 0 {
		switch tokens[0] {
		case "cd", "pushd", "popd":
			return true
		}
	}
	return false
}
