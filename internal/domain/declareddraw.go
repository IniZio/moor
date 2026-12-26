package domain

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// draw is the GFM table of the cells, one line for each row, with the columns in declared order.
func (o DeclaredOutput) draw(cells [][]string) string {
	var b strings.Builder
	b.WriteString("|")
	for _, c := range o.columns {
		b.WriteString(" " + drawCell(c.name) + " |")
	}
	b.WriteString("\n|")
	b.WriteString(strings.Repeat(" --- |", len(o.columns)))
	for _, r := range cells {
		b.WriteString("\n|")
		for ci, v := range r {
			b.WriteString(" " + o.columns[ci].drawValue(v) + " |")
		}
	}
	return b.String()
}

// drawValue is one cell as the table shows it: each file of a files cell as a picture or a link, any other as text.
func (c Column) drawValue(v string) string {
	if c.typ != ColumnFiles || v == "" {
		return drawCell(v)
	}
	paths := strings.Split(v, "; ")
	for i, p := range paths {
		paths[i] = drawFile(p)
	}
	return strings.Join(paths, " ")
}

// drawFile is a file of the publish as a picture when it is an image, else as a link with its name. A path a link
// cannot hold as written is drawn as text.
func drawFile(p string) string {
	switch {
	case !summaryFileOK(p) || strings.ContainsAny(p, " \t|()[]"):
		return drawCell(p)
	case slices.Contains(summaryPictureTypes, strings.ToLower(path.Ext(p))):
		return "![](" + p + ")"
	default:
		return "[" + drawCell(path.Base(p)) + "](" + p + ")"
	}
}

// cases are the check rows of cells: the first column that is not the check column is the case, and a row with no
// word is no case.
func (d Declared) cases(cells [][]string) []CaseRow {
	o := d.outputs[d.check.output]
	caseCol := d.caseColumn()
	var rows []CaseRow
	for _, r := range cells {
		w, ok := o.columns[d.check.column].of.find(r[d.check.column])
		if !ok {
			continue
		}
		cr := CaseRow{Result: w.Word, Outcome: w.Outcome}
		if caseCol >= 0 {
			cr.Case = r[caseCol]
		}
		rows = append(rows, cr)
	}
	return rows
}

func (d Declared) caseColumn() int {
	for i := range d.outputs[d.check.output].columns {
		if i != d.check.column {
			return i
		}
	}
	return -1
}

// CheckCases reads the check column's rows back from the Drawn summary of the newest standing version of the check
// output. ok is false when there is no check, or the check output has no version yet.
func (d Declared) CheckCases(versions []ResultVersion) (rows []CaseRow, ok bool) {
	t, ok := d.CheckTable(versions)
	return t.CaseRows(), ok
}

// CheckTable is CheckCases with the drawn table's header and the cells of each row, as a case table of a report is read.
func (d Declared) CheckTable(versions []ResultVersion) (CaseTable, bool) {
	if d.check == nil {
		return CaseTable{}, false
	}
	v, ok := d.checkVersion(versions)
	if !ok {
		return CaseTable{}, false
	}
	return d.drawnTable(v.Summary), true
}

// checkVersion is the newest standing version of the check output.
func (d Declared) checkVersion(versions []ResultVersion) (ResultVersion, bool) {
	name := d.outputs[d.check.output].name
	var own []ResultVersion
	for _, v := range versions {
		if strings.EqualFold(v.Output, name) {
			own = append(own, v)
		}
	}
	return newestStanding(own)
}

// drawnTable is the check rows of a drawn table, found by the header's column names, with the header and the cells.
func (d Declared) drawnTable(summary string) CaseTable {
	lines := strings.Split(summary, "\n")
	if len(lines) < 2 {
		return CaseTable{}
	}
	header := splitDrawn(lines[0])
	checkAt, caseAt := d.drawnColumns(header)
	if checkAt < 0 {
		return CaseTable{}
	}
	t := CaseTable{Header: header}
	files := d.drawnFiles(header)
	for _, l := range lines[2:] {
		cells := splitDrawn(l)
		for _, at := range files {
			if at < len(cells) {
				cells[at] = undrawFiles(cells[at])
			}
		}
		if cr, ok := d.drawnCase(cells, checkAt, caseAt); ok {
			t.Rows = append(t.Rows, TableRow{CaseRow: cr, Cells: cells})
		}
	}
	return t
}

// drawnFiles are where the files columns of the check output sit in a drawn header.
func (d Declared) drawnFiles(header []string) []int {
	var at []int
	for i, h := range header {
		c := slices.IndexFunc(d.outputs[d.check.output].columns, func(c Column) bool { return strings.EqualFold(c.name, h) })
		if c >= 0 && d.outputs[d.check.output].columns[c].typ == ColumnFiles {
			at = append(at, i)
		}
	}
	return at
}

