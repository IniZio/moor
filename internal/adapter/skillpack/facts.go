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

// ReadFacts reads each list item of the Markdown files under repos/, outside front matter and fenced code. Each must
// carry from: task/<id> and kind: repo, or kind: workaround with the URL of the issue whose fix ends it.
func ReadFacts(files fs.FS) (Facts, error) {
	var out Facts
	err := fs.WalkDir(files, ReposDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return err
		}
		data, err := fs.ReadFile(files, p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		out.read(p, string(data))
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Facts{}, fmt.Errorf("read the facts of %s: %w", ReposDir, err)
	}
	return out, nil
}

func (f *Facts) read(file, text string) {
	var bare, noIssue []int
	for _, l := range factLines(text) {
		n, kind := l.n, kindOf.FindStringSubmatch(l.text)
		switch {
		case kind == nil || !fromTask.MatchString(l.text):
			bare = append(bare, n)
		case kind[1] == "repo":
		case !issueURL.MatchString(strings.TrimRight(kind[2], ",;.->")):
			noIssue = append(noIssue, n)
		default:
			f.Workarounds = append(f.Workarounds, Fact{File: file, Line: n, Issue: strings.TrimRight(kind[2], ",;.->")})
		}
	}
	if len(bare) > 0 {
		f.Problems = append(f.Problems, FactProblem{file, "Facts on " + lines(bare) + " say neither where they came from nor what kind they are: add from: task/<id> and kind: repo, or kind: workaround <issue URL>."})
	}
	if len(noIssue) > 0 {
		f.Problems = append(f.Problems, FactProblem{file, "Workarounds on " + lines(noIssue) + " name no issue: add the URL of the issue whose fix ends each one."})
	}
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
