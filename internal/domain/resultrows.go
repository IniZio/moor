package domain

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ResultRow is one row of a results table. Result is the whole Result cell in lower case with its inner spaces
// collapsed, Case is the first code span of the Case cell (the case id, "" when it has none), and What is the What
// happened cell.
type ResultRow struct {
	Result, Case, What string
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
	resultsHeader  = []string{"Result", "Case", "What happened"}
	tableSeparator = regexp.MustCompile(`^:?-+:?$`)
	blockedNeeds   = regexp.MustCompile(`(?i)\bneeds:`)
	blockedNeeded  = regexp.MustCompile(`(?i)\bneeds:\s*[\p{L}\p{N}]`)
	blockedExit    = regexp.MustCompile(`(?i)\bexit(?:\s+(?:code|status))?[\s:=]*\d`)
	blockedError   = regexp.MustCompile(`(?i)\berror\s*:\s*[\p{L}\p{N}]`)
)

// ResultRows reads every row of every results table of a summary, in order. A results table is a Markdown table whose
// header row is exactly | Result | Case | What happened |, followed by its separator row. Any other table is skipped.
func ResultRows(summary string) []ResultRow {
	lines := strings.Split(summary, "\n")
	var rows []ResultRow
	for i := 0; i+1 < len(lines); i++ {
		if !slices.Equal(tableCells(lines[i]), resultsHeader) || !isSeparator(lines[i+1]) {
			continue
		}
		for i += 2; i < len(lines) && isTableLine(lines[i]); i++ {
			cells := append(tableCells(lines[i]), "", "", "")
			spans, _ := codeSpans(cells[1])
			result := strings.ToLower(strings.Join(strings.Fields(cells[0]), " "))
			rows = append(rows, ResultRow{Result: result, Case: firstOf(spans), What: cells[2]})
		}
		i--
	}
	return rows
}

func isTableLine(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }

func isSeparator(line string) bool {
	cells := tableCells(line)
	if !isTableLine(line) || len(cells) != len(resultsHeader) {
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
