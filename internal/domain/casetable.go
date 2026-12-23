package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// CaseRow is one row of a case table: a markdown table whose first header is "Case" and whose last is "Result", with
// the evidence columns between. Case is the id the Case cell reads as plain text, Result the task's word the Result
// cell holds, as the task's spec spells it, and Group the text of the nearest heading above the table, "" when there
// is none. Note is what the Result cell says after its word, after a break, one line for each break. Caveats are what
// the first line holds in brackets after the word, in the order written, each once, nil when none.
type CaseRow struct {
	Case    string
	Result  string
	Outcome Outcome
	Group   string
	Note    string
	Caveats []string
}

// CaseTableRules tells an agent how to write a report's case tables with words, in the words the publish tool shows it.
func CaseTableRules(words ResultWords) string {
	words = words.OrDefault()
	var blocked []string
	for _, w := range words {
		if w.Outcome == OutcomeBlocked {
			blocked = append(blocked, w.Word)
		}
	}
	rules := "A .md report gives its case results as markdown tables whose first column is Case, the case's stable id, " +
		"and whose last is Result, one of this task's result words: " + words.List() + ". The columns between hold the " +
		"evidence. A Result cell may carry a note after its word, after a <br>; the word is the cell's first line. The word may carry caveats in brackets after it, as in `Pass (on replay)`, and moor counts each in the counts line. The nearest heading above a table names its group. Each case id appears once. "
	if len(blocked) > 0 {
		rules += "A case whose result is " + strings.Join(blocked, " or ") + " needs a section headed exactly by its id " +
			"that says what unblocks it. "
	}
	return rules + "moor adds the counts; a report whose case tables break these rules is refused with the reason. " +
		"To add a result word, call propose with target task_spec and the word under results."
}

// ErrCaseTable is the reason a report or summary is refused when its case tables break the contract. The refusal names
// each row and the rule it breaks.
var ErrCaseTable = errors.New("the case tables are wrong")

// caseTableError is ErrCaseTable with each problem, said of subject: a report or a summary.
type caseTableError struct {
	subject  string
	problems []string
}

func (e caseTableError) Error() string {
	return "the " + e.subject + "'s case tables are wrong: " + strings.Join(e.problems, "; ") +
		". Fix the " + e.subject + " and publish again"
}
func (e caseTableError) Is(target error) bool { return target == ErrCaseTable }

// caseDoc is what a document's case tables hold: every row as written, in order, with where it sits, the plain text of
// each heading, and each table's problem that no row names.
type caseDoc struct {
	words    ResultWords
	rows     []placedRow
	headings map[string]bool
	problems []string
}

// placedRow is a row with the line of its table's group heading, -1 when none, and how a refusal names its place.
type placedRow struct {
	CaseRow
	header  []string
	cells   []string
	heading int
	where   string
	raw     string
	known   bool
}

var (
	tableSeparator = regexp.MustCompile(`^:?-+:?$`)
	atxHeading     = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	fenceOpen      = regexp.MustCompile(`^ {0,3}(\x60{3,}|~{3,})`)
	mdLink         = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
)

// readCases reads every case table of doc against a task's result words, the defaults when it lists none. A table
// inside a fenced code block is code, not a table.
func readCases(doc string, words ResultWords) caseDoc {
	d := caseDoc{words: words.OrDefault(), headings: map[string]bool{}}
	lines := strings.Split(doc, "\n")
	heading, group := -1, ""
	var code fence
	for i := 0; i < len(lines); i++ {
		if code.skips(lines[i]) {
			continue
		}
		if m := atxHeading.FindStringSubmatch(lines[i]); m != nil {
			heading, group = i, plainText(m[2])
			d.headings[group] = true
			continue
		}
		if header, body, end := tableAt(lines, i); header != nil {
			d.addTable(header, body, heading, group)
			i = end - 1
		}
	}
	return d
}

// fence follows the fenced code blocks of a document, line by line.
type fence struct{ open string }

// skips says line opens a fenced code block, closes one or sits inside one.
func (f *fence) skips(line string) bool {
	m := fenceOpen.FindStringSubmatch(line)
	switch {
	case m == nil:
		return f.open != ""
	case f.open == "":
		f.open = m[1]
	case m[1][0] == f.open[0] && len(m[1]) >= len(f.open):
		f.open = ""
	}
	return true
}

// tableAt reads the table whose header row is lines[i]: its header cells, its rows' cells and the index just past it.
// header is nil when lines[i] opens no table.
func tableAt(lines []string, i int) (header []string, body [][]string, end int) {
	header = tableCells(lines[i])
	if header == nil || i+1 >= len(lines) || !isSeparator(lines[i+1], len(header)) {
		return nil, nil, i
	}
	for end = i + 2; end < len(lines) && isTableLine(lines[end]); end++ {
		body = append(body, tableCells(lines[end]))
	}
	return header, body, end
}

