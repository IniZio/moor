package runner

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// typedSite is a function that types lines into an agent's terminal: how many sends it holds, the lines moor builds
// itself that it types, and, for one that types other lines too, whose they are.
type typedSite struct {
	sends  int
	moor   []string
	others string
}

// typedSites are every place in domain, machine, conversation and runner that types a line into a terminal, by a
// wire.TermSend or a Type call, by file and function.
func typedSites() map[string]typedSite {
	ended := func(p domain.CommandPhase) string {
		return domain.Command{Run: 1, Box: domain.MainBox, N: 1, Phase: p, Code: 2}.Line()
	}
	none, _ := domain.StartsEndedLine(nil, nil)
	some, _ := domain.StartsEndedLine([]domain.Task{{ID: "t2", State: domain.Done}}, nil)
	answer := domain.Ask{ID: 3, Answer: "yes"}.AnswerLine()
	return map[string]typedSite{
		"machine/command.go:tellCommands":  {sends: 1, moor: []string{ended(domain.CommandEnded), ended(domain.CommandKilled), ended(domain.CommandGone)}},
		"machine/slots.go:typeWakeLine":    {sends: 1, moor: []string{none, some}},
		"machine/slotback.go:typeSlotBack": {sends: 2, moor: []string{answer, domain.SlotBackLine}},
		"machine/heldlines.go:handHeld":    {sends: 1, others: "a person's held line"},
		"machine/term.go:typeLine":         {sends: 1, others: "what Type and TypeHeld are given"},
		"machine/review.go:typeReview":     {sends: 1, others: "the review prompt, a saved task's own words, which the page folds by its text"},
		"conversation/say.go:typeAs":       {sends: 1, moor: []string{answer}, others: "a person's line"},
		"runner/term.go:typeOrHold":        {sends: 1, moor: []string{PromptFileLine, RestartLine, ReopenLine, ResumeLine}, others: "the prompt and a person's line"},
		"runner/term.go:typeHeldLines":     {sends: 1, moor: []string{PromptFileLine, RestartLine, ReopenLine, ResumeLine}, others: "the prompt and a person's line"},
	}
}

// TestEveryLineMoorTypesItselfReadsAsMoors walks the code for each place that types into a terminal, and fails on one
// typedSites does not name, so a new sender is listed here with the lines it builds, and each of those reads as moor's.
func TestEveryLineMoorTypesItselfReadsAsMoors(t *testing.T) {
	t.Parallel()
	want := typedSites()
	got := sendSites(t, "../domain", "../machine", "../conversation", ".")
	if !maps.EqualFunc(got, want, func(n int, s typedSite) bool { return n == s.sends }) {
		t.Errorf("places that type into a terminal = %v; list each in typedSites with the lines it builds, and add a new kind of moor line to movedPrefixes in internal/domain/typedbymoor.go", got)
	}
	for site, s := range want {
		for _, line := range s.moor {
			if !(domain.MessageData{Role: domain.RolePerson, Source: domain.SourceTranscript, Text: line}).ByMoor() {
				t.Errorf("%s types %q, which reads as a person's", site, line)
			}
		}
	}
}

// sendSites counts the wire.TermSend values and Type calls of each function in the non-test Go files of dirs.
func sendSites(t *testing.T, dirs ...string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, dir := range dirs {
		paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range slices.DeleteFunc(paths, func(p string) bool { return strings.HasSuffix(p, "_test.go") }) {
			countSends(t, p, out)
		}
	}
	return out
}

func countSends(t *testing.T, path string, out map[string]int) {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(path)
	name := filepath.Base(filepath.Dir(abs)) + "/" + filepath.Base(path)
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
			if n := sendsIn(fn.Body); n > 0 {
				out[name+":"+fn.Name.Name] += n
			}
		}
	}
}

// sendsIn counts the wire.TermSend values and the Type calls of three or more arguments in a function body.
func sendsIn(body ast.Node) int {
	n := 0
	ast.Inspect(body, func(x ast.Node) bool {
		switch v := x.(type) {
		case *ast.CompositeLit:
			if s, ok := v.Type.(*ast.SelectorExpr); ok && s.Sel.Name == "TermSend" {
				n++
			}
		case *ast.CallExpr:
			if s, ok := v.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Type" && len(v.Args) >= 3 {
				n++
			}
		}
		return true
	})
	return n
}
