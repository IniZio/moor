package domain

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// ResultRow is one row of a results table. Result is the row's result word (see resultWord), Case is the row's name
// (see ResultRows; "" when it has none), and What is the What happened cell. A table with no such cell is a report's:
// What is then the text after the line break in the Result cell, and Report is true.
type ResultRow struct {
	Result, Case, What string
	Report             bool
}

// ErrSummaryBlocked is the reason a summary is refused when a blocked row of its results table does not say what was
// tried, what went wrong and what is needed. The row's missing parts are wrapped with it.
var ErrSummaryBlocked = errors.New("a blocked row must say what was tried, what went wrong and what is needed")

var (
	ErrBlockedNoCommand = errors.New("no command in backticks")
	ErrBlockedNoError   = errors.New("no `exit` code or `error:` text")
	ErrBlockedNoNeeds   = errors.New("no `Needs:` text")
)

var (
	nameHeaders    = []string{"#", "Area", "Test"}
	tableSeparator = regexp.MustCompile(`^:?-+:?$`)
	blockedNeeds   = regexp.MustCompile(`(?i)\bneeds:`)
	blockedNeeded  = regexp.MustCompile(`(?i)\bneeds:\s*[\p{L}\p{N}]`)
	blockedExit    = regexp.MustCompile(`(?i)\bexit(?:\s+(?:code|status))?[\s:=]*\d`)
	blockedError   = regexp.MustCompile(`(?i)\berror\s*:\s*[\p{L}\p{N}]`)
)

// ResultRows reads every row of every results table of a summary or report, in order, by one rule for the old summary
// table (| Result | Case | What happened |) and a report's (| # | ... | Result | and | Area | Test | ... | Result |):
// a results table is a Markdown table whose header row, followed by its separator row, has a Result cell and a Case,
// # or Test cell; any other table is skipped. A row's name is the first code span of its Case cell when the table has
// one, else its #, Area and Test cells' text joined with " · ", which a pull request's two runs both write the same.
func ResultRows(summary string) []ResultRow {
	lines := strings.Split(summary, "\n")
	var rows []ResultRow
	for i := 0; i+1 < len(lines); i++ {
		cols, ok := columnsOf(tableCells(lines[i]))
		if !ok || !isSeparator(lines[i+1], len(tableCells(lines[i]))) {
			continue
		}
		for i += 2; i < len(lines) && isTableLine(lines[i]); i++ {
			rows = append(rows, cols.row(tableCells(lines[i])))
		}
		i--
	}
	return rows
}

// columns is where a results table keeps what a row is made of, -1 for a cell the table lacks.
type columns struct {
	result, what, kase int
	names              []int
}

func columnsOf(header []string) (columns, bool) {
	c := columns{result: slices.Index(header, "Result"), what: slices.Index(header, "What happened"), kase: slices.Index(header, "Case")}
	for i, h := range header {
		if slices.Contains(nameHeaders, h) {
			c.names = append(c.names, i)
		}
	}
	return c, c.result >= 0 && (c.kase >= 0 || len(c.names) > 0)
}

func (c columns) row(cells []string) ResultRow {
	cell := func(i int) string {
		if i < 0 || i >= len(cells) {
			return ""
		}
		return cells[i]
	}
	word, tail := resultWord(cell(c.result))
	row := ResultRow{Result: word, Case: c.name(cell), What: tail, Report: c.what < 0}
	if !row.Report {
		row.What = cell(c.what)
	}
	return row
}

func (c columns) name(cell func(int) string) string {
	if c.kase >= 0 {
		spans, _ := codeSpans(cell(c.kase))
		return firstOf(spans)
	}
	var parts []string
	for _, i := range c.names {
		if text := strings.Join(strings.Fields(cell(i)), " "); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " · ")
}

