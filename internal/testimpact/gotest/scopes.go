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

	"github.com/IniZio/moor/internal/testimpact"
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
	Mentions   []sited
	Lits       []sited
	Inputs     []string
	Hash       string
	Method     bool
	Init       bool
	Struct     bool
	Interface  bool
	Inert      bool
	// Fields maps each field of a struct type to a hash of its declaration, tag included.
	Fields map[string]string
}

type fileInfo struct {
	Header  string
	Imports []string
	Scopes  []scopeInfo
	// Implicit holds the names of methods the file declares in interface types, wherever the interface is written.
	Implicit []string
}

var (
	pathLit   = regexp.MustCompile(`^[A-Za-z0-9_./@~{}*+-]{3,160}$`)
	testName  = regexp.MustCompile(`^(Test|Example|Fuzz)([^a-z]|$)`)
	walkNames = map[string]bool{"Walk": true, "WalkDir": true, "Glob": true, "ReadDir": true, "DirFS": true, "Dir": true}
	scans     = map[string]bool{"Walk": true, "WalkDir": true, "Glob": true}
	realFS    = set([]string{"os", "filepath", "ioutil", "exec", "http"})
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
	fi := &fileInfo{Header: p.header(), Implicit: interfaceMethods(p.file)}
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
		if im.Name != nil && (im.Name.Name == "_" || im.Name.Name == ".") && im.Path.Value != `"embed"` {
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
	sc.Mentions, sc.Lits = p.mentionsOf(d)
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
	sc.Mentions, sc.Lits = p.mentionsOf(n)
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
		if st, ok := sp.Type.(*ast.StructType); ok {
			sc.Struct, sc.Fields = true, p.fieldHashes(st)
		}
		if it, ok := sp.Type.(*ast.InterfaceType); ok {
			sc.Interface, sc.Fields = true, p.methodHashes(it)
			for n := range sc.Fields {
				sc.Declares = append(sc.Declares, n)
			}
			sort.Strings(sc.Declares[1:])
		}
	}
}

func (p *parsed) methodHashes(it *ast.InterfaceType) map[string]string {
	out := map[string]string{}
	for _, m := range it.Methods.List {
		h := tokenHash(p.text(m.Pos(), m.End()))
		if len(m.Names) == 0 {
			out[exprName(m.Type)] = h
		}
		for _, n := range m.Names {
			out[n.Name] = h
		}
	}
	return out
}

func (p *parsed) fieldHashes(st *ast.StructType) map[string]string {
	out := map[string]string{}
	for _, f := range st.Fields.List {
		h := tokenHash(p.text(f.Pos(), f.End()))
		if len(f.Names) == 0 {
			out[exprName(f.Type)] = h
		}
		for _, n := range f.Names {
			out[n.Name] = h
		}
	}
	return out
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

// pureRoots are the standard packages whose functions only compute a value from their arguments, so a package-level variable that calls them is inert.
var pureRoots = set([]string{
	"errors", "fmt", "strings", "strconv", "regexp", "bytes", "time", "sort", "slices", "maps", "path", "filepath", "template", "url", "unicode", "utf8",
	"math", "bits", "hex", "base64", "sha256", "make", "new", "len", "cap", "string", "int", "int32", "int64", "uint", "uint32", "uint64", "float64", "byte", "rune", "bool",
})

// inert reports whether evaluating an initializer does nothing but build a value. A call to a function of this module may register a handler, read a file or change
// state that every test sees, and a change of such a variable cannot be traced to the tests that mention it.
func inert(e ast.Expr) bool {
	ok := true
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if !pureCall(n.Fun) {
				ok = false
			}
		}
		return ok
	})
	return ok
}

// pureCall reports whether a call is a conversion or a call of a pure standard function, possibly the start of a chain such as template.New(x).Parse(y).
func pureCall(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.ParenExpr, *ast.ArrayType, *ast.MapType, *ast.FuncType, *ast.InterfaceType, *ast.ChanType, *ast.StarExpr:
		return true
	case *ast.Ident:
		return pureRoots[f.Name]
	case *ast.SelectorExpr:
		return pureRoot(f.X)
	}
	return false
}

func pureRoot(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return pureRoots[x.Name]
	case *ast.CallExpr:
		return pureCall(x.Fun)
	case *ast.SelectorExpr:
		return pureRoot(x.X)
	}
	return false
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

type sited struct {
	Name string
	Line int
}

// mentionsOf lists every identifier a node uses and every path-like string it holds, each with its line. A scope that calls something that walks
// directories also mentions the pseudo-name @walk, on the line of the call.
func (p *parsed) mentionsOf(n ast.Node) (names, lits []sited) {
	seenN, seenL := map[sited]bool{}, map[sited]bool{}
	add := func(m map[sited]bool, out *[]sited, name string, pos token.Pos) {
		s := sited{name, p.line(pos)}
		if !m[s] {
			m[s] = true
			*out = append(*out, s)
		}
	}
	ast.Inspect(n, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.Ident:
			add(seenN, &names, x.Name, x.Pos())
		case *ast.SelectorExpr:
			if p.walks(x) {
				add(seenN, &names, testimpact.WalkName, x.Pos())
			}
		case *ast.CallExpr:
			if p.test && runsProgram(x) {
				add(seenN, &names, testimpact.WalkName, x.Pos())
			}
		case *ast.BasicLit:
			if s, ok := stringLit(x); ok && pathLit.MatchString(s) {
				add(seenL, &lits, s, x.Pos())
			}
		}
		return true
	})
	return names, lits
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

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// interfaceMethods lists the method names of every interface type in a file, including those written inline in a function.
func interfaceMethods(f *ast.File) []string {
	names := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if it, ok := n.(*ast.InterfaceType); ok {
			for _, m := range it.Methods.List {
				for _, id := range m.Names {
					names[id.Name] = true
				}
			}
		}
		return true
	})
	return keys(names)
}

// dynamicMethods are method names that the standard library and common packages call on any value that has them, so a type that gains or loses one
// behaves differently in code that never names it.
var dynamicMethods = set([]string{
	"Error", "String", "GoString", "Format", "Unwrap", "Is", "As", "Scan", "Value", "Read", "Write", "Close", "Seek", "ReadFrom", "WriteTo", "ReadAt", "WriteAt",
	"WriteString", "ReadByte", "WriteByte", "ReadRune", "UnreadByte", "UnreadRune", "Flush", "Hijack", "Push", "Pop", "Len", "Less", "Swap", "ServeHTTP",
	"MarshalJSON", "UnmarshalJSON", "MarshalText", "UnmarshalText", "MarshalBinary", "UnmarshalBinary", "MarshalYAML", "UnmarshalYAML", "IsZero",
	"MarshalXML", "UnmarshalXML", "MarshalBSON", "UnmarshalBSON", "Render", "Component", "Timeout", "Temporary", "Done", "Err", "Deadline", "Reset",
	"Sum", "Size", "BlockSize", "Open", "Stat", "ReadDir", "Lock", "Unlock", "RLock", "RUnlock", "Context", "Cause", "Validate", "Equal", "Compare",
})
