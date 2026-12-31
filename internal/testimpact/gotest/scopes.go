// Package gotest is the Go side of testimpact: it builds a map by running each test of a package on its own with coverage on,
// and it reads a diff of Go source into the Change that testimpact.Select takes.
package gotest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Scope kinds. A func, decl, tfunc or tdecl is code or test support; a test is a test function that go test can run.
const (
	kindFunc  = "func"
	kindDecl  = "decl"
	kindTFunc = "tfunc"
	kindTDecl = "tdecl"
	kindTest  = "test"
)

type scopeInfo struct {
	Kind       string
	Key        string
	Start, End int
	Test       string
	Declares   []string
	Mentions   []string
	Lits       []string
	Inputs     []string
	Hash       string
	Method     bool
	Init       bool
	Struct     bool
	Inert      bool
}

type fileInfo struct {
	Header  string
	Imports []string
	Scopes  []scopeInfo
}

var (
	pathLit   = regexp.MustCompile(`^[A-Za-z0-9_./@~{}*+-]{3,160}$`)
	testName  = regexp.MustCompile(`^(Test|Example|Fuzz)([^a-z]|$)`)
	walkNames = map[string]bool{"Walk": true, "WalkDir": true, "Glob": true, "ReadDir": true, "Command": true, "CommandContext": true, "DirFS": true, "FileServer": true}
)

func tokenHash(src []byte) string {
	fs := token.NewFileSet()
	f := fs.AddFile("", -1, len(src))
	var s scanner.Scanner
	s.Init(f, src, nil, 0)
	var b strings.Builder
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return b.String()
		}
		b.WriteString(tok.String())
		b.WriteByte(1)
		b.WriteString(lit)
		b.WriteByte(2)
	}
}

type parsed struct {
	fset *token.FileSet
	file *ast.File
	src  []byte
	test bool
}

func (p *parsed) line(pos token.Pos) int { return p.fset.Position(pos).Line }

func (p *parsed) text(from, to token.Pos) []byte {
	return p.src[p.fset.Position(from).Offset:p.fset.Position(to).Offset]
}

func parseGo(name string, src []byte) (*parsed, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	return &parsed{fset: fset, file: f, src: src, test: strings.HasSuffix(name, "_test.go")}, nil
}

// scanFile reads the scopes of one Go file. dir is the directory the file lives in, which go:embed patterns are relative to.
func scanFile(name string, src []byte) (*fileInfo, error) {
	p, err := parseGo(name, src)
	if err != nil {
		return nil, err
	}
	fi := &fileInfo{Header: p.header()}
	for _, im := range p.file.Imports {
		fi.Imports = append(fi.Imports, strings.Trim(im.Path.Value, "\"`"))
	}
	seen := map[string]int{}
	for _, d := range p.file.Decls {
		for _, sc := range p.declScopes(d, path.Dir(name)) {
			seen[sc.Key]++
			if n := seen[sc.Key]; n > 1 {
				sc.Key += "#" + strconv.Itoa(n)
			}
			fi.Scopes = append(fi.Scopes, sc)
		}
	}
	return fi, nil
}

// header is what a file says about itself outside its declarations and that changes how every test runs: its package, its build constraints and
// compiler directives, and the imports a program feels without naming (blank and dot imports).
func (p *parsed) header() string {
	lines := []string{"package " + p.file.Name.Name}
	for _, cg := range p.file.Comments {
		for _, c := range cg.List {
			if isDirective(c.Text) {
				lines = append(lines, c.Text)
			}
		}
	}
	for _, im := range p.file.Imports {
		if im.Name != nil && (im.Name.Name == "_" || im.Name.Name == ".") {
			lines = append(lines, "import "+im.Name.Name+" "+im.Path.Value)
		}
	}
	sort.Strings(lines[1:])
	return strings.Join(lines, "\n")
}

func isDirective(c string) bool {
	switch {
	case strings.HasPrefix(c, "//go:generate"), strings.HasPrefix(c, "//go:embed"):
		return false
	case strings.HasPrefix(c, "//go:"), strings.HasPrefix(c, "// +build"):
		return true
	}
	return false
}

func (p *parsed) declScopes(d ast.Decl, dir string) []scopeInfo {
	switch d := d.(type) {
	case *ast.FuncDecl:
		return []scopeInfo{p.funcScope(d)}
	case *ast.GenDecl:
		return p.genScopes(d, dir)
	}
	return nil
}

func recvName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvName(t.X)
	case *ast.ParenExpr:
		return recvName(t.X)
	case *ast.IndexExpr:
		return recvName(t.X)
	case *ast.IndexListExpr:
		return recvName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return "?"
}

func (p *parsed) funcScope(d *ast.FuncDecl) scopeInfo {
	sc := scopeInfo{Kind: kindFunc, Key: d.Name.Name, Declares: []string{d.Name.Name}}
	sc.Start, sc.End = p.line(d.Pos()), p.line(d.End())
	sc.Hash = tokenHash(p.text(d.Pos(), d.End()))
	if d.Recv != nil && len(d.Recv.List) > 0 {
		sc.Key = recvName(d.Recv.List[0].Type) + "." + sc.Key
		sc.Method = true
	}
	sc.Init = d.Recv == nil && d.Name.Name == "init"
	if p.test {
		sc.Kind = kindTFunc
		if d.Recv == nil && testName.MatchString(d.Name.Name) && d.Name.Name != "TestMain" {
			sc.Kind, sc.Test = kindTest, d.Name.Name
		}
	}
	sc.Mentions, sc.Lits = mentionsOf(d)
	return sc
}

