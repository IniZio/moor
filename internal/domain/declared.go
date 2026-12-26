package domain

import (
	"fmt"
	"slices"
	"strings"
)

// OutputType is the base type of a declared output. Slice 2 leaves out link.
type OutputType string

const (
	OutputPage   OutputType = "page"   // entry is an .html page or an .md report
	OutputFile   OutputType = "file"   // any one entry
	OutputTable  OutputType = "table"  // entry is .json (a list of objects) or .csv (a header line, then rows)
	OutputRecord OutputType = "record" // a table with exactly one row: a .json object or a one-row .csv
)

var outputTypes = []OutputType{OutputPage, OutputFile, OutputTable, OutputRecord}

func (t OutputType) hasColumns() bool { return t == OutputTable || t == OutputRecord }

// ColumnType is the type of a column of a table or a record.
type ColumnType string

const (
	ColumnText   ColumnType = "text"
	ColumnNumber ColumnType = "number"
	ColumnDate   ColumnType = "date"   // 2026-12-26
	ColumnChoice ColumnType = "choice" // word -> Outcome; reuses ResultWords
	ColumnFiles  ColumnType = "files"  // paths inside the same publish: a JSON list, or a CSV cell split on ";"
	ColumnLink   ColumnType = "link"   // a full http or https address
)

var columnTypes = []ColumnType{ColumnText, ColumnNumber, ColumnDate, ColumnChoice, ColumnFiles, ColumnLink}

// OutputDecl is what the YAML file says of one output, before it is checked. Only the yamlfile walker and Go fixtures
// build these.
type OutputDecl struct {
	Name    string
	Type    OutputType
	Columns []ColumnDecl // in file order
}

// ColumnDecl is what the YAML file says of one column, before it is checked.
type ColumnDecl struct {
	Name         string
	Type         ColumnType
	Required     bool
	Unique       bool
	RequiredWhen *WhenDecl   // {result: Pass}
	Of           ResultWords // choice only, in file order
}

// WhenDecl is a required_when: the column must have a value when the choice column Column holds Word.
type WhenDecl struct{ Column, Word string }

// DeclError is one refusal from DeclareOutputs. Output, Column and Key let the walker find the node and its line.
// Key is "type", "columns", "of", "unique", "required_when", "check" or "": the output's or the column's own node.
type DeclError struct {
	Output, Column, Key string
	Msg                 string
}

func (e DeclError) Error() string { return e.Msg }

// Declared is the outputs a saved task declares, after the check. Every field is unexported, so a Declared that exists
// is legal: each column type fits its output, check names a choice column, and required_when names a word of a choice
// column in the same output. The zero value declares nothing.
type Declared struct {
	outputs []DeclaredOutput // file order; outputs[0] is the main output
	check   *columnRef       // nil: the check follows the main output's line
}

// DeclaredOutput is one declared output.
type DeclaredOutput struct {
	name    string
	typ     OutputType
	columns []Column // nil unless the output is a table or a record
}

// Column is one column of a declared table or record.
type Column struct {
	name             string
	typ              ColumnType
	required, unique bool
	when             *columnWord // the column must have a value when that choice column has that word
	of               ResultWords // non-nil exactly when typ == ColumnChoice
}

type columnRef struct{ output, column int }

type columnWord struct {
	column int
	word   string
}

// DeclareOutputs is the only way to build a non-empty Declared. check is the check.from text, "" for none. It returns
// every problem it finds, not only the first. A non-nil empty outs is an outputs key that lists nothing.
func DeclareOutputs(outs []OutputDecl, check string) (Declared, []DeclError) {
	var errs []DeclError
	if outs != nil && len(outs) == 0 {
		errs = append(errs, DeclError{Msg: "outputs lists no output: leave the key out to publish any page or file"})
	}
	var d Declared
	seen := map[string]bool{}
	for _, o := range outs {
		if seen[strings.ToLower(o.Name)] {
			errs = append(errs, DeclError{Output: o.Name, Msg: fmt.Sprintf("the output %q is listed twice: give each output its own name", o.Name)})
		}
		seen[strings.ToLower(o.Name)] = true
		out, oerrs := declareOutput(o)
		errs = append(errs, oerrs...)
		d.outputs = append(d.outputs, out)
	}
	if check != "" {
		ref, err := checkRef(outs, check)
		if err != nil {
			errs = append(errs, *err)
		}
		d.check = ref
	}
	if len(errs) > 0 {
		return Declared{}, errs
	}
	return d, nil
}

// declRefusals gathers the refusals of one output.
type declRefusals struct {
	output string
	errs   []DeclError
}

func (r *declRefusals) refuse(column, key, format string, args ...any) {
	r.errs = append(r.errs, DeclError{Output: r.output, Column: column, Key: key, Msg: fmt.Sprintf(format, args...)})
}

