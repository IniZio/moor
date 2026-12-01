package main

import (
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// readers are the programs a command line may run on the desk, each with the test its arguments must pass. The same
// test runs twice: on the words as written, to choose the desk, and on the words after globbing, before each runs.
var readers = map[string]func(args []string) bool{
	"ls": anyArgs, "cat": anyArgs, "head": anyArgs, "tail": anyArgs, "wc": anyArgs, "stat": anyArgs, "cut": anyArgs,
	"tr": anyArgs, "nl": anyArgs, "basename": anyArgs, "dirname": anyArgs, "realpath": anyArgs, "jq": anyArgs,
	"pwd":  func(a []string) bool { return allIn(a, "-P", "-L") },
	"file": func(a []string) bool { return noLong(a, "compile") && noShort(a, "C", "") },
	"tree": func(a []string) bool { return noLong(a, "output") && noShort(a, "oR", "LPIH") },
	"find": func(a []string) bool {
		return !slices.ContainsFunc(a, func(s string) bool {
			return slices.Contains([]string{"-exec", "-execdir", "-delete", "-ok", "-okdir", "-fls"}, s) || strings.HasPrefix(s, "-fprint")
		})
	},
	"rg":   func(a []string) bool { return noLong(a, "pre", "pre-glob", "hostname-bin") },
	"grep": func(a []string) bool { return noLong(a, "pre", "pre-glob") },
	"sort": func(a []string) bool {
		return noLong(a, "output", "compress-program", "temporary-directory", "files0-from") && noShort(a, "oT", "ktS")
	},
	"uniq": func(a []string) bool { return len(operands(a, "fsw")) <= 1 },
	"sed":  sedArgs,
	"git":  gitArgs,
}

func anyArgs([]string) bool { return true }

func allIn(args []string, allowed ...string) bool {
	return !slices.ContainsFunc(args, func(s string) bool { return !slices.Contains(allowed, s) })
}

// noLong refuses every long option that names, or abbreviates as GNU getopt and git allow, one of names.
func noLong(args []string, names ...string) bool {
	for _, a := range args {
		if a == "--" {
			return true
		}
		name, _, _ := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if strings.HasPrefix(a, "--") && name != "" && slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, name) }) {
			return false
		}
	}
	return true
}

// noShort refuses a short option cluster holding a letter of banned before a letter of valued, which takes the rest
// of the cluster as its value.
func noShort(args []string, banned, valued string) bool {
	for _, a := range args {
		if a == "--" {
			return true
		}
		if len(a) >= 2 && a[0] == '-' && a[1] != '-' && clusterHas(a[1:], banned, valued) {
			return false
		}
	}
	return true
}

func clusterHas(cluster, banned, valued string) bool {
	for _, c := range cluster {
		if strings.ContainsRune(banned, c) {
			return true
		}
		if strings.ContainsRune(valued, c) {
			return false
		}
	}
	return false
}

// operands are the arguments that are not options or the values of the short options in valued.
func operands(args []string, valued string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i+1:]...)
		case len(a) == 2 && a[0] == '-' && strings.IndexByte(valued, a[1]) >= 0:
			i++
		case strings.HasPrefix(a, "-") && a != "-":
		default:
			out = append(out, a)
		}
	}
	return out
}

// sedArgs takes sed -n with scripts that only print numbered lines, such as 10,40p.
func sedArgs(args []string) bool {
	quiet, scripts, files := false, []string(nil), []string(nil)
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-n" || a == "--quiet" || a == "--silent":
			quiet = true
		case a == "-e" && i+1 < len(args):
			scripts, i = append(scripts, args[i+1]), i+1
		case strings.HasPrefix(a, "--expression="):
			scripts = append(scripts, strings.TrimPrefix(a, "--expression="))
		case slices.Contains([]string{"-E", "-r", "-s", "-u", "-z", "--posix", "--regexp-extended", "--separate", "--unbuffered", "--null-data"}, a):
		case strings.HasPrefix(a, "-") && a != "-":
			return false
		default:
			files = append(files, a)
		}
	}
	if len(scripts) == 0 && len(files) > 0 {
		scripts = files[:1]
	}
	return quiet && len(scripts) > 0 && !slices.ContainsFunc(scripts, func(s string) bool { return !printsLines(s) })
}

