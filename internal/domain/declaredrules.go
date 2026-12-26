package domain

import (
	"fmt"
	"slices"
	"strings"
)

// outputEntryRules say what each output type's entry is, as Rules shows it.
var outputEntryRules = map[OutputType]string{
	OutputPage:   "an .html page or an .md report as its entry.",
	OutputFile:   "any one file as its entry.",
	OutputTable:  "a .json list of rows, each an object of column names, or a .csv file with a header line, then one line per row.",
	OutputRecord: "a .json object of column names, or a .csv file with a header line and one row.",
}

// Rules is the text the publish tool shows the agent: each output, its type, its columns and their rules, and which one
// to publish first.
func (d Declared) Rules() string {
	var b strings.Builder
	b.WriteString("This task declares its outputs. Publish each under its name:\n")
	for _, o := range d.outputs {
		b.WriteString(o.rule())
		b.WriteString("\n")
	}
	if len(d.outputs) > 1 {
		fmt.Fprintf(&b, "Publish %s first: it is this task's main output, and the others follow it. ", d.outputs[0].name)
	}
	b.WriteString(d.includeRule())
	b.WriteString("moor checks every row and draws the table; a publish that does not fit is refused with the row and the rule, so fix it and publish again.")
	if d.check != nil {
		o := d.outputs[d.check.output]
		fmt.Fprintf(&b, " The task's check follows the %s column of %s: any %s row fails it.", o.columns[d.check.column].name, o.name,
			wordsOf(o.columns[d.check.column].of, OutcomeFail))
	}
	return b.String()
}

// includeRule tells the agent a page may include a declared table, when the task declares both: one sentence, or "".
func (d Declared) includeRule() string {
	page := slices.ContainsFunc(d.outputs, func(o DeclaredOutput) bool { return o.typ == OutputPage })
	i := slices.IndexFunc(d.outputs, func(o DeclaredOutput) bool { return o.typ == OutputTable })
	if !page || i < 0 {
		return ""
	}
	name := d.outputs[i].name
	return fmt.Sprintf("An .md report may include a table by a line ![[%s]] on its own, with %s.json or %s.csv beside it: "+
		"moor draws the table there, and the same publish makes the table's next version. ", name, name, name)
}

// rule is the output's line of Rules, without its line break.
func (o DeclaredOutput) rule() string {
	line := fmt.Sprintf("- %s (%s): ", o.name, o.typ) + outputEntryRules[o.typ]
	if len(o.columns) == 0 {
		return line
	}
	rules := make([]string, len(o.columns))
	for i, c := range o.columns {
		rules[i] = o.columnRule(c)
	}
	return line + " Its columns: " + strings.Join(rules, "; ") + "."
}

func wordsOf(ws ResultWords, outcome Outcome) string {
	var out []string
	for _, w := range ws {
		if w.Outcome == outcome {
			out = append(out, w.Word)
		}
	}
	if len(out) == 0 {
		return "failing"
	}
	return strings.Join(out, " or ")
}

func (o DeclaredOutput) columnRule(c Column) string {
	rule := c.name + " (" + columnKinds[c.typ].rule(c)
	if c.required {
		rule += ", required"
	}
	if c.unique {
		rule += ", unique"
	}
	if c.when != nil {
		rule += ", required when " + o.columns[c.when.column].name + " is " + c.when.word
	}
	return rule + ")"
}
