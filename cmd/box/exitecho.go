package main

import (
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// statusMark stands for $? in an exit echo's text; exitEcho refuses a control character in the text itself.
const statusMark = "\x01"

// exitEcho splits cmd ending in "; echo <words>", where the words hold $? and nothing else that expands, into the
// command before the ; and the echo's text, with statusMark for each $?. Anything else is not one.
func exitEcho(cmd string) (head, text string, ok bool) {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil || len(f.Stmts) < 2 {
		return "", "", false
	}
	prev, last := f.Stmts[len(f.Stmts)-2], f.Stmts[len(f.Stmts)-1]
	semi := prev.Semicolon
	if !semi.IsValid() || cmd[semi.Offset()] != ';' || prev.Background {
		return "", "", false
	}
	args, ok := echoArgs(last)
	if !ok {
		return "", "", false
	}
	words := make([]string, len(args))
	for i, w := range args {
		if words[i], ok = echoWord(w.Parts, false); !ok {
			return "", "", false
		}
	}
	text = strings.Join(words, " ")
	if strings.HasPrefix(words[0], "-") || !strings.Contains(text, statusMark) {
		return "", "", false
	}
	return strings.TrimRight(cmd[:semi.Offset()], " \t"), text, true
}

// echoArgs are the words after a plain echo that s runs, with no redirect, assignment or operator.
func echoArgs(s *syntax.Stmt) ([]*syntax.Word, bool) {
	c, isCall := s.Cmd.(*syntax.CallExpr)
	if !isCall || s.Negated || s.Background || s.Coprocess || s.Disown || len(s.Redirs) > 0 || len(c.Assigns) > 0 || len(c.Args) < 2 {
		return nil, false
	}
	name, lit := literal(c.Args[0])
	return c.Args[1:], lit && name == "echo"
}

func echoWord(parts []syntax.WordPart, quoted bool) (string, bool) {
	var b strings.Builder
	for _, p := range parts {
		s, ok := echoPart(p, quoted)
		if !ok {
			return "", false
		}
		b.WriteString(s)
	}
	return b.String(), true
}

// echoPart is the text of plain characters, quotes and $?, with statusMark for $?.
func echoPart(p syntax.WordPart, quoted bool) (string, bool) {
	switch p := p.(type) {
	case *syntax.Lit:
		return p.Value, quoted && !strings.ContainsFunc(p.Value, special) || !quoted && !strings.ContainsFunc(p.Value, unplain)
	case *syntax.SglQuoted:
		return p.Value, !p.Dollar && !strings.ContainsFunc(p.Value, control)
	case *syntax.DblQuoted:
		s, ok := echoWord(p.Parts, true)
		return s, ok && !quoted && !p.Dollar
	case *syntax.ParamExp:
		return statusMark, p.Short && p.Param != nil && p.Param.Value == "?"
	}
	return "", false
}

func control(r rune) bool { return r < 0x20 || r == 0x7f }

func special(r rune) bool { return control(r) || strings.ContainsRune("$`\\", r) }

func unplain(r rune) bool { return r > 0x7f || !plain(byte(r)) }

// echoed is what the echo prints once the command before it exited with code.
func echoed(text string, code int) string {
	return strings.ReplaceAll(text, statusMark, strconv.Itoa(code)) + "\n"
}
