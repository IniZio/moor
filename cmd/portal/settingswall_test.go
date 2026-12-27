package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

const (
	modulePath = "github.com/IniZio/moor"
	domainPath = modulePath + "/internal/domain"
	portalPath = modulePath + "/cmd/portal"
)

// settingsDoors are the packages that may call domain.RepoSettings, the one door to repository settings for a reader that
// names a repository and holds no task: the Repositories screen, a warm build, the Slack channel lists and the settings
// service's own writes. A package not listed, a new one too, may not.
var settingsDoors = []string{portalPath, modulePath + "/internal/repospec", modulePath + "/internal/web"}

// rawByRepo are the reads of a repository's prompt settings, warm state or home skills that still take a repository raw.
// A task's own repository goes to none of them, nor to domain.RepoSettings.
var rawByRepo = []string{"ArchiveFor", "PatchesFor", "PlacedFor", "Pick", "PromptForge"}

// No package reads repository settings by a task's own repository, and only the listed packages open the door that takes
// a repository raw: every reader of a task's settings asks Task.SettingsRepo, so a thread reads none of the home's.
func TestSettingsWallHoldsInEveryPackage(t *testing.T) {
	t.Parallel()
	pkgs := loadModule(t)
	for _, p := range pkgs {
		for _, bad := range wallBreaches(p.Fset, p.PkgPath, p.Syntax, p.TypesInfo) {
			t.Error(bad)
		}
	}
}

// The reviewer's eight ways round the wall: each is refused by the compiler, since every reader takes a SettingsRepo, or
// is caught by the wall.
func TestSettingsWallRefusesEachWayRoundIt(t *testing.T) {
	t.Parallel()
	pkgs := loadModule(t)
	portal := slices.IndexFunc(pkgs, func(p *packages.Package) bool { return p.PkgPath == portalPath })
	if portal < 0 {
		t.Fatal("cmd/portal not loaded")
	}
	imports := importsOf(pkgs)
	for _, c := range bypasses {
		path, files := portalPath, pkgs[portal].Syntax
		if c.pkg != "" {
			path, files = c.pkg, nil
		}
		breaches, err := checkBypass(pkgs[portal].Fset, path, files, c.src, imports)
		switch {
		case c.compiles && err != nil:
			t.Errorf("%s: does not compile, want it to compile and be caught: %v", c.name, err)
		case c.compiles && len(breaches) == 0:
			t.Errorf("%s: compiles and the wall does not catch it", c.name)
		case !c.compiles && err == nil:
			t.Errorf("%s: compiles, want the compiler to refuse it", c.name)
		}
	}
}

// loadModule type-checks every package of the module, past tests.
func loadModule(t *testing.T) []*packages.Package {
	t.Helper()
	mode := packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports
	pkgs, err := packages.Load(&packages.Config{Mode: mode, Dir: "../.."}, "./...")
	if err != nil {
		t.Fatal(err)
	}
	if n := packages.PrintErrors(pkgs); n > 0 {
		t.Fatalf("%d errors loading the module", n)
	}
	return pkgs
}

// wallBreaches are the places in files, of the package at path, that read repository settings by a task's own
// repository, or open domain.RepoSettings from a package not on settingsDoors.
func wallBreaches(fset *token.FileSet, path string, files []*ast.File, info *types.Info) []string {
	w := wall{info: info, path: path, aliases: taskRepoAliases(files, info)}
	var out []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if why := w.breach(n); why != "" {
				out = append(out, fset.Position(n.Pos()).String()+": "+why)
			}
			return true
		})
	}
	return out
}

type wall struct {
	info    *types.Info
	path    string
	aliases map[types.Object]bool
}

func (w wall) breach(n ast.Node) string {
	switch n := n.(type) {
	case *ast.CallExpr:
		return w.callBreach(n)
	case *ast.CompositeLit:
		if isDomain(w.info.TypeOf(n), "RepoSpecSave") && w.holdsTaskRepo(n) {
			return "saves settings by a task's own repository; ask Task.SettingsRepo"
		}
	}
	return ""
}

func (w wall) callBreach(c *ast.CallExpr) string {
	fn, ok := typeutil.Callee(w.info, c).(*types.Func)
	if !ok {
		return ""
	}
	door := fn.Pkg() != nil && fn.Pkg().Path() == domainPath && fn.Name() == "RepoSettings"
	switch {
	case door && !slices.Contains(settingsDoors, w.path):
		return "calls domain.RepoSettings from a package not on the wall's allow list"
	case (door || slices.Contains(rawByRepo, fn.Name())) && slices.ContainsFunc(c.Args, w.holdsTaskRepo):
		return "reads repository settings by a task's own repository; ask Task.SettingsRepo"
	}
	return ""
}

// holdsTaskRepo tells whether e holds X.Repo, X a domain.Task or *domain.Task, or a name given one.
func (w wall) holdsTaskRepo(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		found = found || w.isTaskRepo(n)
		return !found
	})
	return found
}

func (w wall) isTaskRepo(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.SelectorExpr:
		return n.Sel.Name == "Repo" && isDomain(w.info.TypeOf(n.X), "Task")
	case *ast.Ident:
		return w.aliases[w.info.Uses[n]]
	}
	return false
}

