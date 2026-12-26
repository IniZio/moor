package domain

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// cellReader reads one cell of a column that is not empty: the text it draws to, or how it breaks the column's type.
type cellReader func(c Column, n int, v any, has func(string) bool) (string, []string)

// columnKind is what each column type means: how Rules says it and how a cell of it is read.
type columnKind struct {
	rule func(c Column) string
	read cellReader
}

func ruleText(s string) func(Column) string { return func(Column) string { return s } }

var columnKinds = map[ColumnType]columnKind{
	ColumnText:   {ruleText("text"), textCell(func(_ Column, _ int, s, _ string) (string, []string) { return s, nil })},
	ColumnNumber: {ruleText("a number"), readNumber},
	ColumnDate:   {ruleText("a date written as 2026-12-26"), textCell(readDate)},
	ColumnChoice: {func(c Column) string { return "one of " + c.of.List() }, textCell(readChoice)},
	ColumnFiles:  {ruleText("paths of files in the same publish, a JSON list or, in a .csv, separated by semicolons"), readFiles},
	ColumnLink:   {ruleText("a full http or https address"), textCell(readLink)},
}

// jsonKind names a JSON value that is not text, as a refusal says it.
func jsonKind(v any) string {
	switch v.(type) {
	case json.Number:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "list"
	default:
		return "nested object"
	}
}

// read is the text a cell draws to: text as written, a word as declared, files joined with "; ", others trimmed. msg
// says how the value breaks the column's type.
func (c Column) read(n int, v any, has func(string) bool) (string, []string) {
	if v == nil {
		return "", nil
	}
	return columnKinds[c.typ].read(c, n, v, has)
}

// textCell reads a cell that must be text: f gets the text as written and trimmed, and never a blank one.
func textCell(f func(c Column, n int, s, t string) (string, []string)) cellReader {
	return func(c Column, n int, v any, _ func(string) bool) (string, []string) {
		s, ok := v.(string)
		if !ok {
			return "", []string{fmt.Sprintf("row %d has %s as a %s: write it as text", n, c.name, jsonKind(v))}
		}
		t := strings.TrimSpace(s)
		if t == "" {
			return "", nil
		}
		return f(c, n, s, t)
	}
}

func readNumber(c Column, n int, v any, _ func(string) bool) (string, []string) {
	switch x := v.(type) {
	case json.Number:
		return x.String(), nil
	case string:
		t := strings.TrimSpace(x)
		if _, err := strconv.ParseFloat(t, 64); err != nil && t != "" {
			return "", []string{fmt.Sprintf("row %d has %s %q, which is not a number", n, c.name, x)}
		}
		return t, nil
	default:
		return "", []string{fmt.Sprintf("row %d has %s %q, which is not a number", n, c.name, fmt.Sprint(v))}
	}
}

func readDate(c Column, n int, s, t string) (string, []string) {
	if _, err := time.Parse(time.DateOnly, t); err != nil {
		return "", []string{fmt.Sprintf("row %d has %s %q, which is not a date: write it as 2026-12-26", n, c.name, s)}
	}
	return t, nil
}

func readLink(c Column, n int, s, t string) (string, []string) {
	if !webLink(t) {
		return "", []string{fmt.Sprintf("row %d has %s %q, which is not a link: write a full http or https address", n, c.name, s)}
	}
	return t, nil
}

// webLink says s is a full http or https address: the scheme in any case, a host, and no space or control character.
func webLink(s string) bool {
	lower := strings.ToLower(s)
	var rest string
	switch {
	case strings.HasPrefix(lower, "https://"):
		rest = s[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		rest = s[len("http://"):]
	default:
		return false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	host := rest[strings.LastIndexByte(rest, '@')+1:]
	return host != "" && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func readChoice(c Column, n int, s, t string) (string, []string) {
	w, ok := c.of.find(t)
	if !ok {
		return "", []string{fmt.Sprintf("row %d has %s %q, which is not one of %s", n, c.name, s, c.of.List())}
	}
	return w.Word, nil
}

func readFiles(c Column, n int, v any, has func(string) bool) (string, []string) {
	paths, problems, ok := c.filePaths(n, v)
	if !ok {
		return "", problems
	}
	var kept []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if has == nil || !has(p) {
			problems = append(problems, fmt.Sprintf("row %d has %s %q, which is not a file of this publish: put the file in the folder and name its path inside it", n, c.name, p))
		}
		kept = append(kept, p)
	}
	return strings.Join(kept, "; "), problems
}

// filePaths are the paths a files cell names, untrimmed: a text split on ";" or each text of a JSON list. ok is false
// when the cell is neither.
func (c Column) filePaths(n int, v any) (paths, problems []string, ok bool) {
	switch x := v.(type) {
	case string:
		return strings.Split(x, ";"), nil, true
	case []any:
		for _, item := range x {
			s, isText := item.(string)
			if !isText {
				problems = append(problems, fmt.Sprintf("row %d has %s as a %s: write it as text", n, c.name, jsonKind(item)))
				continue
			}
			paths = append(paths, s)
		}
		return paths, problems, true
	default:
		return nil, []string{fmt.Sprintf("row %d has %s as a %s: write it as text", n, c.name, jsonKind(v))}, false
	}
}