func (p *parsed) genScopes(d *ast.GenDecl, dir string) []scopeInfo {
	if d.Tok == token.IMPORT {
		return nil
	}
	if d.Tok == token.CONST {
		return []scopeInfo{p.specScope(d, d, dir)}
	}
	out := make([]scopeInfo, 0, len(d.Specs))
	for _, sp := range d.Specs {
		sc := p.specScope(d, sp, dir)
		if !d.Lparen.IsValid() {
			sc.Start, sc.End = p.line(d.Pos()), p.line(d.End())
		}
		out = append(out, sc)
	}
	return out
}

func (p *parsed) specScope(d *ast.GenDecl, n ast.Node, dir string) scopeInfo {
	sc := scopeInfo{Kind: kindDecl, Start: p.line(n.Pos()), End: p.line(n.End()), Hash: tokenHash(p.text(n.Pos(), n.End())), Inert: true}
	if p.test {
		sc.Kind = kindTDecl
	}
	specs := []ast.Spec{}
	if gd, ok := n.(*ast.GenDecl); ok {
		specs = gd.Specs
	} else if sp, ok := n.(ast.Spec); ok {
		specs = append(specs, sp)
	}
	for _, sp := range specs {
		p.addSpec(&sc, sp, dir)
	}
	sc.Key = strings.ToLower(d.Tok.String()) + ":" + strings.Join(sc.Declares, ",")
	sc.Mentions, sc.Lits = mentionsOf(n)
	if !d.Lparen.IsValid() {
		sc.Inputs = embedInputs(d.Doc, dir)
	}
	return sc
}

func (p *parsed) addSpec(sc *scopeInfo, sp ast.Spec, dir string) {
	switch sp := sp.(type) {
	case *ast.ValueSpec:
		sc.Inputs = append(sc.Inputs, embedInputs(sp.Doc, dir)...)
		for _, n := range sp.Names {
			sc.Declares = append(sc.Declares, n.Name)
		}
		for _, v := range sp.Values {
			sc.Inert = sc.Inert && inert(v)
		}
		if len(sp.Values) == 0 {
			sc.Inert = true
		}
	case *ast.TypeSpec:
		sc.Declares = append(sc.Declares, sp.Name.Name)
		_, sc.Struct = sp.Type.(*ast.StructType)
		if it, ok := sp.Type.(*ast.InterfaceType); ok {
			for _, m := range it.Methods.List {
				for _, n := range m.Names {
					sc.Declares = append(sc.Declares, n.Name)
				}
			}
		}
	}
}

func embedInputs(doc *ast.CommentGroup, dir string) []string {
	var out []string
	if doc == nil {
		return nil
	}
	for _, c := range doc.List {
		rest, ok := strings.CutPrefix(c.Text, "//go:embed ")
		if !ok {
			continue
		}
		for _, pat := range strings.Fields(rest) {
			pat = strings.TrimPrefix(strings.Trim(pat, "\"`"), "all:")
			out = append(out, path.Join(dir, pat))
		}
	}
	return out
}

// pureCalls are the calls a package-level variable may make and still count as inert: they have no effect beyond the value they return.
var pureCalls = map[string]bool{
	"errors.New": true, "fmt.Errorf": true, "regexp.MustCompile": true, "regexp.MustCompilePOSIX": true, "strings.NewReplacer": true,
	"template.Must": true, "template.New": true, "time.Duration": true,
	"make": true, "new": true, "len": true, "string": true, "int": true, "int64": true, "float64": true, "byte": true, "rune": true,
}

// inert reports whether evaluating an initializer does nothing but build a value. A call to anything else may register a handler, read a file or change
// state that every test sees, and a change of such a variable cannot be traced to the tests that mention it.
func inert(e ast.Expr) bool {
	ok := true
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if !pureCalls[exprName(n.Fun)] {
				ok = false
			}
		}
		return ok
	})
	return ok
}

func exprName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprName(e.X) + "." + e.Sel.Name
	case *ast.ParenExpr:
		return exprName(e.X)
	}
	return "?"
}

// mentionsOf lists every identifier a node uses, and the path-like strings it holds. A scope that calls something that walks directories also mentions the pseudo-name @walk.
func mentionsOf(n ast.Node) (names, lits []string) {
	ns, ls := map[string]bool{}, map[string]bool{}
	ast.Inspect(n, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.Ident:
			ns[x.Name] = true
		case *ast.SelectorExpr:
			if walkNames[x.Sel.Name] {
				ns["@walk"] = true
			}
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if s, err := strconv.Unquote(x.Value); err == nil && pathLit.MatchString(s) {
					ls[s] = true
				}
			}
		}
		return true
	})
	return keys(ns), keys(ls)
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