func printsLines(script string) bool {
	for cmd := range strings.SplitSeq(script, ";") {
		addr, ok := strings.CutSuffix(strings.TrimSpace(cmd), "p")
		if !ok {
			return false
		}
		for part := range strings.SplitSeq(addr, ",") {
			if part = strings.TrimSpace(part); part != "$" && strings.Trim(part, "0123456789") != "" {
				return false
			}
		}
	}
	return true
}

// gitSubs are git's read-only subcommands and the test of their arguments. Git runs a builtin before an alias of the
// same name, so a repository's alias never replaces one of these.
var gitSubs = map[string]func(args []string) bool{
	"log": anyArgs, "show": anyArgs, "diff": anyArgs, "status": anyArgs, "blame": anyArgs, "ls-files": anyArgs,
	"ls-tree": anyArgs, "rev-parse": anyArgs, "describe": anyArgs, "shortlog": anyArgs, "cat-file": anyArgs,
	"grep": func(a []string) bool {
		return !slices.ContainsFunc(a, func(s string) bool { return len(s) > 1 && s[0] == '-' && s[1] != '-' && strings.Contains(s, "O") })
	},
	"remote": func(a []string) bool { return allIn(a, "-v", "--verbose") },
	"branch": func(a []string) bool {
		return listing(a, "--list", "-l") || allIn(a, "-a", "--all", "-r", "--remotes", "-v", "-vv", "--verbose", "--show-current", "--no-color")
	},
	"tag": func(a []string) bool { return listing(a, "--list", "-l") },
}

// listing takes a branch or tag listing: one of the list flags, then patterns and flags that only shape the list.
func listing(args []string, list ...string) bool {
	shape := []string{"-a", "--all", "-r", "--remotes", "-v", "-vv", "--verbose", "-i", "--ignore-case", "--no-color", "--column", "--no-column"}
	return slices.ContainsFunc(args, func(s string) bool { return slices.Contains(list, s) }) && !slices.ContainsFunc(args, func(s string) bool {
		shapes := slices.Contains(list, s) || slices.Contains(shape, s) || strings.HasPrefix(s, "--sort=") ||
			strings.HasPrefix(s, "--format=") || strings.HasPrefix(s, "-n") && strings.Trim(s[2:], "0123456789") == ""
		return strings.HasPrefix(s, "-") && !shapes
	})
}

func gitArgs(args []string) bool {
	for len(args) > 0 && (args[0] == "--no-pager" || args[0] == "-P") {
		args = args[1:]
	}
	if len(args) == 0 {
		return false
	}
	ok := gitSubs[args[0]]
	return ok != nil && ok(args[1:]) && noLong(args[1:], "output", "ext-diff", "textconv", "filters", "open-files-in-pager", "show-signature", "exec")
}

// readable reports whether argv may run on the desk: a reader by its bare name with arguments it accepts.
func readable(argv []string) bool {
	ok := readers[argv[0]]
	return ok != nil && ok(argv[1:])
}

// deskLine parses cmd and gives it back when every part of it may run on the desk: lists joined by ;, newlines and &&
// of pipelines of readers, with literal words, output only to /dev/null, and cd only as the line's first command.
func deskLine(cmd string) (*syntax.File, bool) {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil || len(f.Stmts) == 0 {
		return nil, false
	}
	for i, s := range f.Stmts {
		if !deskStmt(s, i == 0) {
			return nil, false
		}
	}
	return f, true
}

func deskStmt(s *syntax.Stmt, cdFirst bool) bool {
	if s.Negated || s.Background || s.Coprocess || s.Disown || slices.ContainsFunc(s.Redirs, func(r *syntax.Redirect) bool { return !nullRedirect(r) }) {
		return false
	}
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		return deskCall(c, cdFirst)
	case *syntax.BinaryCmd:
		return c.Op == syntax.AndStmt && deskStmt(c.X, cdFirst) && deskStmt(c.Y, false) ||
			c.Op == syntax.Pipe && deskStmt(c.X, false) && deskStmt(c.Y, false)
	}
	return false
}

