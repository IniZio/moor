package gotest

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/testimpact"
)

const calcSource = `package calc

const Rate = 3

type Box struct {
	W int
}

var names = []string{"a", "b"}

func Add(a, b int) int {
	if a < 0 {
		return 0
	}
	return a + b
}

func Mul(a, b int) int { return a * b }

func Scale(a int) int { return a * Rate }

func Name(i int) string { return names[i] }

func Area(b Box) int { return b.W * b.W }
`

const calcTests = `package calc

import (
	"os"
	"testing"
)

func TestAdd(t *testing.T) {
	if Add(1, 2) != 3 {
		t.Fatal("add")
	}
}

func TestNegative(t *testing.T) {
	if Add(-1, 2) != 0 {
		t.Fatal("negative")
	}
}

func TestMul(t *testing.T) {
	if Mul(2, 3) != 6 {
		t.Fatal("mul")
	}
}

func TestScale(t *testing.T) {
	if Scale(2) != 6 {
		t.Fatal("scale")
	}
}

func TestName(t *testing.T) {
	if Name(1) != "b" {
		t.Fatal("name")
	}
}

func TestArea(t *testing.T) {
	if Area(Box{W: 2}) != 4 {
		t.Fatal("area")
	}
}

func TestData(t *testing.T) {
	if _, err := os.ReadFile("testdata/in.txt"); err != nil {
		t.Fatal(err)
	}
}
`

type repoFixture struct {
	t    *testing.T
	root string
	m    *testimpact.Map
}

func (f *repoFixture) git(args ...string) {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.root, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (f *repoFixture) write(rel, body string) {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *repoFixture) edit(rel, from, to string) {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.root, rel))
	if err != nil || !strings.Contains(string(b), from) {
		f.t.Fatalf("%s does not hold %q (%v)", rel, from, err)
	}
	f.write(rel, strings.Replace(string(b), from, to, 1))
}

func (f *repoFixture) reset() {
	f.t.Helper()
	f.git("checkout", "-q", "--", ".")
	f.git("clean", "-q", "-fd")
}

// newFixture makes a one-package module, commits it and maps its tests.
func newFixture(t *testing.T) *repoFixture {
	t.Helper()
	f := &repoFixture{t: t, root: t.TempDir()}
	f.git("init", "-q")
	f.write("go.mod", "module example.com/m\n\ngo 1.26\n")
	f.write("calc/calc.go", calcSource)
	f.write("calc/calc_test.go", calcTests)
	f.write("calc/testdata/in.txt", "one\n")
	f.git("add", "-A")
	f.git("commit", "-q", "-m", "init")
	m, err := Collect(CollectOptions{Root: f.root, Target: "./calc", Jobs: 2})
	if err != nil {
		t.Fatal(err)
	}
	f.m = m
	return f
}

// selected classifies the working tree against the map's commit and returns the tests to run, or "all" with the reason.
func (f *repoFixture) selected() ([]string, string) {
	f.t.Helper()
	ch, err := Classify(f.root, f.m, f.m.Commit, "")
	if err != nil {
		f.t.Fatal(err)
	}
	sel := f.m.Select(ch, testimpact.Options{})
	if sel.All {
		return nil, sel.Reason
	}
	return sel.Run, ""
}

func TestCollectMapsEachTestAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if len(f.m.Tests) != 7 || f.m.Regions.Len() == 0 {
		t.Fatalf("got %d tests and %d regions", len(f.m.Tests), f.m.Regions.Len())
	}
	for _, test := range f.m.Tests {
		if test.Status != testimpact.StatusPass {
			t.Errorf("%s: %s", test.Name, test.Status)
		}
	}
}

func TestSelectionFollowsTheChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cases := []struct {
		name     string
		file     string
		from, to string
		want     []string
	}{
		{"a function body", "calc/calc.go", "{ return a * b }", "{ return a*b + 0 }", []string{"TestMul"}},
		{"one branch of a function", "calc/calc.go", "return 0", "return 1", []string{"TestNegative"}},
		{"a constant", "calc/calc.go", "Rate = 3", "Rate = 4", []string{"TestScale"}},
		{"a variable", "calc/calc.go", `{"a", "b"}`, `{"a", "b", "c"}`, []string{"TestName"}},
		{"a struct field", "calc/calc.go", "W int", "W int64", []string{"TestArea"}},
		{"a comment", "calc/calc.go", "func Mul", "// Mul multiplies.\nfunc Mul", nil},
		{"a test", "calc/calc_test.go", `Name(1) != "b"`, `Name(1) != "b" || false`, []string{"TestName"}},
		{"a file a test reads", "calc/testdata/in.txt", "one", "two", []string{"TestData"}},
		{"a file no test reads", "docs/notes.txt", "", "x", nil},
		{"a method added", "calc/calc.go", "func Area", "func (b Box) Diam() int { return b.W * 2 }\n\nfunc Area", nil},
	}
	for _, c := range cases {
		f.reset()
		if c.file == "docs/notes.txt" {
			f.write(c.file, "x")
		} else {
			f.edit(c.file, c.from, c.to)
		}
		got, why := f.selected()
		if why != "" || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v %q, want %v", c.name, got, why, c.want)
		}
	}
}

func TestChangesTheMapCannotSeeSelectEverything(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cases := []struct{ name, file, from, to string }{
		{"a method a standard interface calls", "calc/calc.go", "func Area", "func (b Box) String() string { return \"box\" }\n\nfunc Area"},
		{"an init function", "calc/calc.go", "func Area", "func init() {}\n\nfunc Area"},
		{"a variable that calls code of the module", "calc/calc.go", `[]string{"a", "b"}`, `build()`},
		{"a build constraint", "calc/calc.go", "package calc", "//go:build linux\n\npackage calc"},
		{"a blank import", "calc/calc.go", "package calc", "package calc\n\nimport _ \"strings\""},
		{"go.mod", "go.mod", "go 1.26", "go 1.26\n\n// changed"},
		{"a name the language gives a meaning", "calc/calc.go", "func Area", "func max(a, b int) int { return a }\n\nfunc Area"},
	}
	for _, c := range cases {
		f.reset()
		f.edit(c.file, c.from, c.to)
		if _, why := f.selected(); why == "" {
			t.Errorf("%s: the selection was narrowed", c.name)
		}
	}
}

func TestANewTestIsSelected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("calc/new_test.go", "package calc\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")
	if got, why := f.selected(); why != "" || !reflect.DeepEqual(got, []string{"TestNew"}) {
		t.Fatalf("got %v %q", got, why)
	}
}

func TestAMapOlderThanTheCommitStillCountsTheChangesSinceIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.edit("calc/calc.go", "Rate = 3", "Rate = 5")
	f.git("commit", "-q", "-am", "later")
	f.edit("calc/calc.go", "{ return a * b }", "{ return a*b + 0 }")
	if got, why := f.selected(); why != "" || !reflect.DeepEqual(got, []string{"TestMul", "TestScale"}) {
		t.Fatalf("got %v %q", got, why)
	}
}

func TestReplayingAnOlderChangeCarriesItsLinesToTheMap(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.edit("calc/calc.go", "return 0", "return 1")
	f.git("commit", "-q", "-am", "change")
	f.edit("calc/calc.go", "package calc", "package calc\n\n// a comment line that moves the code down\n")
	f.git("commit", "-q", "-am", "comment")
	ch, err := Classify(f.root, f.m, "HEAD~2", "HEAD~1")
	if err != nil {
		t.Fatal(err)
	}
	if sel := f.m.Select(ch, testimpact.Options{}); sel.All || !reflect.DeepEqual(sel.Run, []string{"TestNegative"}) {
		t.Fatalf("got %+v", sel)
	}
}