func (d *caseDoc) addTable(header []string, body [][]string, heading int, group string) {
	first, last := header[0] == "Case", header[len(header)-1] == "Result"
	if len(header) < 2 {
		if first || last {
			d.problems = append(d.problems, "the case table "+under(group)+" has one column: a case table starts with a "+
				"Case column and ends with a Result column, with the evidence columns between")
		}
		return
	}
	if !first || !last {
		return
	}
	for n, cells := range body {
		cell := func(i int) string {
			if i < len(cells) {
				return cells[i]
			}
			return ""
		}
		raw, note := firstLine(cell(len(header)-1)), noteAfterWord(cell(len(header)-1))
		word, caveats, known := d.words.read(raw)
		d.rows = append(d.rows, placedRow{
			CaseRow: CaseRow{Case: plainText(cell(0)), Result: word.Word, Outcome: word.Outcome, Group: group, Note: note, Caveats: caveats},
			header:  header,
			cells:   plainCells(cells, len(header), word.Word),
			heading: heading, where: "row " + strconv.Itoa(n+1) + " of the case table " + under(group), raw: raw, known: known,
		})
	}
}

func under(group string) string {
	if group == "" {
		return "above the first heading"
	}
	return "under " + strconv.Quote(group)
}

// lineBreak is the break an agent writes inside a table cell.
var lineBreak = regexp.MustCompile(`(?i)<br\s*/?>`)

// firstLine is the text of a Result cell before its first break: its word. What follows is a note that moor leaves
// as written.
func firstLine(cell string) string {
	line, _, _ := strings.Cut(lineBreak.ReplaceAllString(cell, "\n"), "\n")
	return strings.TrimSpace(line)
}