func deskCall(c *syntax.CallExpr, cdFirst bool) bool {
	argv, ok := literals(c)
	if !ok || argv[0] != "cd" {
		return ok && readable(argv)
	}
	return cdFirst && deskCd(argv)
}

// leadingCd is the folder of the cd a desk line starts with, if any.
func leadingCd(f *syntax.File) string {
	s := f.Stmts[0]
	for b, ok := s.Cmd.(*syntax.BinaryCmd); ok; b, ok = s.Cmd.(*syntax.BinaryCmd) {
		s = b.X
	}
	if c, ok := s.Cmd.(*syntax.CallExpr); ok {
		if argv, ok := literals(c); ok && argv[0] == "cd" && len(argv) == 2 {
			return argv[1]
		}
	}
	return ""
}

// deskCd takes cd with one folder, relative or under a desk root; where a relative one lands is checked as it runs.
func deskCd(argv []string) bool {
	return len(argv) == 2 && (!filepath.IsAbs(argv[1]) || slices.ContainsFunc(deskRoots, func(r string) bool {
		return strings.HasPrefix(filepath.Clean(argv[1])+"/", r+"/")
	}))
}

// nullRedirect is output thrown away or joined: >/dev/null, 2>/dev/null, &>/dev/null, </dev/null, 2>&1, >&2.
func nullRedirect(r *syntax.Redirect) bool {
	w, ok := literal(r.Word)
	toNull := []syntax.RedirOperator{syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll, syntax.RdrIn}
	return ok && (slices.Contains(toNull, r.Op) && w == "/dev/null" || r.Op == syntax.DplOut && (w == "1" || w == "2"))
}

func literals(c *syntax.CallExpr) ([]string, bool) {
	if len(c.Assigns) > 0 || len(c.Args) == 0 {
		return nil, false
	}
	argv := make([]string, len(c.Args))
	for i, w := range c.Args {
		var ok bool
		if argv[i], ok = literal(w); !ok {
			return nil, false
		}
	}
	return argv, true
}

// literal is the text of a word made only of plain characters and quotes, with no expansion of any kind.
func literal(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	if slices.ContainsFunc(w.Parts, func(p syntax.WordPart) bool { return !plainPart(p) }) {
		return "", false
	}
	s, err := expand.Literal(nil, w)
	return s, err == nil
}

func plainPart(p syntax.WordPart) bool {
	switch p := p.(type) {
	case *syntax.Lit:
		return true
	case *syntax.SglQuoted:
		return !p.Dollar
	case *syntax.DblQuoted:
		return !p.Dollar && !slices.ContainsFunc(p.Parts, func(q syntax.WordPart) bool { _, lit := q.(*syntax.Lit); return !lit })
	}
	return false
}

// innerCommand is the command of a line Claude Code wrapped as "… && eval '<cmd>' < /dev/null && pwd -P >| <file>",
// with that file, or the line itself. A wrapper that does not parse that way gives no command.
func innerCommand(line string) (cmd, cwdFile string) {
	m := claudeTail.FindStringSubmatchIndex(line)
	if m == nil {
		return line, ""
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(line[:m[0]]), "")
	if err != nil || len(f.Stmts) != 1 {
		return "", ""
	}
	s := f.Stmts[0]
	if b, ok := s.Cmd.(*syntax.BinaryCmd); ok && b.Op == syntax.AndStmt {
		s = b.Y
	}
	c, ok := s.Cmd.(*syntax.CallExpr)
	if !ok || len(s.Redirs) > 0 || s.Negated || s.Background {
		return "", ""
	}
	argv, ok := literals(c)
	if !ok || len(argv) != 2 || argv[0] != "eval" {
		return "", ""
	}
	return argv[1], line[m[2]:m[3]]
}
