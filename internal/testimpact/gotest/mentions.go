package gotest

import (
	"go/ast"
	"go/token"
	"strconv"

	"github.com/IniZio/moor/internal/testimpact"
)

type sited struct {
	Name string
	Line int
}

// mentionsOf lists every identifier a node uses and every path-like string it holds, each with its line. A scope that calls something that walks
// directories also mentions the pseudo-name @walk, on the line of the call.
func (p *parsed) mentionsOf(n ast.Node) (names, lits []sited) {
	ms := &mentions{p: p, seenN: map[sited]bool{}, seenL: map[sited]bool{}}
	ast.Inspect(n, ms.visit)
	return ms.names, ms.lits
}

type mentions struct {
	p            *parsed
	names, lits  []sited
	seenN, seenL map[sited]bool
}

func (ms *mentions) name(name string, pos token.Pos) {
	s := sited{name, ms.p.line(pos)}
	if !ms.seenN[s] {
		ms.seenN[s] = true
		ms.names = append(ms.names, s)
	}
}

func (ms *mentions) lit(x *ast.BasicLit) {
	s, ok := stringLit(x)
	if !ok || !pathLit.MatchString(s) {
		return
	}
	l := sited{s, ms.p.line(x.Pos())}
	if !ms.seenL[l] {
		ms.seenL[l] = true
		ms.lits = append(ms.lits, l)
	}
}

func (ms *mentions) visit(x ast.Node) bool {
	switch x := x.(type) {
	case *ast.Ident:
		ms.name(x.Name, x.Pos())
	case *ast.SelectorExpr:
		if ms.p.walks(x) {
			ms.name(testimpact.WalkName, x.Pos())
		}
	case *ast.CallExpr:
		if ms.p.test && runsProgram(x) {
			ms.name(testimpact.WalkName, x.Pos())
		}
	case *ast.BasicLit:
		ms.lit(x)
	}
	return true
}

// walks reports a call that reads or runs over the real file system. Production code counts only when it scans a directory, because
// a configured root is a path the test names, and the test's own scope holds that path.
func (p *parsed) walks(x *ast.SelectorExpr) bool {
	if !walkNames[x.Sel.Name] || !realFS[exprName(x.X)] {
		return false
	}
	return p.test || scans[x.Sel.Name]
}

// runsProgram reports exec.Command("sh", ...) and the like, a call that names the program it runs. A program named by a variable is
// usually a helper that runs git in a temporary directory, and git is left out for the same reason.
func runsProgram(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || exprName(sel.X) != "exec" || (sel.Sel.Name != "Command" && sel.Sel.Name != "CommandContext") {
		return false
	}
	arg := 0
	if sel.Sel.Name == "CommandContext" {
		arg = 1
	}
	if len(c.Args) <= arg {
		return false
	}
	lit, ok := c.Args[arg].(*ast.BasicLit)
	if !ok {
		return false
	}
	name, ok := stringLit(lit)
	return ok && name != "git"
}

func stringLit(x *ast.BasicLit) (string, bool) {
	if x.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(x.Value)
	return s, err == nil
}
