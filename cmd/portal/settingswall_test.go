package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

const (
	modulePath = "github.com/IniZio/moor"
	domainPath = modulePath + "/internal/domain"
	portalPath = modulePath + "/cmd/portal"
)

// door is where product code calls domain.RepoSettings: a file, by its path in the module, and the function it is in.
type door struct{ file, fn string }

// settingsDoors are the calls of domain.RepoSettings in product code, the one way from a domain.Repo to a
// domain.SettingsRepo, with how many each function holds and why its repository comes from no task. A task asks
// Task.SettingsRepo. A call not listed, or a function that holds more than listed, fails the wall.
var settingsDoors = map[door]struct {
	n   int
	why string
}{
	{"cmd/portal/access.go", "proxyAPI.buildPolicy"}:        {1, "a warm build's row, which is no task"},
	{"cmd/portal/access.go", "proxyAPI.Value"}:              {1, "a warm build's row, which is no task"},
	{"cmd/portal/readsets.go", "admitMaking"}:               {1, "admitMaking: Admit of the repository a start names, before its task exists"},
	{"cmd/portal/rewritedocs.go", "saveNewForms"}:           {1, "each repository with a stored spec, rewritten at start"},
	{"cmd/portal/slack.go", "slackRepos.channelRepos"}:      {1, "each allowed repository, read for the channels it names"},
	{"cmd/portal/threadsetup.go", "asks.ReadHeld"}:          {1, "the settings of a repository the thread holds through its link, held repository only"},
	{"cmd/portal/threadsetup.go", "asks.ProposeHeld"}:       {1, "the current settings of a repository the thread holds through its link, to edit the keys the thread changes"},
	{"cmd/portal/threadsetup.go", "asks.saveHeld"}:          {1, "a thread's edit at Apply, whose sight over the held repository is checked first"},
	{"cmd/portal/warm.go", "warmHome.Repository"}:           {1, "a warm build's repository"},
	{"internal/domain/ask.go", "SpecChange.Settings"}:       {1, "a link proposal's stored repository, whose settings a person applies the link to"},
	{"internal/repospec/service.go", "Service.PromptForge"}: {1, "the repository a start names, the channel's or the form's, before its task exists"},
	{"internal/repospec/service.go", "Service.Save"}:        {1, "a settings write, whose caller names the repository by a URL or Task.SettingsRepo"},
	{"internal/web/repositories.go", "server.repoHeadOf"}:   {1, "the repository the URL names"},
	{"internal/web/repospec.go", "server.repoSpecPage"}:     {1, "the repository the URL names"},
	{"internal/web/repospec.go", "server.repoKeysPage"}:     {1, "the repository the URL names"},
	{"internal/web/repospec.go", "server.wroteSecret"}:      {1, "the repository of a secret write, which the URL names"},
	{"internal/web/repospec.go", "server.repoSecrets"}:      {1, "the repository the URL names"},
	{"internal/web/repospec.go", "server.getRepoSpec"}:      {2, "the repository the URL names"},
	{"internal/web/repospec.go", "server.repoSpecVersions"}: {1, "the repository the URL names"},
}

// rawByRepo are the reads of a repository's prompt settings, warm state or home skills that still take a repository raw.
// A task's own repository goes to none of them, nor to domain.RepoSettings.
var rawByRepo = []string{"ArchiveFor", "PatchesFor", "PlacedFor", "Pick", "PromptForge"}

// Product code calls domain.RepoSettings only where settingsDoors lists, as many times as listed, and reads no raw
// repository setting by a task's own repository: every reader of a task's settings asks Task.SettingsRepo, so a thread
// reads none of the home's.
func TestSettingsWallHoldsInEveryPackage(t *testing.T) {
	t.Parallel()
	pkgs := loadModule(t)
	found := map[door]int{}
	for _, p := range pkgs {
		for _, bad := range wallBreaches(p.Fset, p.Syntax, p.TypesInfo) {
			t.Error(bad)
		}
		for d, n := range doorCalls(p.Fset, p.PkgPath, p.Syntax, p.TypesInfo) {
			found[d] += n
		}
	}
	wantListedDoors(t, found)
}

// wantListedDoors fails for each function whose calls of domain.RepoSettings in found differ from settingsDoors.
func wantListedDoors(t *testing.T, found map[door]int) {
	t.Helper()
	for d, n := range found {
		if want, ok := settingsDoors[d]; !ok || n != want.n {
			t.Errorf("%s %s calls domain.RepoSettings %d times, the wall lists %d: a task asks Task.SettingsRepo", d.file, d.fn, n, want.n)
		}
	}
	for d, want := range settingsDoors {
		if found[d] == 0 {
			t.Errorf("%s %s is listed for %d calls of domain.RepoSettings and holds none: drop it from the list", d.file, d.fn, want.n)
		}
	}
}

// doorCalls counts the calls of domain.RepoSettings in files, of the package at path, by file and enclosing function.
func doorCalls(fset *token.FileSet, path string, files []*ast.File, info *types.Info) map[door]int {
	out := map[door]int{}
	dir := strings.TrimPrefix(path, modulePath+"/")
	for _, f := range files {
		file := dir + "/" + filepath.Base(fset.Position(f.Pos()).Filename)
		for _, decl := range f.Decls {
			fn := declName(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok && isDoor(info, c) {
					out[door{file, fn}]++
				}
				return true
			})
		}
	}
	return out
}

