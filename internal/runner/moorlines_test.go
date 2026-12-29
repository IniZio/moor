package runner

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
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

// typedSites are every place in internal and cmd that types a line into a terminal, by a wire.TermSend or a Type
// call, by file and function.
func typedSites() map[string]typedSite {
	ended := func(p domain.CommandPhase) string {
		return domain.Command{Run: 1, Box: domain.MainBox, N: 1, Phase: p, Code: 2}.Line()
	}
	none, _ := domain.StartsEndedLine(nil, nil)
	some, _ := domain.StartsEndedLine([]domain.Task{{ID: "t2", State: domain.Done}}, nil)
	answer := domain.Ask{ID: 3, Answer: "yes"}.AnswerLine()
	revived := func(summary bool) string {
		note := domain.NoteData{Text: domain.NoteText(domain.PhaseRevived, domain.RevivedWords(summary, true))}
		data, _ := json.Marshal(note)
		_, line, _ := domain.RevivedOwed(1, []domain.EventRow{{Seq: 1, Kind: domain.KindNote, Data: data}})
		return line
	}
	return map[string]typedSite{
		"machine/command.go:tellCommands":  {sends: 1, moor: []string{ended(domain.CommandEnded), ended(domain.CommandKilled), ended(domain.CommandGone)}},
		"machine/slots.go:typeWakeLine":    {sends: 1, moor: []string{none, some}},
		"machine/slotback.go:typeSlotBack": {sends: 2, moor: []string{answer, domain.SlotBackLine, domain.SlotBackStoppedLine}},
		"machine/heldlines.go:handHeld":    {sends: 1, others: "a person's held line"},
		"machine/term.go:typeLine":         {sends: 1, others: "what Type and TypeHeld are given"},
		"machine/review.go:typeReview":     {sends: 1, moor: []string{domain.ReviewLine("check it")}},
		"machine/revive.go:typeRevived":    {sends: 1, moor: []string{revived(false), revived(true)}},
		"conversation/say.go:HandHeld":     {sends: 1, others: "a person's held line"},
		"conversation/say.go:typeAs":       {sends: 1, moor: []string{answer}, others: "a person's line"},
		"runner/term.go:typeOrHold":        {sends: 1, moor: []string{PromptFileLine, RestartLine, ReopenLine, ResumeLine, RevivedLine}, others: "the prompt and a person's line"},
		"runner/term.go:typeHeldLines":     {sends: 1, moor: []string{PromptFileLine, RestartLine, ReopenLine, ResumeLine, RevivedLine}, others: "the prompt and a person's line"},
		"web/screenseat.go:screenHands":    {sends: 1, moor: []string{domain.ScreenLine(domain.KindScreenTaken, "Ana", domain.MainBox), domain.ScreenLine(domain.KindScreenReturned, "Ana", domain.MainBox)}},
	}
}

// TestEveryLineMoorTypesItselfReadsAsMoors walks the code for each place that types into a terminal, and fails on one
// typedSites does not name, so a new sender is listed here with the lines it builds, and each of those reads as moor's.
func TestEveryLineMoorTypesItselfReadsAsMoors(t *testing.T) {
	t.Parallel()
	want := typedSites()
	got := sendSites(t)
	if !maps.EqualFunc(got, want, func(texts []string, s typedSite) bool { return len(texts) == s.sends }) {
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

// TestNoLineMoorTypesIsATasksStoredTextAsItIs fails on a place that types a task's stored text, such as its review
// prompt, bare: such a text has no fixed opening, so ByMoor cannot tell it from a person's line.
func TestNoLineMoorTypesIsATasksStoredTextAsItIs(t *testing.T) {
	t.Parallel()
	stored := map[string]bool{}
	for f := range reflect.TypeFor[domain.Task]().Fields() {
		stored[f.Name] = f.Type.Kind() == reflect.String
	}
	for site, texts := range sendSites(t) {
		for _, text := range texts {
			if dot := strings.LastIndex(text, "."); dot > 0 && !strings.ContainsAny(text, "()") && stored[text[dot+1:]] {
				t.Errorf("%s types %s as it is stored; open it with words of moor's own in internal/domain, and list them in movedPrefixes", site, text)
			}
		}
	}
}

// sendSites gives the text each wire.TermSend value and Type call types, as written, by function, over the non-test Go
// files of internal and cmd.
func sendSites(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			countSends(t, p, out)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func countSends(t *testing.T, path string, out map[string][]string) {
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
			if texts := sendsIn(fn.Body); len(texts) > 0 {
				out[name+":"+fn.Name.Name] = append(out[name+":"+fn.Name.Name], texts...)
			}
		}
	}
}

// sendsIn gives the text of each wire.TermSend value and each Type or TypeHeld call of three or more arguments in a
// function body.
func sendsIn(body ast.Node) []string {
	var texts []string
	ast.Inspect(body, func(x ast.Node) bool {
		switch v := x.(type) {
		case *ast.CompositeLit:
			if s, ok := v.Type.(*ast.SelectorExpr); ok && s.Sel.Name == "TermSend" {
				texts = append(texts, termSendText(v))
			}
		case *ast.CallExpr:
			if typeCall(v) {
				texts = append(texts, types.ExprString(v.Args[2]))
			}
		}
		return true
	})
	return texts
}

func termSendText(v *ast.CompositeLit) string {
	for _, e := range v.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok && types.ExprString(kv.Key) == "Text" {
			return types.ExprString(kv.Value)
		}
	}
	return ""
}

func typeCall(v *ast.CallExpr) bool {
	s, ok := v.Fun.(*ast.SelectorExpr)
	return ok && (s.Sel.Name == "Type" || s.Sel.Name == "TypeHeld") && len(v.Args) >= 3
}
