package web

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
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
	return regexp.MustCompile(`(?i)\b(` + strings.Join(words, "|") + `)s?\b`)
}

// termsRule is a jsonschema tag that jsonschema-go refuses as a description, such as enum=harness: rules, not text.
var termsRule = regexp.MustCompile("^[^ \t\n]*=")

// termsText is the text a struct field's tag shows: its jsonschema description, the field's text an agent reads, and its
// jsonschema_description, the hint the settings editors show for the YAML key.
func termsText(tag string) []string {
	var out []string
	if s := reflect.StructTag(tag).Get("jsonschema"); !termsRule.MatchString(s) {
		out = append(out, s)
	}
	if s := reflect.StructTag(tag).Get("jsonschema_description"); s != "" {
		out = append(out, s)
	}
	return out
}

// termsLiterals adds the text of each string literal under node that has a space and that keep takes, which leaves out
// names and routes. A struct field's tag adds the text termsText gives; every other literal adds itself whole.
func termsLiterals(fset *token.FileSet, node ast.Node, base int, keep func(string) bool, add func(int, string)) {
	tags := map[*ast.BasicLit]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		for _, s := range termsNodeText(n, tags) {
			if strings.Contains(s, " ") && keep(s) {
				add(base+fset.Position(n.Pos()).Line, s)
			}
		}
		return true
	})
}

// termsNodeText is the text of n: a field's tag through termsText, which it marks in tags, or a literal not so marked.
func termsNodeText(n ast.Node, tags map[*ast.BasicLit]bool) []string {
	switch n := n.(type) {
	case *ast.Field:
		if n.Tag == nil {
			return nil
		}
		tags[n.Tag] = true
		if s, err := strconv.Unquote(n.Tag.Value); err == nil {
			return termsText(s)
		}
	case *ast.BasicLit:
		if s, err := strconv.Unquote(n.Value); err == nil && !tags[n] {
			return []string{s}
		}
	}
	return nil
}

func termsAll(string) bool { return true }

// termsRefusal takes a refusal, the one text of cmd/portal a person or an agent reads.
func termsRefusal(s string) bool { return strings.HasPrefix(s, "%w: ") }

func termsGoFile(t *testing.T, path string, keep func(string) bool, add func(int, string)) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, termsRead(path), parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	termsLiterals(fset, f, 0, keep, add)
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
				termsLiterals(fset, e, int(n.Range.From.Line), termsAll, add)
			}
		}
	})
}

// termsFiles are the files whose text a person or an agent reads. Of cmd/portal only the refusals are, through termsRefusal:
// its other literals are error wraps, flag help and log lines.
func termsFiles() []string {
	var out []string
	for _, p := range []string{"internal/web/*.go", "internal/domain/*.go", "internal/adapter/yamlfile/*.go", "internal/web/*.templ", "cmd/portal/*.go"} {
		files, _ := filepath.Glob("../../" + p)
		out = append(out, files...)
	}
	return slices.DeleteFunc(out, func(f string) bool { return strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "_templ.go") })
}

func termsScan(t *testing.T, f string, add func(int, string)) {
	switch {
	case strings.HasSuffix(f, ".templ"):
		termsTemplFile(t, f, add)
	case strings.HasPrefix(f, "../../cmd/portal/"):
		termsGoFile(t, f, termsRefusal, add)
	default:
		termsGoFile(t, f, termsAll, add)
	}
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

// termsBareWord is a fragment of letters alone, which exempts every hit of that word in its file.
var termsBareWord = regexp.MustCompile("^[A-Za-z_]+$")

// TestTermsAllowNamesTexts fails when an allow entry's fragment is one bare word, which would let the word pass anywhere
// in its file, and not the one text it was written for.
func TestTermsAllowNamesTexts(t *testing.T) {
	t.Parallel()
	for i, line := range strings.Split(termsRead("testdata/terms-allow.txt"), "\n") {
		head, _, _ := strings.Cut(strings.TrimSpace(line), " # ")
		if _, fragment, _ := strings.Cut(head, " "); termsBareWord.MatchString(fragment) {
			t.Errorf("terms-allow.txt:%d: fragment %q is one bare word: write enough of the text to name just that text", i+1, fragment)
		}
	}
}

// TestPortalTextKeepsRetiredTermsOut fails when text a person or an agent reads uses a word TERMS.md retires.
func TestPortalTextKeepsRetiredTermsOut(t *testing.T) {
	c := newTermsCheck(t)
	for _, f := range termsFiles() {
		termsScan(t, f, c.report(strings.TrimPrefix(f, "../../")))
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

// termsHints returns every string under a key named description, which an editor shows as a hint.
func termsHints(v any) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		if d, ok := v["description"].(string); ok {
			out = append(out, d)
		}
		for _, x := range v {
			out = append(out, termsHints(x)...)
		}
	case []any:
		for _, x := range v {
			out = append(out, termsHints(x)...)
		}
	}
	return out
}

// termsSchemaHints returns the hints of each schema file an editor loads, by file.
func termsSchemaHints(t *testing.T) map[string][]string {
	files, _ := filepath.Glob("static/schema/*.schema.json")
	if len(files) == 0 {
		t.Fatal("no file matches static/schema/*.schema.json")
	}
	out := map[string][]string{}
	for _, f := range files {
		var doc any
		if err := json.Unmarshal([]byte(termsRead(f)), &doc); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out[f] = termsHints(doc)
	}
	return out
}

// TestTheTermsCheckReadsEveryEditorHint fails when a description of a schema file is a text the terms check never reads.
func TestTheTermsCheckReadsEveryEditorHint(t *testing.T) {
	t.Parallel()
	read := map[string]bool{}
	for _, f := range termsFiles() {
		termsScan(t, f, func(_ int, s string) { read[s] = true })
	}
	byFile := termsSchemaHints(t)
	total, unread := 0, 0
	for _, f := range slices.Sorted(maps.Keys(byFile)) {
		total += len(byFile[f])
		for _, h := range byFile[f] {
			if !read[h] {
				unread++
				t.Errorf("internal/web/%s: the terms check never reads the hint %q", f, h)
			}
		}
	}
	if unread > 0 {
		t.Log("Write the hint as a jsonschema_description tag or a string literal in a file termsFiles lists, with two words or more, or add its file to termsFiles.")
	}
	if total == 0 {
		t.Error("the schema files hold no hint. Run make generate, then check that termsHints still finds the description keys.")
	}
}