// resultWord reads a Result cell: its text before a line break, in lower case with the emoji, bold marks and extra
// spaces gone, and so that two runs word one result alike, Pass and Same, with or without "plus what is new", are
// passed and Fail is failed. Regression, Already failing, Blocked and any other word stay as written. The text after
// the break is the row's detail, such as what a blocked row needs.
func resultWord(cell string) (word, detail string) {
	head, detail := cell, ""
	if loc := summaryBreakTag.FindStringIndex(cell); loc != nil {
		head, detail = cell[:loc[0]], summaryBreakTag.ReplaceAllString(cell[loc[1]:], " ")
	}
	word = strings.ToLower(strings.Join(strings.Fields(strings.Map(dropMark, head)), " "))
	switch {
	case word == "pass", word == "same", strings.HasPrefix(word, "same,"):
		word = "passed"
	case word == "fail":
		word = "failed"
	}
	return word, strings.Join(strings.Fields(detail), " ")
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

func firstOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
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

// codeSpans gives the trimmed text of each non-empty code span of s, and s with each span replaced by an X so that
// words inside a command are not read as the error or the need.
func codeSpans(s string) (spans []string, masked string) {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '`' {
			b.WriteByte(s[i])
			i++
			continue
		}
		end := codeSpanEnd(s, i)
		if end == 0 {
			end = i + tickRun(s[i:])
			b.WriteString(s[i:end])
		} else if text := strings.TrimSpace(strings.Trim(s[i:end], "`")); text != "" {
			spans = append(spans, text)
			b.WriteByte('X')
		} else {
			b.WriteByte(' ')
		}
		i = end
	}
	return spans, b.String()
}

// blockedGaps says which of the three parts a blocked row's What happened cell lacks, or none for any other row. It
// checks form, not truth.
func blockedGaps(row ResultRow) []error {
	if word, _, _ := strings.Cut(row.Result, " "); word != "blocked" {
		return nil
	}
	spans, masked := codeSpans(row.What)
	if row.Report {
		return reportGaps(masked)
	}
	fault := blockedNeeds.ReplaceAllString(masked, "\x00")
	var gaps []error
	if len(spans) == 0 {
		gaps = append(gaps, ErrBlockedNoCommand)
	}
	if !blockedExit.MatchString(fault) && !blockedError.MatchString(fault) {
		gaps = append(gaps, ErrBlockedNoError)
	}
	if !blockedNeeded.MatchString(masked) {
		gaps = append(gaps, ErrBlockedNoNeeds)
	}
	return gaps
}

// reportGaps is the one part a blocked row of a report lacks when it has no Needs: text: its other cells hold what was
// tried and what went wrong.
func reportGaps(masked string) []error {
	if blockedNeeded.MatchString(masked) {
		return nil
	}
	return []error{ErrBlockedNoNeeds}
}

// blockedRowsError is ErrSummaryBlocked and each missing part, with the rows that lack them.
type blockedRowsError struct {
	msg     string
	reasons []error
}

func (e *blockedRowsError) Error() string   { return e.msg }
func (e *blockedRowsError) Unwrap() []error { return e.reasons }

// checkBlockedRows refuses a summary with a blocked row that lacks any part, naming each such row by its case id, or
// by its place in the summary when it has none.
func checkBlockedRows(summary string) error {
	reasons := []error{ErrSummaryBlocked}
	var rows []string
	for n, row := range ResultRows(summary) {
		if gaps := blockedGaps(row); len(gaps) > 0 {
			rows = append(rows, blockedRowName(n, row)+" has "+joinErrors(gaps))
			reasons = appendMissing(reasons, gaps)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return &blockedRowsError{msg: ErrSummaryBlocked.Error() + ": " + strings.Join(rows, "; "), reasons: reasons}
}

func appendMissing(have, more []error) []error {
	for _, e := range more {
		if !slices.Contains(have, e) {
			have = append(have, e)
		}
	}
	return have
}

func blockedRowName(n int, row ResultRow) string {
	if row.Case == "" {
		return "row " + strconv.Itoa(n+1)
	}
	return "row `" + row.Case + "`"
}

func joinErrors(errs []error) string {
	said := make([]string, len(errs))
	for i, e := range errs {
		said[i] = e.Error()
	}
	return strings.Join(said, ", ")
}
