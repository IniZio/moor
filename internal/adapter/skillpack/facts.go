package skillpack

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Fact is one line of a repository's folder that a person or an agent wrote down: a Markdown list item. Issue is the
// issue a workaround waits on, and is empty for a fact about the repository itself.
type Fact struct {
	File  string
	Line  int
	Issue string
}

// FactProblem is what is wrong with the facts of one file.
type FactProblem struct{ File, Text string }

// Facts are the workarounds of the home's repository folders, whose issues the caller checks, and the problems found.
type Facts struct {
	Workarounds []Fact
	Problems    []FactProblem
}

var (
	listItem = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+\S`)
	fromTask = regexp.MustCompile(`\bfrom:\s*task/[A-Za-z0-9._-]+`)
	kindOf   = regexp.MustCompile(`\bkind:\s*(repo|workaround)\b(?:\s+(\S+))?`)
	issueURL = regexp.MustCompile(`^https?://[^/\s]+/[^/\s]+/[^/\s]+/issues/\d+$`)
)

// maxLines is how many line numbers a problem names before it counts the rest.
const maxLines = 8

// ReadFacts reads the list items of the Markdown under repos/. Each one before lacks (all, for nil) must carry from:
// task/<id> and kind: repo, or kind: workaround <issue URL>. Every annotated workaround is listed, old or new.
func ReadFacts(files, before fs.FS) (Facts, error) {
	var out Facts
	err := fs.WalkDir(files, ReposDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return err
		}
		data, err := fs.ReadFile(files, p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		var prior []byte
		if before != nil {
			prior, _ = fs.ReadFile(before, p)
		}
		out.read(p, string(data), string(prior))
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Facts{}, fmt.Errorf("read the facts of %s: %w", ReposDir, err)
	}
	return out, nil
}

func (f *Facts) read(file, text, prior string) {
	var bare, noIssue []int
	added := changed(factLines(prior), factLines(text))
	for _, l := range factLines(text) {
		issue, flaw := classify(l.text)
		switch {
		case issue != "":
			f.Workarounds = append(f.Workarounds, Fact{File: file, Line: l.n, Issue: issue})
		case !added[l.n]:
		case flaw == flawBare:
			bare = append(bare, l.n)
		case flaw == flawNoIssue:
			noIssue = append(noIssue, l.n)
		}
	}
	if len(bare) > 0 {
		f.Problems = append(f.Problems, FactProblem{file, "Facts on " + lines(bare) + " say neither where they came from nor what kind they are: add from: task/<id> and kind: repo, or kind: workaround <issue URL>."})
	}
	if len(noIssue) > 0 {
		f.Problems = append(f.Problems, FactProblem{file, "Workarounds on " + lines(noIssue) + " name no issue: add the URL of the issue whose fix ends each one."})
	}
}

type flaw int

const (
	flawNone flaw = iota
	flawBare
	flawNoIssue
)

// classify gives a fact line's workaround issue, or what it lacks.
func classify(line string) (string, flaw) {
	kind := kindOf.FindStringSubmatch(line)
	switch {
	case kind == nil || !fromTask.MatchString(line):
		return "", flawBare
	case kind[1] == "repo":
		return "", flawNone
	}
	issue := strings.TrimRight(kind[2], ",;.->")
	if !issueURL.MatchString(issue) {
		return "", flawNoIssue
	}
	return issue, flawNone
}

// numbered is a line of a text and its number, from 1.
type numbered struct {
	n    int
	text string
}

// factLines gives the list items of a Markdown text in order, skipping its front matter and fenced code.
func factLines(text string) []numbered {
	var out []numbered
	fence, front := "", false
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case i == 0 && trimmed == "---":
			front = true
		case front:
			front = trimmed != "---"
		case fence != "":
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
		case strings.HasPrefix(trimmed, "```"), strings.HasPrefix(trimmed, "~~~"):
			fence = trimmed[:3]
		case listItem.MatchString(line):
			out = append(out, numbered{i + 1, line})
		}
	}
	return out
}

// changed gives the numbers of the list items of now that prior lacks, each prior item matching one equal item.
func changed(prior, now []numbered) map[int]bool {
	left := map[string]int{}
	for _, l := range prior {
		left[l.text]++
	}
	out := map[int]bool{}
	for _, l := range now {
		if left[l.text] > 0 {
			left[l.text]--
			continue
		}
		out[l.n] = true
	}
	return out
}

// lines names line numbers in order, the first maxLines of them and a count of the rest.
func lines(ns []int) string {
	if len(ns) == 1 {
		return "line " + strconv.Itoa(ns[0])
	}
	named := make([]string, 0, maxLines)
	for _, n := range ns[:min(len(ns), maxLines)] {
		named = append(named, strconv.Itoa(n))
	}
	out := "lines " + strings.Join(named, ", ")
	if len(ns) > maxLines {
		out += " and " + strconv.Itoa(len(ns)-maxLines) + " more"
	}
	return out
}