func declareOutput(o OutputDecl) (DeclaredOutput, []DeclError) {
	r := &declRefusals{output: o.Name}
	if o.Name == "" || CheckOutputName(o.Name) != nil {
		r.refuse("", "", "the output name %q is not one: an output's name is 1 to 60 letters, digits, spaces, dots, dashes or underscores, and starts with a letter or digit", o.Name)
	}
	out := DeclaredOutput{name: o.Name, typ: o.Type}
	if !r.outputShape(o) {
		return out, r.errs
	}
	seen := map[string]bool{}
	for _, c := range o.Columns {
		if seen[strings.ToLower(c.Name)] {
			r.refuse(c.Name, "", "the column %q of %q is listed twice: give each column its own name", c.Name, o.Name)
		}
		seen[strings.ToLower(c.Name)] = true
		out.columns = append(out.columns, r.column(o, c))
	}
	return out, r.errs
}

// outputShape refuses an output whose type is missing or unknown, or whose columns do not fit its type. It says whether
// the output's columns are to be read.
func (r *declRefusals) outputShape(o OutputDecl) bool {
	switch {
	case o.Type == "":
		r.refuse("", "type", "the output %q has no type: write one of page, file, table, record", o.Name)
	case !slices.Contains(outputTypes, o.Type):
		r.refuse("", "type", "the output %q has the type %q, which is not one of page, file, table, record", o.Name, o.Type)
	case !o.Type.hasColumns():
		if len(o.Columns) > 0 {
			r.refuse("", "columns", "the output %q is a %s, which has no columns: only a table or a record has columns", o.Name, o.Type)
		}
	case len(o.Columns) == 0:
		r.refuse("", "columns", "the %s %q has no columns: list each column with its type", o.Type, o.Name)
	default:
		return true
	}
	return false
}

func (r *declRefusals) column(o OutputDecl, c ColumnDecl) Column {
	col := Column{name: c.Name, typ: c.Type, required: c.Required, unique: c.Unique}
	col.of = r.columnType(o, c)
	if c.Unique {
		r.unique(o, c)
	}
	if w := c.RequiredWhen; w != nil {
		when, msg := requiredWhen(o, c, *w)
		if msg != "" {
			r.refuse(c.Name, "required_when", "%s", msg)
		}
		col.when = when
	}
	return col
}

// columnType refuses a column whose type is missing or unknown, or whose of does not fit its type. It gives the words of
// a choice column.
func (r *declRefusals) columnType(o OutputDecl, c ColumnDecl) ResultWords {
	switch {
	case c.Type == "":
		r.refuse(c.Name, "type", "the column %q of %q has no type: write one of text, number, date, choice, files, link", c.Name, o.Name)
	case !slices.Contains(columnTypes, c.Type):
		r.refuse(c.Name, "type", "the column %q of %q has the type %q, which is not one of text, number, date, choice, files, link", c.Name, o.Name, c.Type)
	case c.Type == ColumnChoice && len(c.Of) == 0:
		r.refuse(c.Name, "of", "the column %q of %q is a choice with no words: list each word under of with its outcome, one of %s", c.Name, o.Name, outcomeList())
	case c.Type == ColumnChoice:
		if err := c.Of.Validate(); err != nil {
			r.refuse(c.Name, "of", "the column %q of %q: %v", c.Name, o.Name, err)
		}
		return slices.Clone(c.Of)
	case len(c.Of) > 0:
		r.refuse(c.Name, "of", "the column %q of %q has of, which only a choice column has", c.Name, o.Name)
	}
	return nil
}

func (r *declRefusals) unique(o OutputDecl, c ColumnDecl) {
	switch {
	case o.Type == OutputRecord:
		r.refuse(c.Name, "unique", "the column %q of %q is unique, which only a column of a table may be", c.Name, o.Name)
	case c.Type == ColumnChoice || c.Type == ColumnFiles:
		r.refuse(c.Name, "unique", "the column %q of %q is unique, but a %s column cannot be: make a text, number, date or link column unique", c.Name, o.Name, c.Type)
	}
}

// requiredWhen resolves the required_when of c, or says what is wrong with it.
func requiredWhen(o OutputDecl, c ColumnDecl, w WhenDecl) (*columnWord, string) {
	if c.Required {
		return nil, fmt.Sprintf("the column %q of %q has both required and required_when: keep one", c.Name, o.Name)
	}
	if w.Column == "" || w.Word == "" {
		return nil, fmt.Sprintf("required_when of the column %q in %q names one column and one word, as {result: Pass}", c.Name, o.Name)
	}
	i := slices.IndexFunc(o.Columns, func(t ColumnDecl) bool { return t.Type == ColumnChoice && strings.EqualFold(t.Name, w.Column) })
	if i < 0 {
		return nil, fmt.Sprintf("required_when of the column %q in %q names %q, which is not a choice column of %q", c.Name, o.Name, w.Column, o.Name)
	}
	word, ok := o.Columns[i].Of.find(w.Word)
	if !ok {
		return nil, fmt.Sprintf("required_when of the column %q in %q names the word %q, which is not one of %s", c.Name, o.Name, w.Word, o.Columns[i].Of.List())
	}
	return &columnWord{column: i, word: word.Word}, ""
}

