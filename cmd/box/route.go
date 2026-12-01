package main

import (
	"regexp"
	"strings"
)

// route is where the bash wrapper runs a command line. run is the argv to run on the desk, with no shell, and
// cwdFile the file Claude Code reads the working folder back from; skip runs nothing; neither sends it to the Box.
type route struct {
	run     []string
	cwdFile string
	skip    bool
}

// onDesk are the programs that run without a Box, so that answering a question never starts one. box is one: it
// asks the portal for a Box itself, so it must not wait for the main Box.
var onDesk = map[string]string{
	"publish": "/usr/local/bin/publish", "/usr/local/bin/publish": "/usr/local/bin/publish",
	"refused": "/usr/local/bin/refused", "/usr/local/bin/refused": "/usr/local/bin/refused",
	"box": "/usr/local/bin/box", "/usr/local/bin/box": "/usr/local/bin/box",
}

// claudeTail is the end of the line Claude Code 2.1 runs a Bash command with: eval of the quoted command, then the
// working folder written to a file.
var claudeTail = regexp.MustCompile(` < /dev/null && pwd -P >\| (/[A-Za-z0-9._/-]+)$`)

// routeOf reads line as a few plain words and nothing else. The prelude Claude Code puts before eval is never run
// on the desk: publish and refused need nothing from it.
func routeOf(line string) route {
	switch {
	case line == "env":
		// Claude Code reads the shell's environment with a bare "bash -c env"; the desk's own is the true answer.
		return route{run: []string{"/usr/bin/env"}}
	case strings.HasPrefix(line, "SNAPSHOT_FILE="):
		// Claude Code's shell snapshot would land in the Box, where the desk never reads it.
		return route{skip: true}
	}
	if m := claudeTail.FindStringSubmatchIndex(line); m != nil {
		return route{run: evaluated(line[:m[0]]), cwdFile: line[m[2]:m[3]]}.orBox()
	}
	return route{run: program(line)}.orBox()
}

// evaluated is the argv of the command head hands to eval as its last word, or nil. The first " && eval " whose
// rest is one word is Claude Code's own: a later one sits inside that word.
func evaluated(head string) []string {
	const eval = " && eval "
	for i, at := 0, strings.Index(head, eval); at >= 0; at = strings.Index(head[i:], eval) {
		i += at + len(eval)
		if w, ok := words(head[i:]); ok && len(w) == 1 {
			return program(w[0])
		}
	}
	return nil
}

func (r route) orBox() route {
	if r.run == nil {
		return route{}
	}
	return r
}

func program(line string) []string {
	w, ok := words(line)
	if !ok || len(w) == 0 || onDesk[w[0]] == "" {
		return nil
	}
	return append([]string{onDesk[w[0]]}, w[1:]...)
}

// words splits line as the shell would when it holds only quoting: unquoted words of plain characters, single and
// double quotes around anything but $, backticks, backslashes and line breaks. Anything else is not plain.
func words(line string) ([]string, bool) {
	if strings.ContainsAny(line, "$`\\\n\r\x00") {
		return nil, false
	}
	var out []string
	for i := skipBlanks(line, 0); i < len(line); i = skipBlanks(line, i) {
		w, next, ok := word(line, i)
		if !ok {
			return nil, false
		}
		out, i = append(out, w), next
	}
	return out, true
}

func word(line string, i int) (string, int, bool) {
	var b strings.Builder
	for i < len(line) && !blank(line[i]) {
		switch c := line[i]; {
		case c == '\'' || c == '"':
			end := strings.IndexByte(line[i+1:], c)
			if end < 0 {
				return "", 0, false
			}
			b.WriteString(line[i+1 : i+1+end])
			i += end + 2
		case plain(c):
			b.WriteByte(c)
			i++
		default:
			return "", 0, false
		}
	}
	return b.String(), i, true
}

func blank(c byte) bool { return c == ' ' || c == '\t' }

func skipBlanks(line string, i int) int {
	for i < len(line) && blank(line[i]) {
		i++
	}
	return i
}

func plain(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("_./:,@%+=-", c) >= 0
}
