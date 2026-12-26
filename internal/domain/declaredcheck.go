package domain

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// Checked is a publish that fits its output. Drawn is the GFM table moor draws from the rows ("" for a page or a file),
// kept as the version's Summary. Cases holds one row for each data row whose check column has a word, when check.from
// names this output.
type Checked struct {
	Drawn string
	Cases []CaseRow
}

// ErrBadOutput is the reason a publish that does not fit its declared output is refused.
var ErrBadOutput = errors.New("the publish does not fit its declared output")

type outputError struct{ msg string }

func (e outputError) Error() string        { return e.msg }
func (e outputError) Is(target error) bool { return target == ErrBadOutput }

func refuseOutput(format string, args ...any) (Checked, error) {
	return Checked{}, badOutput(format, args...)
}

func badOutput(format string, args ...any) error {
	return outputError{fmt.Sprintf(format, args...)}
}

const (
	MaxTableRows  = 1000    // guess
	MaxTableBytes = 1 << 20 // guess; a drawn table must also fit MaxKeptReportChars
	// maxRowProblems is how many row problems a refusal names before it counts the rest.
	maxRowProblems = 20
)

// Check checks one publish to a declared output. entry is the manifest entry (or the inline page's name), data is its
// bytes when the output is a table or a record, and has says whether a path is a file of this publish. published lists
// the outputs that already have a version. An empty output is the main one. The error Is ErrBadOutput.
func (d Declared) Check(output, entry string, data []byte, has func(path string) bool, published []string) (Checked, error) {
	i, err := d.publishable(output, published)
	if err != nil {
		return Checked{}, err
	}
	return d.checkOutput(i, entry, data, has)
}

// checkOutput checks a publish to the output at i, with no rule on what was published before it.
func (d Declared) checkOutput(i int, entry string, data []byte, has func(path string) bool) (Checked, error) {
	o := d.outputs[i]
	ext := strings.ToLower(path.Ext(entry))
	switch o.typ {
	case OutputPage:
		return Checked{}, o.checkPage(entry, ext)
	case OutputFile:
		return Checked{}, nil
	case OutputTable, OutputRecord:
	}
	cells, err := o.readTable(entry, ext, data, has)
	if err != nil {
		return Checked{}, err
	}
	drawn := o.draw(cells)
	if n := utf8.RuneCountInString(drawn); n > MaxKeptReportChars {
		return refuseOutput("%s draws to %d characters, over the %d moor keeps"+fewerRows, entry, n, MaxKeptReportChars)
	}
	out := Checked{Drawn: drawn}
	if d.check != nil && d.check.output == i {
		out.Cases = d.cases(cells)
	}
	return out, nil
}

const fewerRows = ": publish fewer rows or shorter cells"

// publishable is the index of the output a publish names, or the refusal: an undeclared name, or an output that is not
// the main one before the main one has a version.
func (d Declared) publishable(output string, published []string) (int, error) {
	i, ok := d.index(output)
	if output == "" && !d.None() {
		i, ok = 0, true
	}
	if !ok {
		return 0, badOutput("this task declares the outputs %s: publish one of those names, not %q", d.Names(), output)
	}
	main := d.outputs[0]
	if i > 0 && !slices.ContainsFunc(published, func(p string) bool { return strings.EqualFold(p, main.name) }) {
		return 0, badOutput("publish %s first: it is this task's main output, and the others follow it", main.name)
	}
	return i, nil
}

func (o DeclaredOutput) checkPage(entry, ext string) error {
	if ext != ".html" && ext != ".htm" && !IsMarkdown(entry) {
		return badOutput("%s is a page: publish an .html page or an .md report as its entry, not %q", o.name, entry)
	}
	return nil
}

// readTable reads the rows of a table or a record publish and checks them against the columns: the text of each cell.
func (o DeclaredOutput) readTable(entry, ext string, data []byte, has func(string) bool) ([][]string, error) {
	if err := o.checkTableEntry(entry, ext); err != nil {
		return nil, err
	}
	if len(data) > MaxTableBytes {
		return nil, badOutput("%s is %d bytes, over the cap of %d"+fewerRows, entry, len(data), MaxTableBytes)
	}
	rows, err := readRows(entry, ext, o.typ, data)
	if err != nil {
		return nil, err
	}
	if o.typ == OutputRecord && len(rows) != 1 {
		return nil, badOutput("%s has %d rows, and a record holds one", entry, len(rows))
	}
	if len(rows) > MaxTableRows {
		return nil, badOutput("%s has %d rows, more than %d"+fewerRows, entry, len(rows), MaxTableRows)
	}
	cells, problems := o.checkRows(rows, has)
	if len(problems) > 0 {
		return nil, rowsRefusal(entry, problems)
	}
	return cells, nil
}

func (o DeclaredOutput) checkTableEntry(entry, ext string) error {
	switch {
	case ext == ".json" || ext == ".csv":
		return nil
	case o.typ == OutputRecord:
		return badOutput("%s is a record: publish a .json object or a .csv file with a header line and one row, not %q", o.name, entry)
	default:
		return badOutput("%s is a table: publish a .json list of rows or a .csv file with a header line as its entry, not %q", o.name, entry)
	}
}

