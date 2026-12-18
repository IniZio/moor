package web

import (
	"bytes"
	"cmp"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// The kinds of a thread item.
const (
	itemPerson = "person"
	itemAgent  = "agent"
	itemTools  = "tools"
	itemAsk    = "ask"
	// itemFold is the turn's work folded to one line, which opens to the items it holds.
	itemFold = "fold"
	// itemSource is the saved task or event that started the task, folded to one line that opens to its prompt.
	itemSource = "source"
)

// toolView is one tool call of the agent: its one-line title and where it stands, one of the domain's tool statuses.
type toolView struct {
	Title  string
	Name   string
	Status string
}

// threadItem is one thing in the conversation: a message of a person or the agent, a run of consecutive tool calls
// folded to one line, or the place an ask opened.
type threadItem struct {
	Kind string
	// By is who typed a person's message.
	By    string
	Paras []string
	// Tools is a run of consecutive calls. Line is the one line it folds to, and Status is running or failed, else empty.
	Tools  []toolView
	Line   string
	Status string
	// AskID names the ask a thread item of that kind stands for.
	AskID string
	// HTML is an agent message drawn from its markdown, with raw HTML left out.
	HTML string
	// Nested is what a fold holds.
	Nested []threadItem
}

// planEntryView is a step of the plan; State is done, now or next.
type planEntryView struct {
	Text  string
	State string
}

// planView is the agent's plan as it stands, folded to one line such as "Plan · 2 of 4 done".
type planView struct {
	Line    string
	Entries []planEntryView
}

// paragraphs splits a message at its blank lines, so a long reply reads as the paragraphs it was written in.
func paragraphs(text string) []string {
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// toolKind sorts a tool call by what it did, for the count line a run of them folds to.
func toolKind(name string) int {
	switch strings.ToLower(name) {
	case "bash", "execute", "shell", "bashoutput":
		return kindCommand
	case "read", "fetch", "webfetch":
		return kindRead
	case "edit", "write", "multiedit", "notebookedit", "delete", "move":
		return kindEdit
	case "grep", "glob", "search", "ls", "websearch":
		return kindSearch
	}
	return kindOther
}

const (
	kindCommand = iota
	kindRead
	kindEdit
	kindSearch
	kindOther
)

// countWords is the verb, past and present, and the noun of a kind, singular and plural.
var countWords = [...]struct{ past, present, one, many string }{
	kindCommand: {"ran", "running", "command", "commands"},
	kindRead:    {"read", "reading", "file", "files"},
	kindEdit:    {"edited", "editing", "file", "files"},
	kindSearch:  {"searched", "searching", "time", "times"},
	kindOther:   {"used", "using", "tool", "tools"},
}

// foldLine is the one line a run of tool calls folds to: the title of a lone call, else counts such as "Ran 3 commands,
// read 2 files". A run with a call still under way is in the present tense.
func foldLine(tools []toolView) string {
	if len(tools) == 1 {
		return tools[0].Title
	}
	var counts [len(countWords)]int
	for _, t := range tools {
		counts[toolKind(t.Name)]++
	}
	live := toolsStatus(tools) == "running"
	var parts []string
	for k, n := range counts {
		if n == 0 {
			continue
		}
		w := countWords[k]
		verb, noun := w.past, w.many
		if live {
			verb = w.present
		}
		if n == 1 {
			noun = w.one
		}
		parts = append(parts, fmt.Sprintf("%s %d %s", verb, n, noun))
	}
	line := strings.Join(parts, ", ")
	return strings.ToUpper(line[:1]) + line[1:]
}

// toolsStatus is running when a call is under way, else failed when one failed, else empty.
func toolsStatus(tools []toolView) string {
	failed := false
	for _, t := range tools {
		switch t.Status {
		case domain.ToolPending, domain.ToolInProgress:
			return "running"
		case domain.ToolFailed:
			failed = true
		}
	}
	if failed {
		return "failed"
	}
	return ""
}

func toolOf(d domain.ToolData) toolView {
	return toolView{Title: plainTitle(d), Name: d.Name, Status: d.Status}
}

// moorTools are what moor's own MCP tools are called to a person, by the tool's name in the server.
var moorTools = map[string]string{
	"refused": "Checked refused requests", "publish": "Published a result page", "ask": "Asked a person",
	"propose": "Proposed a change", "box_exec": "Ran in the Box", "box_wait": "Ran in the Box", "box_kill": "Ran in the Box",
	"ToolSearch": "Looked up tools",
}

// plainTitle is a tool call's title in words: moor's own tools by what they do, any other by its own title or name.
func plainTitle(d domain.ToolData) string {
	if tool, ok := strings.CutPrefix(d.Name, "mcp__moor__"); ok {
		if t, known := moorTools[tool]; known {
			return t
		}
		if strings.HasPrefix(tool, "box_") {
			return "Ran in the Box"
		}
	}
	if t, ok := moorTools[d.Name]; ok && d.Name == "ToolSearch" {
		return t
	}
	return cmp.Or(d.Title, d.Name)
}

func planOf(d domain.PlanData) *planView {
	if len(d.Entries) == 0 {
		return nil
	}
	p := &planView{}
	done, now := 0, false
	for _, e := range d.Entries {
		state := "next"
		switch {
		case e.Status == domain.ToolCompleted:
			state = "done"
			done++
		case !now && (e.Status == domain.ToolInProgress || e.Status == domain.ToolFailed):
			state, now = "now", true
		}
		p.Entries = append(p.Entries, planEntryView{Text: e.Text, State: state})
	}
	p.Line = "Plan · " + strconv.Itoa(done) + " of " + strconv.Itoa(len(d.Entries)) + " done"
	return p
}

// askAt finds an ask of the page by its id.
func (v runView) askAt(id string) (int, bool) {
	for i, a := range v.Asks {
		if a.ID == id {
			return i, true
		}
	}
	return 0, false
}

// unplacedAsks are the asks whose opening no row marks, such as those of a task older than the ask rows. They close the
// conversation, as the page drew them before.
func (v runView) unplacedAsks() []int {
	placed := map[string]bool{}
	v.Thread.walk(func(it threadItem) {
		if it.Kind == itemAsk {
			placed[it.AskID] = true
		}
	})
	var out []int
	for i, a := range v.Asks {
		if !placed[a.ID] {
			out = append(out, i)
		}
	}
	return out
}

// statusLine is the one line under the conversation: what the task is doing, or how long it worked and how it ended.
func (v runView) statusLine() string {
	who := v.Facts.Harness
	if who == "" {
		who = "The agent"
	}
	switch {
	case v.Asking:
		return who + " is waiting for your answer · " + v.Facts.Dur
	case v.Live && v.WaitsFor != nil:
		return v.WaitsFor.Head + " · " + v.Facts.Dur
	case v.Live:
		return who + " is working · " + v.Facts.Dur
	case v.Row.Group == domain.GroupFailed:
		return "Failed after " + v.Facts.Dur + "."
	case v.Row.Group == domain.GroupCancelled:
		return "Stopped after " + v.Facts.Dur + "."
	}
	line := "Worked for " + v.Facts.Dur + "."
	if v.Containers != "" {
		line += " " + v.Containers
	}
	return line
}

// agentHTML draws an agent's message from markdown as summaries are, so raw HTML is left out, unsafe links dropped and
// links open in a new tab with rel noopener.
func agentHTML(md string) string {
	var out bytes.Buffer
	if err := summaryMarkdown.Convert([]byte(md), &out); err != nil {
		return "<p>" + html.EscapeString(md) + "</p>"
	}
	return out.String()
}