func isDoor(info *types.Info, c *ast.CallExpr) bool {
	fn, ok := typeutil.Callee(info, c).(*types.Func)
	return ok && fn.Pkg() != nil && fn.Pkg().Path() == domainPath && fn.Name() == "RepoSettings"
}

// declName is a function's name, Type.Method for a method, and the package's for any other declaration.
func declName(decl ast.Decl) string {
	fd, ok := decl.(*ast.FuncDecl)
	if !ok {
		return "(package)"
	}
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	typ := ast.Unparen(fd.Recv.List[0].Type)
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	if idx, ok := typ.(*ast.IndexExpr); ok {
		typ = idx.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name + "." + fd.Name.Name
	}
	return fd.Name.Name
}

// The reviewers' ways round the wall: each is refused by the compiler, since every reader takes a SettingsRepo, or is a
// call of domain.RepoSettings the wall does not list.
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
		t.Logf("%s: compile error %v, refused %q", c.name, err != nil, breaches)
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

// loadModule is every package of the module, type-checked past tests, once for all the tests that read it.
func loadModule(t *testing.T) []*packages.Package {
	t.Helper()
	pkgs, err := loadedModule()
	if err != nil {
		t.Fatal(err)
	}
	return pkgs
}

var loadedModule = sync.OnceValues(func() ([]*packages.Package, error) {
	mode := packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports
	pkgs, err := packages.Load(&packages.Config{Mode: mode, Dir: "../.."}, "./...")
	if err != nil {
		return nil, fmt.Errorf("load the module: %w", err)
	}
	if n := packages.PrintErrors(pkgs); n > 0 {
		return nil, fmt.Errorf("%d errors loading the module", n)
	}
	return pkgs, nil
})

// wallBreaches are the places in files, of the package at path, that read raw repository settings or save settings by a
// task's own repository.
func wallBreaches(fset *token.FileSet, files []*ast.File, info *types.Info) []string {
	w := wall{info: info, aliases: taskRepoAliases(files, info)}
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
	if slices.Contains(rawByRepo, fn.Name()) && slices.ContainsFunc(c.Args, w.holdsTaskRepo) {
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

// checkBypass type-checks src as a file of the package at path beside files, both of fset, and gives the wall's breaches
// in src and its calls of domain.RepoSettings that settingsDoors does not list, or the compiler's first error.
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
	out := wallBreaches(fset, []*ast.File{f}, info)
	for d, n := range doorCalls(fset, path, []*ast.File{f}, info) {
		if want, ok := settingsDoors[d]; !ok || n > want.n {
			out = append(out, fmt.Sprintf("%s %s calls domain.RepoSettings %d times, listed %d", d.file, d.fn, n, want.n))
		}
	}
	return out, nil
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
	{name: "a task's work's repository", compiles: true, src: "package main\n" + bypassImports + `
func bypassWork(ctx context.Context, specs *repospec.Service, t domain.Task) {
	_, _ = specs.Current(ctx, domain.RepoSettings(t.Work().Repo))
}
`},
	{name: "a function that gives a task's repository", compiles: true, src: "package main\n" + bypassImports + `
func bypassRepoOf(t domain.Task) domain.Repo { return t.Repo }
func bypassFunc(ctx context.Context, specs *repospec.Service, t domain.Task) {
	_, _ = specs.Current(ctx, domain.RepoSettings(bypassRepoOf(t)))
}
`},
	{name: "a struct field", compiles: true, src: "package main\n" + bypassImports + `
type bypassHolder struct{ repo domain.Repo }
func bypassField(ctx context.Context, specs *repospec.Service, t domain.Task) {
	h := bypassHolder{repo: t.Repo}
	_, _ = specs.Current(ctx, domain.RepoSettings(h.repo))
}
`},
	{name: "a map value", compiles: true, src: "package main\n" + bypassImports + `
func bypassMap(ctx context.Context, specs *repospec.Service, t domain.Task) {
	m := map[string]domain.Repo{"own": t.Repo}
	_, _ = specs.Current(ctx, domain.RepoSettings(m["own"]))
}
`},
	{name: "an interface method", compiles: true, src: "package main\n" + bypassImports + `
type bypassRepoer interface{ Own() domain.Repo }
type bypassTask domain.Task
func (b bypassTask) Own() domain.Repo { return b.Repo }
func bypassIface(ctx context.Context, specs *repospec.Service, t domain.Task) {
	var r bypassRepoer = bypassTask(t)
	_, _ = specs.Current(ctx, domain.RepoSettings(r.Own()))
}
`},
	{name: "a closure", compiles: true, src: "package main\n" + bypassImports + `
func bypassClosure(ctx context.Context, specs *repospec.Service, t domain.Task) {
	own := func() domain.Repo { return t.Repo }
	_, _ = specs.Current(ctx, domain.RepoSettings(own()))
}
`},
	{name: "latestSpec of a task's repository", src: "package main\n" + bypassImports + `
func bypassLatest(ctx context.Context, db *store.Store, t domain.Task) { _, _ = latestSpec(db)(ctx, t.Repo) }
`},
	{name: "a new package", pkg: modulePath + "/internal/brandnew", compiles: true, src: `package brandnew

import "github.com/IniZio/moor/internal/domain"

func Door(r domain.Repo) domain.SettingsRepo { return domain.RepoSettings(r) }
`},
}
