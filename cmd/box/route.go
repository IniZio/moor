package main

import (
	"fmt"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// route is where the bash wrapper runs a command line. run is the argv to run on the desk, with no shell, and
// cwdFile the file Claude Code reads the working folder back from; skip runs nothing; neither sends it to the Box.
// echo is the text of a trailing exit echo, which box exit-echo prints once run has ended.
type route struct {
	run     []string
	cwdFile string
	skip    bool
	echo    string
}

// onDesk are the programs that run without a Box, so that answering a question never starts one. box is one: it
// asks the portal for a Box itself, so it must not wait for the main Box.
var onDesk = map[string]string{
	"publish": "/usr/local/bin/publish", "/usr/local/bin/publish": "/usr/local/bin/publish",
	"refused": "/usr/local/bin/refused", "/usr/local/bin/refused": "/usr/local/bin/refused",
	"propose": "/usr/local/bin/propose", "/usr/local/bin/propose": "/usr/local/bin/propose",
	"ask": "/usr/local/bin/ask", "/usr/local/bin/ask": "/usr/local/bin/ask",
	"box": "/usr/local/bin/box", "/usr/local/bin/box": "/usr/local/bin/box",
}

// claudeTail is the end of the line Claude Code 2.1 runs a Bash command with: eval of the quoted command, then the
// working folder written to a file.
var claudeTail = regexp.MustCompile(` < /dev/null && pwd -P >\| (/[A-Za-z0-9._/-]+)$`)

// routeOf parses line and runs it on the desk when it calls a desk program. The prelude Claude Code puts before eval
// is never run on the desk: publish and refused need nothing from it.
func routeOf(line string) route {
	switch {
	case line == "env":
		// Claude Code reads the shell's environment with a bare "bash -c env"; the desk's own is the true answer.
		return route{run: []string{"/usr/bin/env"}}
	case strings.HasPrefix(line, "SNAPSHOT_FILE="):
		// Claude Code's shell snapshot would land in the Box, where the desk never reads it.
		return route{skip: true}
	}
	cmd, cwdFile := innerCommand(line)
	head, echo, ok := exitEcho(cmd)
	if !ok {
		head, echo = cmd, ""
	}
	run := deskRun(head)
	if run == nil {
		return route{}
	}
	return route{run: run, cwdFile: cwdFile, echo: echo}
}

// deskRun is the argv of cmd when it is one desk program with literal arguments, a refusal on the desk when a desk
// program is in cmd any other way, and nil when there is none.
func deskRun(cmd string) []string {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		if fields := strings.Fields(strings.NewReplacer("'", "", `"`, "").Replace(cmd)); len(fields) > 0 && onDesk[fields[0]] != "" {
			return deny(fields[0], "text the shell cannot parse")
		}
		return nil
	}
	tool := deskCallIn(f)
	if tool == "" {
		return nil
	}
	if strings.ContainsAny(cmd, "\r\x00") {
		// The parser reads a carriage return as a blank and drops a NUL, where bash keeps both.
		return deny(tool, "a carriage return or NUL byte")
	}
	argv, found := simpleCall(f)
	if found != "" {
		return deny(tool, found)
	}
	return append([]string{onDesk[argv[0]]}, argv[1:]...)
}

func deny(tool, found string) []string {
	return []string{"/usr/local/bin/box", "deny", fmt.Sprintf("moor: %s must run as a single plain command with literal arguments, but this line has %s.", tool, found)}
}

// deskCallIn is the first desk program f calls anywhere, by its literal name.
func deskCallIn(f *syntax.File) string {
	tool := ""
	syntax.Walk(f, func(n syntax.Node) bool {
		if c, ok := n.(*syntax.CallExpr); ok && tool == "" && len(c.Args) > 0 {
			if name, found := plainWord(c.Args[0]); found == "" && onDesk[name] != "" {
				tool = name
			}
		}
		return tool == ""
	})
	return tool
}

// simpleCall is the argv of f when it is one simple command of literal words, or what it has instead.
func simpleCall(f *syntax.File) ([]string, string) {
	if len(f.Stmts) != 1 {
		return nil, "several commands"
	}
	s := f.Stmts[0]
	if found := stmtShape(s); found != "" {
		return nil, found
	}
	c := s.Cmd.(*syntax.CallExpr)
	argv := make([]string, len(c.Args))
	for i, w := range c.Args {
		var found string
		if argv[i], found = plainWord(w); found != "" {
			return nil, found
		}
	}
	return argv, ""
}

// stmtShape is what s has besides one simple command with no assignment or redirection.
func stmtShape(s *syntax.Stmt) string {
	b, bin := s.Cmd.(*syntax.BinaryCmd)
	c, call := s.Cmd.(*syntax.CallExpr)
	switch {
	case s.Background:
		return "a background &"
	case s.Negated || s.Coprocess || s.Disown:
		return "a shell keyword"
	case len(s.Redirs) > 0 && (s.Redirs[0].Op == syntax.Hdoc || s.Redirs[0].Op == syntax.DashHdoc):
		return "a here-document"
	case len(s.Redirs) > 0:
		return "a redirection"
	case bin && (b.Op == syntax.Pipe || b.Op == syntax.PipeAll):
		return "a pipe"
	case !call:
		return "several commands"
	case len(c.Assigns) > 0:
		return "a variable assignment"
	}
	return ""
}

// plainWord is the value of a word that no shell expansion changes, or the first expansion it has.
func plainWord(w *syntax.Word) (string, string) {
	var b strings.Builder
	for _, p := range w.Parts {
		var s, found string
		switch p := p.(type) {
		case *syntax.Lit:
			s, found = unquotedText(p.Value)
		case *syntax.SglQuoted:
			s, found = p.Value, ""
			if p.Dollar {
				found = "an ANSI-C quote"
			}
		case *syntax.DblQuoted:
			s, found = doubleQuoted(p)
		default:
			found = expansion(p)
		}
		if found != "" {
			return "", found
		}
		b.WriteString(s)
	}
	return b.String(), ""
}

func unquotedText(s string) (string, string) {
	for _, c := range []struct{ chars, found string }{
		{"\\", "a backslash outside quotes"}, {"*?[", "a glob"}, {"{}", "a brace expansion"}, {"~", "a tilde"},
	} {
		if strings.ContainsAny(s, c.chars) {
			return "", c.found
		}
	}
	return s, ""
}

// doubleQuoted is the text inside double quotes, where a backslash drops only before $, `, " and itself.
func doubleQuoted(q *syntax.DblQuoted) (string, string) {
	if q.Dollar {
		return "", "a $\"…\" quote"
	}
	var b strings.Builder
	for _, p := range q.Parts {
		lit, ok := p.(*syntax.Lit)
		if !ok {
			return "", expansion(p)
		}
		b.WriteString(unescapeDouble(lit.Value))
	}
	return b.String(), ""
}

func unescapeDouble(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\", s[i+1]) >= 0 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func expansion(p syntax.WordPart) string {
	switch p := p.(type) {
	case *syntax.ParamExp:
		return "a variable"
	case *syntax.CmdSubst:
		if p.Backquotes {
			return "a backtick command substitution"
		}
		return "a command substitution"
	case *syntax.ArithmExp:
		return "an arithmetic expansion"
	case *syntax.ProcSubst:
		return "a process substitution"
	case *syntax.ExtGlob:
		return "a glob"
	}
	return "a shell expansion"
}

func plain(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("_./:,@%+=-", c) >= 0
}
