// Package terms finds the words TERMS.md retires in the text a person or an agent reads.
//
// It reads the Go files that word the portal, the agent tools and the refusals, and the templates. make terms runs it
// first in make check and make ci, and the web tests run it too, so both read one list and print one message.
package terms

import (
	"fmt"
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

	templparser "github.com/a-h/templ/parser/v2"
)

// AllowFile is the list of texts that may keep a retired word, each with its reason, relative to the repository root.
const AllowFile = "internal/web/testdata/terms-allow.txt"

// Hint is the line that ends a failed check.
const Hint = "Reword it per TERMS.md, or add it to " + AllowFile + " with a reason."

func read(path string) (string, error) {
	raw, err := os.ReadFile(path)
	return string(raw), err
}

// words holds the retired words of TERMS.md, the only list of them, and the terms that replace each.
type words struct {
	pattern *regexp.Regexp
	use     map[string][]string
}

// loadWords builds one pattern from the "Never write" column of TERMS.md.
func loadWords(root string) (words, error) {
	doc, err := read(filepath.Join(root, "TERMS.md"))
	if err != nil {
		return words{}, err
	}
	w := words{use: map[string][]string{}}
	var quoted []string
	for _, row := range regexp.MustCompile(`(?m)^\|([^|]*)\|[^|]*\|([^|]*)\|$`).FindAllStringSubmatch(doc, -1) {
		term := strings.TrimSpace(row[1])
		for _, word := range strings.Split(row[2], ",") {
			if word = strings.TrimSpace(word); word != "" && word != "Never write" && !strings.HasPrefix(word, "--") {
				quoted = append(quoted, regexp.QuoteMeta(word))
				w.use[strings.ToLower(word)] = append(w.use[strings.ToLower(word)], term)
			}
		}
	}
	if len(quoted) == 0 {
		return words{}, fmt.Errorf("TERMS.md: no retired word in its Never write column")
	}
	w.pattern = regexp.MustCompile(`(?i)\b(` + strings.Join(quoted, "|") + `)s?\b`)
	return w, nil
}

// replacements are the terms to write for the retired word a match holds, which may end in the plural s.
func (w words) replacements(match string) []string {
	match = strings.ToLower(match)
	if t, ok := w.use[match]; ok {
		return t
	}
	return w.use[strings.TrimSuffix(match, "s")]
}

// rule is a jsonschema tag that jsonschema-go refuses as a description, such as enum=harness: rules, not text.
var rule = regexp.MustCompile("^[^ \t\n]*=")

// tagText is the text a struct field's tag shows: its jsonschema description, the field's text an agent reads, and its
// jsonschema_description, the hint the settings editors show for the YAML key.
func tagText(tag string) []string {
	var out []string
	if s := reflect.StructTag(tag).Get("jsonschema"); !rule.MatchString(s) {
		out = append(out, s)
	}
	if s := reflect.StructTag(tag).Get("jsonschema_description"); s != "" {
		out = append(out, s)
	}
	return out
}

// literals adds the text of each string literal under node that has a space and that keep takes, which leaves out
// names and routes. A struct field's tag adds the text tagText gives; every other literal adds itself whole.
func literals(fset *token.FileSet, node ast.Node, base int, keep func(string) bool, add func(int, string)) {
	tags := map[*ast.BasicLit]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		for _, s := range nodeText(n, tags) {
			if strings.Contains(s, " ") && keep(s) {
				add(base+fset.Position(n.Pos()).Line, s)
			}
		}
		return true
	})
}

// nodeText is the text of n: a field's tag through tagText, which it marks in tags, or a literal not so marked.
func nodeText(n ast.Node, tags map[*ast.BasicLit]bool) []string {
	switch n := n.(type) {
	case *ast.Field:
		if n.Tag == nil {
			return nil
		}
		tags[n.Tag] = true
		if s, err := strconv.Unquote(n.Tag.Value); err == nil {
			return tagText(s)
		}
	case *ast.BasicLit:
		if s, err := strconv.Unquote(n.Value); err == nil && !tags[n] {
			return []string{s}
		}
	}
	return nil
}

func every(string) bool { return true }

// refusal takes a refusal, the one text of cmd/portal a person or an agent reads.
func refusal(s string) bool { return strings.HasPrefix(s, "%w: ") }

func goFile(path string, keep func(string) bool, add func(int, string)) error {
	src, err := read(path)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	literals(fset, f, 0, keep, add)
	return nil
}

func walk(v reflect.Value, visit func(any)) {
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
		walk(k, visit)
	}
}

func templFile(path string, add func(int, string)) error {
	src, err := read(path)
	if err != nil {
		return err
	}
	tf, err := templparser.ParseString(src)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	walk(reflect.ValueOf(tf.Nodes), func(x any) { templNode(x, add) })
	return nil
}

// templNode adds the text a template node shows: its text, the attributes a reader sees, and the literals of its expressions.
func templNode(x any, add func(int, string)) {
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
			literals(fset, e, int(n.Range.From.Line), every, add)
		}
	}
}

