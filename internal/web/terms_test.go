package web

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	templparser "github.com/a-h/templ/parser/v2"
)

func termsRead(path string) string {
	raw, _ := os.ReadFile(path)
	return string(raw)
}

// termsPattern builds one pattern from the "Never write" column of TERMS.md, the only list of retired words.
func termsPattern() *regexp.Regexp {
	var words []string
	for _, row := range regexp.MustCompile(`(?m)^\|[^|]*\|[^|]*\|([^|]*)\|$`).FindAllStringSubmatch(termsRead("../../TERMS.md"), -1) {
		for _, w := range strings.Split(row[1], ",") {
			if w = strings.TrimSpace(w); w != "" && w != "Never write" && !strings.HasPrefix(w, "--") {
				words = append(words, regexp.QuoteMeta(w))
			}
		}
	}
	return regexp.MustCompile(`(?i)\b(` + strings.Join(words, "|") + `)\b`)
}

// termsRule is a jsonschema tag that jsonschema-go refuses as a description, such as enum=harness: rules, not text.
var termsRule = regexp.MustCompile("^[^ \t\n]*=")

// termsText is the text a literal shows: of a struct tag only the jsonschema description, the field's text an agent reads.
func termsText(s string) string {
	if !strings.Contains(s, `:"`) {
		return s
	}
	if s = reflect.StructTag(s).Get("jsonschema"); termsRule.MatchString(s) {
		return ""
	}
	return s
}

// termsLiterals adds the text of each string literal under node that has a space, which leaves out names and routes.
func termsLiterals(fset *token.FileSet, node ast.Node, base int, add func(int, string)) {
	ast.Inspect(node, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok {
			if s, err := strconv.Unquote(lit.Value); err == nil && strings.Contains(s, " ") {
				add(base+fset.Position(lit.Pos()).Line, termsText(s))
			}
		}
		return true
	})
}

func termsGoFile(t *testing.T, path string, add func(int, string)) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, termsRead(path), parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	termsLiterals(fset, f, 0, add)
}

func termsWalk(v reflect.Value, visit func(any)) {
	var kids []reflect.Value
	switch v.Kind() { //nolint:exhaustive // only these kinds hold parse nodes
	case reflect.Pointer, reflect.Interface:
		kids = append(kids, v.Elem())
	case reflect.Slice:
		for i := range v.Len() {
			kids = append(kids, v.Index(i))
		}
	case reflect.Struct:
		visit(v.Interface())
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				kids = append(kids, v.Field(i))
			}
		}
	}
	for _, k := range kids {
		termsWalk(k, visit)
	}
}

func termsTemplFile(t *testing.T, path string, add func(int, string)) {
	tf, err := templparser.ParseString(termsRead(path))
	if err != nil {
		t.Fatal(err)
	}
	termsWalk(reflect.ValueOf(tf.Nodes), func(x any) {
		switch n := x.(type) {
		case templparser.Text:
			add(int(n.Range.From.Line)+1, n.Value)
		case templparser.ConstantAttribute:
			if k := n.Key.String(); k == "title" || k == "alt" || k == "placeholder" || strings.HasPrefix(k, "aria-") {
				add(int(n.Range.From.Line)+1, n.Value)
			}
		case templparser.Expression:
			fset := token.NewFileSet()
			if e, err := parser.ParseExprFrom(fset, "", n.Value, 0); err == nil {
				termsLiterals(fset, e, int(n.Range.From.Line), add)
			}
		}
	})
}

func termsFiles() []string {
	var out []string
	for _, p := range []string{"internal/web/*.go", "internal/domain/*.go", "internal/adapter/yamlfile/*.go", "internal/web/*.templ"} {
		files, _ := filepath.Glob("../../" + p)
		out = append(out, files...)
	}
	return slices.DeleteFunc(out, func(f string) bool { return strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "_templ.go") })
}

// termsCheck holds the retired-word pattern and the allow list, whose map value says whether a hit used the entry.
type termsCheck struct {
	t       *testing.T
	retired *regexp.Regexp
	allowed map[[2]string]bool
}

func newTermsCheck(t *testing.T) termsCheck {
	c := termsCheck{t, termsPattern(), map[[2]string]bool{}}
	for i, line := range strings.Split(termsRead("testdata/terms-allow.txt"), "\n") {
		head, reason, _ := strings.Cut(strings.TrimSpace(line), " # ")
		file, fragment, _ := strings.Cut(head, " ")
		if head != "" && (strings.TrimSpace(reason) == "" || fragment == "") {
			t.Errorf("terms-allow.txt:%d: want 'path fragment # reason'", i+1)
		}
		c.allowed[[2]string{file, fragment}] = fragment == ""
	}
	return c
}

// allows marks and reports each entry for path whose fragment overlaps the match m in text.
func (c termsCheck) allows(path, text string, m []int) (ok bool) {
	for e := range c.allowed {
		if e[0] == path && strings.Contains(text[max(0, m[0]-len(e[1])+1):min(len(text), m[1]+len(e[1])-1)], e[1]) {
			c.allowed[e], ok = true, true
		}
	}
	return ok
}

func (c termsCheck) report(path string) func(int, string) {
	return func(line int, text string) {
		for _, m := range c.retired.FindAllStringIndex(text, -1) {
			if !c.allows(path, text, m) {
				c.t.Errorf("%s:%d: retired word %q in %q", path, line+strings.Count(text[:m[0]], "\n"), text[m[0]:m[1]], strings.TrimSpace(text))
			}
		}
	}
}

// TestPortalTextKeepsRetiredTermsOut fails when person-visible text uses a word TERMS.md retires.
func TestPortalTextKeepsRetiredTermsOut(t *testing.T) {
	c := newTermsCheck(t)
	for _, f := range termsFiles() {
		scan := termsGoFile
		if strings.HasSuffix(f, ".templ") {
			scan = termsTemplFile
		}
		scan(t, f, c.report(strings.TrimPrefix(f, "../../")))
	}
	for e, used := range c.allowed {
		if !used {
			t.Errorf("terms-allow.txt: entry matches nothing, remove it: %s %q", e[0], e[1])
		}
	}
	if t.Failed() {
		t.Log("Reword it per TERMS.md, or add it to internal/web/testdata/terms-allow.txt with a reason.")
	}
}
