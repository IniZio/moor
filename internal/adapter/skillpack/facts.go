package skillpack

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

// Fact is a workaround line of a repository's folder, a Markdown list item marked kind: workaround with the issue it
// waits on.
type Fact struct {
	File  string
	Line  int
	Issue string
}

var (
	listItem   = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+\S`)
	workaround = regexp.MustCompile(`\bkind:\s*workaround\s+(\S+)`)
	issueURL   = regexp.MustCompile(`^https?://[^/\s]+/[^/\s]+/[^/\s]+/issues/\d+$`)
)

// ReadFacts lists the workarounds among the list items of the Markdown under repos/, whose issues the caller checks.
func ReadFacts(files fs.FS) ([]Fact, error) {
	var out []Fact
	err := fs.WalkDir(files, ReposDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return err
		}
		data, err := fs.ReadFile(files, p)
		if err != nil {
			return fmt.Errorf("read %s: %w", p, err)
		}
		out = append(out, workaroundsOf(p, string(data))...)
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read the facts of %s: %w", ReposDir, err)
	}
	return out, nil
}

// workaroundsOf gives the list items of a file that name an issue they wait on.
func workaroundsOf(file, text string) []Fact {
	var out []Fact
	for _, l := range factLines(text) {
		m := workaround.FindStringSubmatch(l.text)
		if m == nil {
			continue
		}
		if issue := strings.TrimRight(m[1], ",;.->"); issueURL.MatchString(issue) {
			out = append(out, Fact{File: file, Line: l.n, Issue: issue})
		}
	}
	return out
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