// Files are the files, relative to the repository root, whose text a person or an agent reads. Of cmd/portal only the
// refusals are, through refusal: its other literals are error wraps, flag help and log lines.
func Files(root string) []string {
	var out []string
	for _, p := range []string{"internal/web/*.go", "internal/domain/*.go", "internal/adapter/yamlfile/*.go", "internal/web/*.templ", "cmd/portal/*.go"} {
		files, _ := filepath.Glob(filepath.Join(root, p))
		for _, f := range files {
			if rel, err := filepath.Rel(root, f); err == nil {
				out = append(out, filepath.ToSlash(rel))
			}
		}
	}
	return slices.DeleteFunc(out, func(f string) bool { return strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "_templ.go") })
}

// Scan adds each text of the file at path, relative to root, with the line it starts on.
func Scan(root, path string, add func(line int, text string)) error {
	full := filepath.Join(root, path)
	switch {
	case strings.HasSuffix(path, ".templ"):
		return templFile(full, add)
	case strings.HasPrefix(path, "cmd/portal/"):
		return goFile(full, refusal, add)
	default:
		return goFile(full, every, add)
	}
}

// allowed holds the allow file's entries, whose value says whether a hit used the entry.
type allowed map[[2]string]bool

// loadAllowed reads the allow file and says what is wrong with each line that is not 'path fragment # reason'.
func loadAllowed(root string) (allowed, []string, error) {
	text, err := read(filepath.Join(root, AllowFile))
	if err != nil {
		return nil, nil, err
	}
	a := allowed{}
	var problems []string
	for i, line := range strings.Split(text, "\n") {
		head, reason, _ := strings.Cut(strings.TrimSpace(line), " # ")
		file, fragment, _ := strings.Cut(head, " ")
		if head != "" && (strings.TrimSpace(reason) == "" || fragment == "") {
			problems = append(problems, fmt.Sprintf("%s:%d: want 'path fragment # reason'", AllowFile, i+1))
		}
		a[[2]string{file, fragment}] = fragment == ""
	}
	return a, problems, nil
}

// allows marks and reports each entry for path whose fragment overlaps the match m in text.
func (a allowed) allows(path, text string, m []int) (ok bool) {
	for e := range a {
		if e[0] == path && strings.Contains(text[max(0, m[0]-len(e[1])+1):min(len(text), m[1]+len(e[1])-1)], e[1]) {
			a[e], ok = true, true
		}
	}
	return ok
}

// bareWord is a fragment of letters alone, which exempts every hit of that word in its file.
var bareWord = regexp.MustCompile("^[A-Za-z_]+$")

// BareWords says which allow entries have one bare word as their fragment, which would let the word pass anywhere in
// its file, and not the one text the entry was written for.
func BareWords(root string) ([]string, error) {
	text, err := read(filepath.Join(root, AllowFile))
	if err != nil {
		return nil, err
	}
	var out []string
	for i, line := range strings.Split(text, "\n") {
		head, _, _ := strings.Cut(strings.TrimSpace(line), " # ")
		if _, fragment, _ := strings.Cut(head, " "); bareWord.MatchString(fragment) {
			out = append(out, fmt.Sprintf("%s:%d: fragment %q is one bare word: write enough of the text to name just that text", AllowFile, i+1, fragment))
		}
	}
	return out, nil
}

// clip shortens a text to what fits one line of a message.
func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 140 {
		return string(r[:140]) + "..."
	}
	return s
}

// Check returns what is wrong, one line each: a retired word with its file, line and the term to write, a line of the
// allow file that is malformed or names one bare word, and an allow entry that matches nothing.
func Check(root string) ([]string, error) {
	w, err := loadWords(root)
	if err != nil {
		return nil, err
	}
	allow, problems, err := loadAllowed(root)
	if err != nil {
		return nil, err
	}
	bare, err := BareWords(root)
	if err != nil {
		return nil, err
	}
	problems = append(problems, bare...)
	for _, f := range Files(root) {
		hits, err := w.hits(root, f, allow)
		if err != nil {
			return nil, err
		}
		problems = append(problems, hits...)
	}
	for e, used := range allow {
		if !used {
			problems = append(problems, fmt.Sprintf("%s: entry matches nothing, remove it: %s %q", AllowFile, e[0], e[1]))
		}
	}
	slices.Sort(problems)
	return problems, nil
}

// hits lists the retired words of the file at path that no allow entry covers, each with the term to write.
func (w words) hits(root, path string, allow allowed) ([]string, error) {
	var out []string
	err := Scan(root, path, func(line int, text string) {
		for _, m := range w.pattern.FindAllStringIndex(text, -1) {
			if allow.allows(path, text, m) {
				continue
			}
			use := "see TERMS.md"
			if t := w.replacements(text[m[0]:m[1]]); len(t) > 0 {
				use = "write " + strings.Join(t, " or ")
			}
			out = append(out, fmt.Sprintf("%s:%d: retired word %q, %s: %q", path, line+strings.Count(text[:m[0]], "\n"), text[m[0]:m[1]], use, clip(text)))
		}
	})
	return out, err
}
