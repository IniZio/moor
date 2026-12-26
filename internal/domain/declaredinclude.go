package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Included is a declared table a page includes by a line ![[name]]: the output, the file of the publish it was read
// from, and the table checked as a publish of the output alone is checked, with Drawn the table moor drew and Cases its
// check rows when the check follows it.
type Included struct {
	Output, Entry string
	Checked
}

// includeLine is a line that holds only ![[name]].
var includeLine = regexp.MustCompile(`^!\[\[([^\[\]]+)\]\]$`)

// Expand draws each declared table that doc includes by a line ![[name]] in place of that line, the counts line above it
// when the check follows it, and cleans the whole as a report. A line with other text on it, a line inside a fenced code
// block, or a name that is no declared table stays as written. The table is read from name.json or name.csv in the
// publish's folder, which has and read look in, and checked as a publish of it alone is; a table it lacks, or one that
// does not fit its columns, is refused and the error Is ErrBadOutput. Included lists each included table once, in the
// order the page first includes it.
func (d Declared) Expand(doc string, has func(path string) bool, read func(path string) ([]byte, error)) (string, []Included, error) {
	lines := strings.Split(doc, "\n")
	var included []Included
	var code fence
	for at, line := range lines {
		i, ok := d.included(line, &code)
		if !ok {
			continue
		}
		inc, err := d.include(i, has, read)
		if err != nil {
			return "", nil, err
		}
		lines[at] = spaced(lines, at, d.drawInclude(i, inc))
		if !slices.ContainsFunc(included, func(o Included) bool { return o.Output == inc.Output }) {
			included = append(included, inc)
		}
	}
	clean, err := CleanReport(strings.Join(lines, "\n"))
	if err != nil {
		return "", nil, err
	}
	return clean, included, nil
}

// included is the index of the declared table line includes, if it is an include line outside a fenced code block.
func (d Declared) included(line string, code *fence) (int, bool) {
	if code.skips(line) {
		return 0, false
	}
	m := includeLine.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return 0, false
	}
	i, ok := d.index(m[1])
	return i, ok && d.outputs[i].typ == OutputTable
}

// include reads and checks the table at i from the folder: name.json, else name.csv.
func (d Declared) include(i int, has func(path string) bool, read func(path string) ([]byte, error)) (Included, error) {
	name := d.outputs[i].name
	for _, entry := range []string{name + ".json", name + ".csv"} {
		if !has(entry) {
			continue
		}
		data, err := read(entry)
		if err != nil {
			return Included{}, fmt.Errorf("read %s: %w", entry, err)
		}
		checked, err := d.checkOutput(i, entry, data, has)
		if err != nil {
			return Included{}, err
		}
		return Included{Output: name, Entry: entry, Checked: checked}, nil
	}
	return Included{}, badOutput("the line ![[%s]] includes the table %s, but the folder holds neither %s.json nor %s.csv: "+
		"put one of them beside the report and publish again", name, name, name, name)
}

// drawInclude is the table at i as the page shows it: under the counts line when the check follows it.
func (d Declared) drawInclude(i int, inc Included) string {
	if d.check == nil || d.check.output != i {
		return inc.Drawn
	}
	return caseDoc{words: d.CheckWords()}.countsLine(inc.Cases) + "\n\n" + inc.Drawn
}

// spaced is block with a blank line on each side where the line beside lines[at] holds text, so it stands as its own
// block.
func spaced(lines []string, at int, block string) string {
	if at > 0 && strings.TrimSpace(lines[at-1]) != "" {
		block = "\n" + block
	}
	if at+1 < len(lines) && strings.TrimSpace(lines[at+1]) != "" {
		block += "\n"
	}
	return block
}