// checkRef resolves check.from to a choice column. An output's name may hold dots, so the longest declared name the text
// starts with is the output.
func checkRef(outs []OutputDecl, check string) (*columnRef, *DeclError) {
	if len(outs) == 0 {
		return nil, checkError("check needs outputs: declare the output and its choice column under outputs")
	}
	oi := checkOutput(outs, check)
	if oi < 0 {
		return nil, unknownCheckOutput(outs, check)
	}
	o := outs[oi]
	colName := check[len(o.Name)+1:]
	if !o.Type.hasColumns() {
		return nil, checkError("check.from names %q, which is a %s output: the check reads a column of a table or a record", o.Name, o.Type)
	}
	ci := slices.IndexFunc(o.Columns, func(c ColumnDecl) bool { return strings.EqualFold(c.Name, colName) })
	if ci < 0 {
		names := make([]string, len(o.Columns))
		for i, c := range o.Columns {
			names[i] = c.Name
		}
		return nil, checkError("check.from names the column %q, which %q does not have: it has %s", colName, o.Name, strings.Join(names, ", "))
	}
	if c := o.Columns[ci]; c.Type != ColumnChoice {
		return nil, checkError("check.from names the column %q of %q, which is a %s column: the check reads a choice column", c.Name, o.Name, c.Type)
	}
	return &columnRef{output: oi, column: ci}, nil
}

func checkError(format string, args ...any) *DeclError {
	return &DeclError{Key: "check", Msg: fmt.Sprintf(format, args...)}
}

// checkOutput is the index of the output with the longest name that check starts with, then a dot; -1 for none.
func checkOutput(outs []OutputDecl, check string) int {
	oi := -1
	for i, o := range outs {
		prefixed := len(check) > len(o.Name)+1 && strings.EqualFold(check[:len(o.Name)+1], o.Name+".")
		if prefixed && (oi < 0 || len(o.Name) > len(outs[oi].Name)) {
			oi = i
		}
	}
	return oi
}

// unknownCheckOutput says what is wrong with a check.from that starts with no declared output.
func unknownCheckOutput(outs []OutputDecl, check string) *DeclError {
	name, col, ok := strings.Cut(check, ".")
	if !ok || name == "" || col == "" {
		return checkError("check.from is %q: write the output and its column, as cases.result", check)
	}
	names := make([]string, len(outs))
	for i, o := range outs {
		names[i] = o.Name
	}
	return checkError("check.from names the output %q, which this saved task does not declare: it declares %s", name, strings.Join(names, ", "))
}

// None says nothing is declared, so today's rules apply.
func (d Declared) None() bool { return len(d.outputs) == 0 }

// Main is the main output, the first declared. Call it only when !None().
func (d Declared) Main() DeclaredOutput { return d.outputs[0] }

// Outputs are the declared outputs in file order, for a page that lists them. The slice is a copy.
func (d Declared) Outputs() []DeclaredOutput { return slices.Clone(d.outputs) }

// CheckFrom names the output and the column the check follows, as written in check.from. ok is false without check.
func (d Declared) CheckFrom() (output, column string, ok bool) {
	if d.check == nil {
		return "", "", false
	}
	o := d.outputs[d.check.output]
	return o.name, o.columns[d.check.column].name, true
}

// Output is the declared output of that name in any case, as OutputNamed reads names.
func (d Declared) Output(name string) (DeclaredOutput, bool) {
	i, ok := d.index(name)
	if !ok {
		return DeclaredOutput{}, false
	}
	return d.outputs[i], true
}

func (d Declared) index(name string) (int, bool) {
	i := slices.IndexFunc(d.outputs, func(o DeclaredOutput) bool { return strings.EqualFold(o.name, name) })
	return i, i >= 0
}

// Names lists the declared outputs for a refusal: "report, cases".
func (d Declared) Names() string {
	names := make([]string, len(d.outputs))
	for i, o := range d.outputs {
		names[i] = o.name
	}
	return strings.Join(names, ", ")
}

// CheckWords are the words of the check column, nil without check.
func (d Declared) CheckWords() ResultWords {
	if d.check == nil {
		return nil
	}
	return d.outputs[d.check.output].columns[d.check.column].of
}

// Name is the output's name as declared.
func (o DeclaredOutput) Name() string { return o.name }

// Type is the output's base type.
func (o DeclaredOutput) Type() OutputType { return o.typ }

// ColumnNames are the output's column names in file order, none for a page or a file.
func (o DeclaredOutput) ColumnNames() []string {
	if len(o.columns) == 0 {
		return nil
	}
	names := make([]string, len(o.columns))
	for i, c := range o.columns {
		names[i] = c.name
	}
	return names
}

func (o DeclaredOutput) columnNames() string { return strings.Join(o.ColumnNames(), ", ") }