// noteAfterWord is what a Result cell says after the break that ends its word, empty when it says nothing more.
func noteAfterWord(cell string) string {
	at := lineBreak.FindStringIndex(cell)
	if at == nil {
		return ""
	}
	lines := strings.Split(lineBreak.ReplaceAllString(cell[at[1]:], "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool { return l == "" }), "\n")
}

// cellText is a Result cell as one word: any emoji and bold marks dropped and its spaces made single.
func cellText(cell string) string {
	return strings.Join(strings.Fields(strings.Map(dropMark, cell)), " ")
}

// plainText is the text a reader sees of inline markdown: a link's text, a code span's text, no bold marks.
func plainText(s string) string {
	s = mdLink.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("`", "", "**", "").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// check names every row that breaks a rule, and how to fix it.
func (d caseDoc) check() []string {
	problems := d.problems
	first := map[string]string{}
	for _, r := range d.rows {
		problems = append(problems, d.rowProblems(r, first)...)
	}
	return problems
}

// rowProblems names the rules r breaks. first holds where each case id was first seen, and takes r's.
func (d caseDoc) rowProblems(r placedRow, first map[string]string) []string {
	var out []string
	if !r.known {
		name := r.where
		if r.Case != "" {
			name = "case `" + r.Case + "` (" + r.where + ")"
		}
		out = append(out, fmt.Sprintf("%s has the result %q, which is not one of this task's result words: write one of %s", name, r.raw, d.words.List()))
	}
	if r.Case == "" {
		return append(out, r.where+" has no case id: write the case's stable id in its Case cell")
	}
	if at, dup := first[r.Case]; dup {
		out = append(out, "case `"+r.Case+"` is in "+at+" and again in "+r.where+": give each case its own id")
	} else {
		first[r.Case] = r.where
	}
	if r.known && r.Outcome == OutcomeBlocked && !d.headings[r.Case] {
		out = append(out, "case `"+r.Case+"` is "+r.Result+", but no heading reads exactly `"+r.Case+
			"`: a blocked case needs a section headed `## "+r.Case+"` that says what would unblock it")
	}
	return out
}

// CheckCases refuses a document whose case tables break the contract or write a word the task did not list, in the
// words of subject: a report or a summary. A document with no case table passes.
func CheckCases(doc, subject string, words ResultWords) error {
	if problems := readCases(doc, words).check(); len(problems) > 0 {
		return caseTableError{subject: subject, problems: problems}
	}
	return nil
}

// CaseRows gives every row of doc's case tables that has an id and one of words, in order.
func CaseRows(doc string, words ResultWords) []CaseRow {
	var rows []CaseRow
	for _, r := range readCases(doc, words).rows {
		if r.Case != "" && r.known {
			rows = append(rows, r.CaseRow)
		}
	}
	return rows
}

// RaisedRows keeps the rows a person must see: the ones whose word stands for look or blocked, in order.
func RaisedRows(rows []CaseRow) []CaseRow {
	return slices.DeleteFunc(slices.Clone(rows), func(r CaseRow) bool { return !r.Outcome.Raised() })
}

// RaisedCounts says how many rows hold each word that stands for look or blocked, in the task's words and order, as
// "2 Looks off · 1 Blocked". It is empty when no row is raised.
func RaisedCounts(rows []CaseRow, words ResultWords) string {
	var parts []string
	for _, w := range words.OrDefault() {
		if !w.Outcome.Raised() {
			continue
		}
		n := 0
		for _, r := range rows {
			if r.Result == w.Word {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+w.Word)
		}
	}
	return strings.Join(parts, " · ")
}

// CountCases puts the only lines moor adds to a report: a counts line of every case at the top, under the report's
// title when it opens with one, and, when the case tables sit under two or more headings, one under each of those
// headings. Each line names words in the task's own order. A document with no case row is given as it is.
func CountCases(doc string, words ResultWords) string {
	d := readCases(doc, words)
	var all []CaseRow
	byHeading := map[int][]CaseRow{}
	for _, r := range d.rows {
		if r.known {
			all = append(all, r.CaseRow)
			byHeading[r.heading] = append(byHeading[r.heading], r.CaseRow)
		}
	}
	if len(all) == 0 {
		return doc
	}
	lines := strings.Split(doc, "\n")
	title := openingTitle(lines)
	if title >= 0 {
		lines[title] += "\n\n" + d.countsLine(all) + "\n"
	}
	d.countGroups(lines, byHeading)
	if title < 0 {
		return d.countsLine(all) + "\n\n" + strings.Join(lines, "\n")
	}
	return strings.Join(lines, "\n")
}

// countGroups puts each group's counts line under its heading, when the rows sit under two or more headings.
func (d caseDoc) countGroups(lines []string, byHeading map[int][]CaseRow) {
	if len(byHeading) < 2 {
		return
	}
	for at, rows := range byHeading {
		if at >= 0 {
			lines[at] += "\n\n" + d.countsLine(rows) + "\n"
		}
	}
}

// openingTitle is the index of the report's first line when it is a level-one heading, else -1.
func openingTitle(lines []string) int {
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := atxHeading.FindStringSubmatch(line); m != nil && len(m[1]) == 1 {
			return i
		}
		return -1
	}
	return -1
}

// countsLine is how many cases rows holds and how many of each result word, in the task's order.
func (d caseDoc) countsLine(rows []CaseRow) string {
	n := map[string]int{}
	for _, r := range rows {
		n[r.Result]++
	}
	parts := []string{strconv.Itoa(len(rows)) + " cases"}
	if len(rows) == 1 {
		parts[0] = "1 case"
	}
	for _, w := range d.words {
		if n[w.Word] > 0 {
			parts = append(parts, strconv.Itoa(n[w.Word])+" "+w.Word+caveatCounts(rows, w.Word))
		}
	}
	return strings.Join(parts, " · ")
}

// dropMark drops an emoji, the selector that makes it one, a joiner and the stars of a bold word.
func dropMark(r rune) rune {
	if r == '*' || unicode.In(r, unicode.So, unicode.Mn, unicode.Cf) {
		return -1
	}
	return r
}

func isTableLine(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }

func isSeparator(line string, width int) bool {
	cells := tableCells(line)
	if !isTableLine(line) || len(cells) != width {
		return false
	}
	for _, c := range cells {
		if !tableSeparator.MatchString(c) {
			return false
		}
	}
	return true
}

// tableCells splits a table line into trimmed cells, or gives none when it does not start with a pipe. An escaped
// pipe is a pipe in its cell, and a pipe inside a code span does not end the cell, since an agent writes a piped
// command in backticks.
func tableCells(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") {
		return nil
	}
	var cells []string
	var cell strings.Builder
	for i := 1; i < len(line); {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line) && line[i+1] == '|':
			cell.WriteByte('|')
			i += 2
		case c == '`':
			end := codeSpanEnd(line, i)
			if end == 0 {
				end = i + tickRun(line[i:])
			}
			cell.WriteString(strings.ReplaceAll(line[i:end], "\\|", "|"))
			i = end
		case c == '|':
			cells = append(cells, strings.TrimSpace(cell.String()))
			cell.Reset()
			i++
		default:
			cell.WriteByte(c)
			i++
		}
	}
	if rest := strings.TrimSpace(cell.String()); rest != "" {
		cells = append(cells, rest)
	}
	return cells
}

func tickRun(s string) int {
	n := 0
	for n < len(s) && s[n] == '`' {
		n++
	}
	return n
}

// codeSpanEnd gives the index just past the code span that opens at s[i], or 0 when its backticks never close.
func codeSpanEnd(s string, i int) int {
	n := tickRun(s[i:])
	for j := i + n; j < len(s); {
		if s[j] != '`' {
			j++
			continue
		}
		run := tickRun(s[j:])
		if run == n {
			return j + run
		}
		j += run
	}
	return 0
}
