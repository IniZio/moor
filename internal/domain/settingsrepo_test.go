package domain_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// rawSettingsReads are the calls that read a repository's settings, secrets, warm state or home skills by a repository
// named raw. A task's repository goes to them only through Task.SettingsRepo.
var rawSettingsReads = []string{
	"ArchiveFor", "Current", "DiffFrom", "History", "LatestRepoSpec", "PatchesFor", "Pick", "PlacedFor", "Reads",
	"RepoSecret", "RepoSecrets", "RepoSpecAt", "RepoSpecVersions", "Secrets", "Spec", "SpecReads",
}

// settingsReaders are the packages that read a task's repository settings.
var settingsReaders = []string{"../../cmd/portal", "../machine", "../repospec", "../web", "../task", "../warm", "../inbound"}

// No reader of repository settings is handed a task's own repository: each asks Task.SettingsRepo, so a thread with no
// repository of its own reads none of the home's.
func TestNoSettingsReaderTakesATasksOwnRepositoryRaw(t *testing.T) {
	t.Parallel()
	for _, name := range readerFiles(t) {
		for _, bad := range rawTaskRepoReads(t, name) {
			t.Errorf("%s reads repository settings by a task's own repository; ask Task.SettingsRepo", bad)
		}
	}
}

// readerFiles are the Go files of settingsReaders, past tests and generated pages.
func readerFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, dir := range settingsReaders {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, slices.DeleteFunc(files, func(name string) bool {
			return strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_templ.go")
		})...)
	}
	return out
}

// rawTaskRepoReads are the places in file that pass X.Repo, X a domain.Task, to a raw settings read or as the Repo of a
// RepoSpecSave.
func rawTaskRepoReads(t *testing.T, name string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		for _, a := range readArgs(n) {
			if taskRepoIn(a) {
				out = append(out, fset.Position(a.Pos()).String())
			}
		}
		return true
	})
	return out
}

// readArgs are what n hands a raw settings read: the arguments of a call to one, or a RepoSpecSave itself.
func readArgs(n ast.Node) []ast.Expr {
	switch n := n.(type) {
	case *ast.CallExpr:
		if sel, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains(rawSettingsReads, sel.Sel.Name) {
			return n.Args
		}
	case *ast.CompositeLit:
		if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "RepoSpecSave" {
			return []ast.Expr{n}
		}
	}
	return nil
}

// taskRepoIn tells whether e holds X.Repo where X is declared a domain.Task.
func taskRepoIn(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Repo" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && isTask(id) {
			found = true
		}
		return true
	})
	return found
}

// isTask tells whether id is declared, as a parameter, field or var, with the type domain.Task.
func isTask(id *ast.Ident) bool {
	if id.Obj == nil {
		return false
	}
	var typ ast.Expr
	switch d := id.Obj.Decl.(type) {
	case *ast.Field:
		typ = d.Type
	case *ast.ValueSpec:
		typ = d.Type
	}
	sel, ok := typ.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "domain" && sel.Sel.Name == "Task"
}
