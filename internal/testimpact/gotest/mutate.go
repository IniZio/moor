package gotest

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"os"
	"strings"
)

// A mutation changes one thing in a function or a declaration the way a bug would. The soundness check applies one, runs the whole package, and
// requires every test that fails to be one that the selection named.
type mutation struct {
	name  string
	apply func(n ast.Node) string
}

var mutations = []mutation{
	{"negate an if condition", negateIf},
	{"change a string literal", changeString},
	{"flip a comparison", flipCompare},
	{"add one to a number", bumpNumber},
	{"turn && into ||", flipLogic},
}

func negateIf(n ast.Node) string {
	done := ""
	ast.Inspect(n, func(x ast.Node) bool {
		if s, ok := x.(*ast.IfStmt); ok && done == "" {
			s.Cond = &ast.UnaryExpr{Op: token.NOT, X: &ast.ParenExpr{X: s.Cond}}
			done = "negated an if condition"
		}
		return done == ""
	})
	return done
}

func changeString(n ast.Node) string {
	done := ""
	ast.Inspect(n, func(x ast.Node) bool {
		if l, ok := x.(*ast.BasicLit); ok && done == "" && l.Kind == token.STRING && strings.HasPrefix(l.Value, "\"") && len(l.Value) > 2 {
			l.Value = l.Value[:len(l.Value)-1] + "~\""
			done = "appended ~ to a string literal"
		}
		return done == ""
	})
	return done
}

var flips = map[token.Token]token.Token{
	token.EQL: token.NEQ, token.NEQ: token.EQL, token.LSS: token.GEQ, token.GEQ: token.LSS, token.GTR: token.LEQ, token.LEQ: token.GTR,
}

func flipCompare(n ast.Node) string {
	done := ""
	ast.Inspect(n, func(x ast.Node) bool {
		if b, ok := x.(*ast.BinaryExpr); ok && done == "" {
			if to, ok := flips[b.Op]; ok {
				b.Op = to
				done = "flipped a comparison"
			}
		}
		return done == ""
	})
	return done
}

func bumpNumber(n ast.Node) string {
	done := ""
	ast.Inspect(n, func(x ast.Node) bool {
		if l, ok := x.(*ast.BasicLit); ok && done == "" && l.Kind == token.INT && len(l.Value) < 8 && !strings.ContainsAny(l.Value, "xXoObB_") {
			l.Value += "+1"
			done = "added one to a number"
		}
		return done == ""
	})
	return done
}

func flipLogic(n ast.Node) string {
	done := ""
	ast.Inspect(n, func(x ast.Node) bool {
		if b, ok := x.(*ast.BinaryExpr); ok && done == "" && b.Op == token.LAND {
			b.Op = token.LOR
			done = "turned && into ||"
		}
		return done == ""
	})
	return done
}

// Mutate rewrites the scope with the given key in a Go file, in place, with the first mutation that applies, trying them from the one that op names.
// It returns what it did.
func Mutate(file, key string, op int) (string, error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", file, err)
	}
	p, err := parseGo(file, src)
	if err != nil {
		return "", err
	}
	node := p.find(key)
	if node == nil {
		return "", fmt.Errorf("%s has no %s", file, key)
	}
	for i := range mutations {
		m := mutations[(op+i)%len(mutations)]
		if desc := m.apply(node); desc != "" {
			return writeBack(file, p, desc)
		}
	}
	return "", fmt.Errorf("no mutation applies to %s", key)
}

func writeBack(file string, p *parsed, desc string) (string, error) {
	var b strings.Builder
	if err := format.Node(&b, p.fset, p.file); err != nil {
		return "", fmt.Errorf("format %s: %w", file, err)
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", file, err)
	}
	return desc, nil
}

func (p *parsed) find(key string) ast.Node {
	seen := map[string]int{}
	for _, d := range p.file.Decls {
		for _, sc := range p.declScopes(d, "") {
			seen[sc.Key]++
			k := sc.Key
			if seen[k] > 1 {
				k = fmt.Sprintf("%s#%d", k, seen[k])
			}
			if k == key {
				return d
			}
		}
	}
	return nil
}