// rowsRefusal names the first maxRowProblems row problems and counts the rest.
func rowsRefusal(entry string, problems []string) error {
	if n := len(problems) - maxRowProblems; n > 0 {
		problems = append(problems[:maxRowProblems], fmt.Sprintf("and %d more", n))
	}
	return badOutput("%s has rows that do not fit its columns: %s. Fix %s and publish again", entry, strings.Join(problems, "; "), entry)
}

// row is one data row as published: its values by column name as written, each a string, a json.Number, a bool, a
// []any, a map[string]any or nil.
type row map[string]any

func readRows(entry, ext string, typ OutputType, data []byte) ([]row, error) {
	if ext == ".csv" {
		return readCSV(entry, data)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		_, e := refuseOutput("%s is not JSON: %v", entry, err)
		return nil, e
	}
	if _, err := dec.Token(); err != io.EOF {
		_, e := refuseOutput("%s is not JSON: it holds more after its first value", entry)
		return nil, e
	}
	if obj, ok := v.(map[string]any); ok && typ == OutputRecord {
		return []row{obj}, nil
	}
	list, ok := v.([]any)
	notRows := func() ([]row, error) {
		_, e := refuseOutput("%s is not a list of rows, each an object of column names", entry)
		return nil, e
	}
	if !ok {
		return notRows()
	}
	rows := make([]row, len(list))
	for i, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			return notRows()
		}
		rows[i] = obj
	}
	return rows, nil
}

func readCSV(entry string, data []byte) ([]row, error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	records, err := r.ReadAll()
	if err == nil && len(records) == 0 {
		err = errors.New("it has no header line")
	}
	if err != nil {
		_, e := refuseOutput("%s is not CSV: %v", entry, err)
		return nil, e
	}
	header := records[0]
	seen := map[string]bool{}
	for _, h := range header {
		if seen[strings.ToLower(h)] {
			_, e := refuseOutput("%s is not CSV: %v", entry, fmt.Errorf("the header names %q twice", h))
			return nil, e
		}
		seen[strings.ToLower(h)] = true
	}
	rows := make([]row, 0, len(records)-1)
	for _, rec := range records[1:] {
		rw := row{}
		for i, h := range header {
			rw[h] = rec[i]
		}
		rows = append(rows, rw)
	}
	return rows, nil
}

// checkRows reads every row against the columns: the text of each cell in column order, words as declared, or each
// problem as "row N has ...".
func (o DeclaredOutput) checkRows(rows []row, has func(string) bool) ([][]string, []string) {
	rc := rowCheck{o: o, has: has, reported: map[string]bool{}, seen: make([]map[string]int, len(o.columns))}
	for i := range rc.seen {
		rc.seen[i] = map[string]int{}
	}
	cells := make([][]string, len(rows))
	for ri, rw := range rows {
		cells[ri] = rc.row(ri+1, rw)
	}
	return cells, rc.problems
}

// rowCheck is checkRows part way: the problems so far, the undeclared columns already named, and, for each unique
// column, the first row that holds each value.
type rowCheck struct {
	o        DeclaredOutput
	has      func(string) bool
	problems []string
	reported map[string]bool
	seen     []map[string]int
}

func (rc *rowCheck) refuse(format string, args ...any) {
	rc.problems = append(rc.problems, fmt.Sprintf(format, args...))
}

// row checks row n and gives the text of its cells.
func (rc *rowCheck) row(n int, rw row) []string {
	rc.undeclared(n, rw)
	vals := make([]string, len(rc.o.columns))
	for ci, c := range rc.o.columns {
		v, msg := c.read(n, lookup(rw, c.name), rc.has)
		rc.problems = append(rc.problems, msg...)
		vals[ci] = v
	}
	for ci, c := range rc.o.columns {
		rc.rules(n, ci, c, vals)
	}
	return vals
}

// undeclared names each column of row n that the output does not declare, once over all rows.
func (rc *rowCheck) undeclared(n int, rw row) {
	var unknown []string
	for k := range rw {
		declared := slices.ContainsFunc(rc.o.columns, func(c Column) bool { return strings.EqualFold(c.name, k) })
		if !declared && !rc.reported[k] {
			unknown = append(unknown, k)
		}
	}
	slices.Sort(unknown)
	for _, k := range unknown {
		rc.reported[k] = true
		rc.refuse("row %d has the column %q, which %s does not declare: it declares %s", n, k, rc.o.name, rc.o.columnNames())
	}
}

// rules checks the cell of column ci in row n against required, required_when and unique.
func (rc *rowCheck) rules(n, ci int, c Column, vals []string) {
	empty := strings.TrimSpace(vals[ci]) == ""
	switch {
	case empty && c.required:
		rc.refuse("row %d has no %s: it is required", n, c.name)
	case empty && c.when != nil && vals[c.when.column] == c.when.word:
		rc.refuse("row %d has no %s, which is required when %s is %s", n, c.name, rc.o.columns[c.when.column].name, c.when.word)
	case !empty && c.unique:
		key := strings.TrimSpace(vals[ci])
		if first, dup := rc.seen[ci][key]; dup {
			rc.refuse("row %d has %s %q, which row %d has too: each %s is unique", n, c.name, key, first, c.name)
		} else {
			rc.seen[ci][key] = n
		}
	}
}

// lookup is the row's value for the column name, written in that case or else in any case.
func lookup(rw row, name string) any {
	if v, ok := rw[name]; ok {
		return v
	}
	for k, v := range rw {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return nil
}
