package gotest

import (
	"testing"

	"github.com/IniZio/moor/internal/testimpact"
)

func mentionsWalk(t *testing.T, file, src string) bool {
	t.Helper()
	fi, err := scanFile(file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range fi.Scopes {
		for _, m := range sc.Mentions {
			if m.Name == testimpact.WalkName {
				return true
			}
		}
	}
	return false
}

func TestProductionCodeWalksOnlyWhenItScansADirectory(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, body string
		want       bool
	}{
		{"opening a configured folder", "func f(d string) { _ = os.DirFS(d) }", false},
		{"reading a folder", "func f(d string) { _, _ = os.ReadDir(d) }", false},
		{"walking a folder", "func f(d string) { _ = filepath.WalkDir(d, nil) }", true},
		{"a glob", "func f() { _, _ = filepath.Glob(\"*.go\") }", true},
		{"a program in production code", "func f() { _ = exec.Command(\"sh\") }", false},
	}
	for _, c := range cases {
		got := mentionsWalk(t, "a.go", "package a\n\nimport (\n\t\"os\"\n\t\"path/filepath\"\n)\n\nvar _ = os.Args\nvar _ = filepath.Join\n\n"+c.body+"\n")
		if got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestATestRunningGitOrAProgramByVariableIsNotAWalk(t *testing.T) {
	t.Parallel()
	for _, call := range []string{"exec.Command(\"git\")", "exec.Command(name)"} {
		src := "package a\n\nimport \"os/exec\"\n\nvar name = \"x\"\n\nfunc helper() { _ = " + call + " }\n"
		if mentionsWalk(t, "a_test.go", src) {
			t.Errorf("%s was marked", call)
		}
	}
}

func TestATestWalksWhenItReadsRunsOrOpensTheRealFileSystem(t *testing.T) {
	t.Parallel()
	for _, call := range []string{"os.ReadDir(\".\")", "os.DirFS(\".\")", "exec.Command(\"sh\")", "exec.CommandContext(nil, \"make\")"} {
		src := "package a\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nvar _ = os.Args\nvar _ = exec.ErrDot\n\nfunc helper() { _ = " + call + " }\n"
		if !mentionsWalk(t, "a_test.go", src) {
			t.Errorf("%s in a test file was not marked", call)
		}
	}
}
