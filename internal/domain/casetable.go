package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ResultWord is the word a case table's Result cell holds, one of the fixed list in resultWords.
type ResultWord string

// ResultBlocked is the result of a case that could not run. Its row needs a section headed by its case id that says
// what unblocks it.
const ResultBlocked ResultWord = "Blocked"

// Outcome is what a result word means: good, bad, waiting or flat. Two words of one outcome agree across runs.
type Outcome string

const (
	OutcomeGood    Outcome = "good"
	OutcomeBad     Outcome = "bad"
	OutcomeWaiting Outcome = "waiting"
	OutcomeFlat    Outcome = "flat"
)

// resultWords are the result words in the order a counts line names them, each with its outcome.
var resultWords = []struct {
	word    ResultWord
	outcome Outcome
}{
	{"Pass", OutcomeGood},
	{"Same", OutcomeGood},
	{"Upgraded", OutcomeGood},
	{"Shown", OutcomeGood},
	{"Added", OutcomeGood},
	{"Changed", OutcomeGood},
	{"Fail", OutcomeBad},
	{"Regression", OutcomeBad},
	{"Vulnerable", OutcomeBad},
	{ResultBlocked, OutcomeWaiting},
	{"Skipped", OutcomeFlat},
	{"Dropped", OutcomeFlat},
}

// Outcome is what w means, or "" for a word not in the list.
func (w ResultWord) Outcome() Outcome {
	for _, r := range resultWords {
		if r.word == w {
			return r.outcome
		}
	}
	return ""
}

// CaseRow is one row of a case table: a markdown table whose first header is "Case" and whose last is "Result", with
// the evidence columns between. Case is the id the Case cell reads as plain text, and Group the text of the nearest
// heading above the table, "" when there is none.
type CaseRow struct {
	Case   string
	Result ResultWord
	Group  string
}

// CaseTableRules tells an agent how to write a report's case tables, in the words the publish tool shows it.
var CaseTableRules = "A .md report gives its case results as markdown tables whose first column is Case, the case's stable id, " +
	"and whose last is Result, one of " + wordList() + "; the columns between hold the evidence. The nearest heading " +
	"above a table names its group. Each case id appears once. A Blocked case needs a section headed exactly by its id " +
	"that says what unblocks it. moor adds the counts; a report whose case tables break these rules is refused with the reason."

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
	rows     []placedRow
	headings map[string]bool
	problems []string
}

// placedRow is a row with the line of its table's group heading, -1 when none, and how a refusal names its place.
type placedRow struct {
	CaseRow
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

// readCases reads every case table of doc. A table inside a fenced code block is code, not a table.
func readCases(doc string) caseDoc {
	d := caseDoc{headings: map[string]bool{}}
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
		raw := cell(len(header) - 1)
		word, known := resultWordOf(raw)
		d.rows = append(d.rows, placedRow{
			CaseRow: CaseRow{Case: plainText(cell(0)), Result: word, Group: group},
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

// resultWordOf reads a Result cell as one result word, with any emoji and bold marks around it dropped.
func resultWordOf(cell string) (ResultWord, bool) {
	w := ResultWord(strings.Join(strings.Fields(strings.Map(dropMark, cell)), " "))
	return w, w.Outcome() != ""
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
		out = append(out, fmt.Sprintf("%s has the result %q, which is not a result word: write one of %s", name, r.raw, wordList()))
	}
	if r.Case == "" {
		return append(out, r.where+" has no case id: write the case's stable id in its Case cell")
	}
	if at, dup := first[r.Case]; dup {
		out = append(out, "case `"+r.Case+"` is in "+at+" and again in "+r.where+": give each case its own id")
	} else {
		first[r.Case] = r.where
	}
	if r.Result == ResultBlocked && !d.headings[r.Case] {
		out = append(out, "case `"+r.Case+"` is Blocked, but no heading reads exactly `"+r.Case+
			"`: add a section headed `## "+r.Case+"` that says what would unblock it")
	}
	return out
}

func wordList() string {
	words := make([]string, len(resultWords))
	for i, r := range resultWords {
		words[i] = string(r.word)
	}
	return strings.Join(words, ", ")
}

// checkCases refuses a document whose case tables break the contract, in the words of subject. A document with no
// case table passes.
func checkCases(doc, subject string) error {
	if problems := readCases(doc).check(); len(problems) > 0 {
		return caseTableError{subject: subject, problems: problems}
	}
	return nil
}

// CaseRows gives every row of doc's case tables that has an id and a result word, in order.
func CaseRows(doc string) []CaseRow {
	var rows []CaseRow
	for _, r := range readCases(doc).rows {
		if r.Case != "" && r.known {
			rows = append(rows, r.CaseRow)
		}
	}
	return rows
}

// CountCases puts the only lines moor adds to a report: a counts line of every case at the top, under the report's
// title when it opens with one, and, when the case tables sit under two or more headings, one under each of those
// headings. A document with no case row is given as it is.
func CountCases(doc string) string {
	d := readCases(doc)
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
		lines[title] += "\n\n" + countsLine(all) + "\n"
	}
	countGroups(lines, byHeading)
	if title < 0 {
		return countsLine(all) + "\n\n" + strings.Join(lines, "\n")
	}
	return strings.Join(lines, "\n")
}

// countGroups puts each group's counts line under its heading, when the rows sit under two or more headings.
func countGroups(lines []string, byHeading map[int][]CaseRow) {
	if len(byHeading) < 2 {
		return
	}
	for at, rows := range byHeading {
		if at >= 0 {
			lines[at] += "\n\n" + countsLine(rows) + "\n"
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

// countsLine is how many cases rows holds and how many of each result word, in the list's order.
func countsLine(rows []CaseRow) string {
	n := map[ResultWord]int{}
	for _, r := range rows {
		n[r.Result]++
	}
	parts := []string{strconv.Itoa(len(rows)) + " cases"}
	if len(rows) == 1 {
		parts[0] = "1 case"
	}
	for _, r := range resultWords {
		if n[r.word] > 0 {
			parts = append(parts, strconv.Itoa(n[r.word])+" "+string(r.word))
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