// drawnFile is one file drawValue drew as a picture or a link, its path the first group.
var drawnFile = regexp.MustCompile(`!?\[[^\]]*\]\(([^()\s]*)\)`)

// undrawFiles is a files cell as it was published, its paths joined with "; ", from the pictures and links drawValue drew
// it as. A path drawn as text stays as it reads.
func undrawFiles(cell string) string {
	var paths []string
	last := 0
	for _, m := range drawnFile.FindAllStringSubmatchIndex(cell, -1) {
		if text := strings.TrimSpace(cell[last:m[0]]); text != "" {
			paths = append(paths, text)
		}
		paths = append(paths, cell[m[2]:m[3]])
		last = m[1]
	}
	if text := strings.TrimSpace(cell[last:]); text != "" {
		paths = append(paths, text)
	}
	return strings.Join(paths, "; ")
}

// drawnColumns are where the check column and the case column sit in a drawn header, -1 for a column it lacks.
func (d Declared) drawnColumns(header []string) (checkAt, caseAt int) {
	o := d.outputs[d.check.output]
	at := func(name string) int {
		return slices.IndexFunc(header, func(h string) bool { return strings.EqualFold(h, name) })
	}
	checkAt, caseAt = at(o.columns[d.check.column].name), -1
	if c := d.caseColumn(); c >= 0 {
		caseAt = at(o.columns[c].name)
	}
	return checkAt, caseAt
}

// drawnCase is the check row of one drawn line's cells; ok is false when its check cell holds no word. Its note is the
// text of the cells after the check column.
func (d Declared) drawnCase(cells []string, checkAt, caseAt int) (CaseRow, bool) {
	if checkAt >= len(cells) {
		return CaseRow{}, false
	}
	w, found := d.outputs[d.check.output].columns[d.check.column].of.find(cells[checkAt])
	if !found {
		return CaseRow{}, false
	}
	cr := CaseRow{Result: w.Word, Outcome: w.Outcome, Note: drawnNote(cells[checkAt+1:])}
	if caseAt >= 0 && caseAt < len(cells) {
		cr.Case = cells[caseAt]
	}
	return cr, true
}

// drawnNote is a row's note: its non-empty cells after the check column, in column order, joined with "; ".
func drawnNote(after []string) string {
	var parts []string
	for _, c := range after {
		if c != "" {
			parts = append(parts, c)
		}
	}
	return strings.Join(parts, "; ")
}

// drawMarks are the characters a drawn cell escapes with a backslash, so GFM reads them as text and splitDrawn reads
// them back.
const drawMarks = "\\|`*_[]&~"

// drawCell writes s so that one GFM table cell shows it and splitDrawn gives it back: marks escaped, a line break as
// <br>, and an angle bracket, a control character or a space at either end as a character reference, so no cleaning
// of the report reads a tag in it.
func drawCell(s string) string {
	runes := []rune(s)
	lead := 0
	for lead < len(runes) && unicode.IsSpace(runes[lead]) && runes[lead] != '\n' {
		lead++
	}
	trail := len(runes)
	for trail > lead && unicode.IsSpace(runes[trail-1]) && runes[trail-1] != '\n' {
		trail--
	}
	var b strings.Builder
	for i, r := range runes {
		switch {
		case r == '\n':
			b.WriteString("<br>")
		case strings.ContainsRune(drawMarks, r):
			b.WriteRune('\\')
			b.WriteRune(r)
		case r == '<', r == '>', unicode.IsControl(r), i < lead || i >= trail:
			fmt.Fprintf(&b, "&#%d;", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// splitDrawn reads one line drawCell's cells make back to the text of each cell.
func splitDrawn(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") {
		return nil
	}
	var cells []string
	var raw strings.Builder
	for i := 1; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line):
			raw.WriteByte(line[i])
			raw.WriteByte(line[i+1])
			i++
		case line[i] == '|':
			cells = append(cells, undrawCell(strings.TrimSpace(raw.String())))
			raw.Reset()
		default:
			raw.WriteByte(line[i])
		}
	}
	return cells
}

// asciiPunct says c is ASCII punctuation, which CommonMark lets a backslash escape.
func asciiPunct(c byte) bool {
	return c < utf8.RuneSelf && (unicode.IsPunct(rune(c)) || unicode.IsSymbol(rune(c)))
}

func undrawCell(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && asciiPunct(s[i+1]):
			b.WriteByte(s[i+1])
			i++
		case strings.HasPrefix(s[i:], "<br>"):
			b.WriteByte('\n')
			i += len("<br>") - 1
		case strings.HasPrefix(s[i:], "&#"):
			end := strings.IndexByte(s[i:], ';')
			if end < 0 {
				b.WriteByte(s[i])
				continue
			}
			n, err := strconv.Atoi(s[i+2 : i+end])
			if err != nil {
				b.WriteByte(s[i])
				continue
			}
			b.WriteRune(rune(n))
			i += end
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