// taskRepoAliases are the names in files given X.Repo of a task, or another such name, by an assignment or a var.
func taskRepoAliases(files []*ast.File, info *types.Info) map[types.Object]bool {
	w := wall{info: info, aliases: map[types.Object]bool{}}
	for grew := true; grew; {
		grew = false
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				grew = w.alias(n) || grew
				return true
			})
		}
	}
	return w.aliases
}

// alias adds each name n gives X.Repo of a task, or another such name, and tells whether it added one.
func (w wall) alias(n ast.Node) bool {
	added := false
	for lhs, rhs := range assigned(n) {
		if obj := objectOf(w.info, lhs); obj != nil && !w.aliases[obj] && w.isTaskRepo(ast.Unparen(rhs)) {
			w.aliases[obj], added = true, true
		}
	}
	return added
}

// assigned pairs each name n assigns with the expression it is given, where the two sides match one to one.
func assigned(n ast.Node) map[*ast.Ident]ast.Expr {
	var lhs, rhs []ast.Expr
	switch n := n.(type) {
	case *ast.AssignStmt:
		lhs, rhs = n.Lhs, n.Rhs
	case *ast.ValueSpec:
		for _, name := range n.Names {
			lhs = append(lhs, name)
		}
		rhs = n.Values
	}
	out := map[*ast.Ident]ast.Expr{}
	for i, l := range lhs {
		if id, ok := l.(*ast.Ident); ok && len(lhs) == len(rhs) {
			out[id] = rhs[i]
		}
	}
	return out
}

func objectOf(info *types.Info, id *ast.Ident) types.Object {
	if obj := info.Defs[id]; obj != nil {
		return obj
	}
	return info.Uses[id]
}

// isDomain tells whether t is the domain type name, or a pointer to it.
func isDomain(t types.Type, name string) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == domainPath && n.Obj().Name() == name
}

// importsOf is every package the module's packages import, by path, as the load checked it.
func importsOf(pkgs []*packages.Package) map[string]*types.Package {
	out := map[string]*types.Package{}
	var add func(p *types.Package)
	add = func(p *types.Package) {
		if _, seen := out[p.Path()]; seen {
			return
		}
		out[p.Path()] = p
		for _, q := range p.Imports() {
			add(q)
		}
	}
	for _, p := range pkgs {
		add(p.Types)
	}
	return out
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

// checkBypass type-checks src as a file of the package at path beside files, both of fset, and gives the wall's breaches in src, or
// the compiler's first error.
func checkBypass(fset *token.FileSet, path string, files []*ast.File, src string, imports map[string]*types.Package) ([]string, error) {
	f, err := parser.ParseFile(fset, "bypass.go", src, 0)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: importerFunc(func(p string) (*types.Package, error) { return imports[p], nil })}
	if _, err := conf.Check(path, fset, append(slices.Clone(files), f), info); err != nil {
		return nil, fmt.Errorf("check: %w", err)
	}
	return wallBreaches(fset, path, []*ast.File{f}, info), nil
}

const bypassImports = `import (
	"context"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/repospec"
)

var _ context.Context
var _ *store.Store
var _ *repospec.Service
`

// bypasses are the reviewer's ways round the wall, each a file of cmd/portal unless pkg names a new package.
var bypasses = []struct {
	name, pkg, src string
	compiles       bool
}{
	{name: "a typed parameter passed to the store", src: "package main\n" + bypassImports + `
func bypassTyped(ctx context.Context, db *store.Store, t domain.Task) { bypassRead(ctx, db, t.Repo) }
func bypassRead(ctx context.Context, db *store.Store, r domain.Repo)  { _, _ = db.LatestRepoSpec(ctx, r) }
`},
	{name: "the store's secret read", src: "package main\n" + bypassImports + `
func bypassSecret(ctx context.Context, db *store.Store, t domain.Task) { _, _ = db.RepoSecret(ctx, t.Repo, "quay") }
`},
	{name: "a loaded task's repository to Current", src: "package main\n" + bypassImports + `
func bypassLoad(ctx context.Context, db *store.Store, specs *repospec.Service, id domain.TaskID) {
	t, _ := db.Load(ctx, id)
	_, _ = specs.Current(ctx, t.Repo)
}
`},
	{name: "RepoSettings of a task's repository", compiles: true, src: "package main\n" + bypassImports + `
func bypassDoor(ctx context.Context, specs *repospec.Service, t domain.Task) {
	_, _ = specs.Current(ctx, domain.RepoSettings(t.Repo))
}
`},
	{name: "a name given a task's repository", compiles: true, src: "package main\n" + bypassImports + `
func bypassAlias(t domain.Task) domain.SettingsRepo {
	repo := t.Repo
	other := repo
	return domain.RepoSettings(other)
}
`},
	{name: "a task's repository to the read sets", src: "package main\n" + bypassImports + `
func bypassReads(ctx context.Context, reads *readSets, t domain.Task) { _, _ = reads.For(ctx, t.Repo, "") }
`},
	{name: "a pointer to a task", compiles: true, src: "package main\n" + bypassImports + `
func bypassPointer(t *domain.Task) domain.SettingsRepo { return domain.RepoSettings(t.Repo) }
`},
	{name: "a new package", pkg: modulePath + "/internal/brandnew", compiles: true, src: `package brandnew

import "github.com/IniZio/moor/internal/domain"

func Door(r domain.Repo) domain.SettingsRepo { return domain.RepoSettings(r) }
`},
}
