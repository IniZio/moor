package web

import (
	"bytes"
	"cmp"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/IniZio/moor/internal/domain"
)

// The kinds of a thread item.
const (
	itemPerson = "person"
	itemAgent  = "agent"
	itemTool   = "tool"
	itemAsk    = "ask"
	// itemFold is the turn's work folded to one line, which opens to the items it holds.
	itemFold = "fold"
	// itemSource is the saved task or event that started the task, folded to one line that opens to its prompt.
	itemSource = "source"
)

// inTheTerminal stands where the author of a line typed straight into the terminal would be.
const inTheTerminal = "In the terminal"

// reviewLine is the folded line moor's review prompt shows as.
const reviewLine = "Review by moor"

// namedOncePerRun is items[i] with its author left off when the line before it is another line of the same person, so a
// run of lines by someone else carries their name above the first only.
func namedOncePerRun(items []threadItem, i int) threadItem {
	it := items[i]
	if i > 0 && it.By != "" && items[i-1].Kind == it.Kind && items[i-1].By == it.By && items[i-1].ByURL == it.ByURL {
		it.By = ""
	}
	return it
}

// anchorAttr is the id of a row a link lands on, and nothing for a row with none.
func anchorAttr(it threadItem) templ.Attributes {
	if it.Anchor == "" {
		return nil
	}
	return templ.Attributes{"id": it.Anchor}
}

// threadItem is one thing in the conversation: a message of a person or the agent, one call of a tool, or the place an
// ask opened.
type threadItem struct {
	Kind string
	// By is who typed a person's message, empty for the viewer's own.
	By    string
	Paras []string
	// Line is a tool call's title, or the one line a fold or a source folds to. Detail is the call in full and Status is
	// running or failed, else empty. Glyph is the icon of a source line.
	Line   string
	Name   string
	Detail string
	Status string
	Glyph  string
	// AskID names the ask a thread item of that kind stands for.
	AskID string
	// HTML is an agent message drawn from its markdown, with raw HTML left out.
	HTML string
	// Nested is what a fold holds.
	Nested []threadItem
	// Note is the sentence under a person's line that has not gone in.
	Note string
	// ByURL is the address of what By wrote when it was outside moor, such as a comment on GitHub, and Anchor the id the
	// row answers to, so a link to the line lands on it.
	ByURL, Anchor string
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

// toolItem is one call of a tool as a line of the conversation, titled in plain words.
func toolItem(d domain.ToolData) threadItem {
	title := plainTitle(d)
	return threadItem{Kind: itemTool, Line: title, Name: d.Name, Detail: cmp.Or(d.Detail, title), Status: toolStatus(d.Status)}
}

// toolStatus is running while a call is under way and failed once it failed, and nothing for a call that is done.
func toolStatus(status string) string {
	switch status {
	case domain.ToolPending, domain.ToolInProgress:
		return "running"
	case domain.ToolFailed:
		return "failed"
	}
	return ""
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
		return who + " is waiting for " + v.answersWanted() + " · " + v.Facts.Dur
	case v.Row.Idle:
		return who + " is idle until a message · " + v.Facts.Dur
	case v.Live && v.WaitsFor != nil:
		return strings.TrimSuffix(v.WaitsFor.Waits, ".") + " · " + v.Facts.Dur
	case v.Queued:
		return "Waiting for a machine · " + v.Facts.Dur
	case v.Live && !v.AgentRuns:
		return "Starting " + strings.ToLower(who[:1]) + who[1:] + " · " + v.Facts.Dur
	case v.Live:
		return who + " is working · " + v.Facts.Dur
	case v.Row.Group == domain.GroupFailed:
		return "Failed after " + v.Facts.Dur + "."
	case v.Stop == stopRevoked:
		return "Stopped before it started. Its machine was revoked."
	case v.Row.Group == domain.GroupCancelled:
		return "Stopped after " + v.Facts.Dur + "."
	}
	return strings.TrimSpace("Worked for " + v.Facts.Dur + ". " + v.BoxLine)
}

// agentRuns says the task's agent has its prompt, or has said or done something, so it is at work.
func agentRuns(t domain.Task, tl *timeline, th thread) bool {
	_, prompted := tl.notes[domain.PhasePrompt]
	return !notStarted(t.State) && (prompted || th.Agent)
}

// answersWanted words whose answers the agent waits for: a count when two or more questions are open, else the one
// answer, which is the viewer's unless the question went to others only.
func (v runView) answersWanted() string {
	var open []askView
	for _, a := range v.Asks {
		if a.State == askOpen {
			open = append(open, a)
		}
	}
	switch {
	case len(open) >= 2:
		return strconv.Itoa(len(open)) + " answers"
	case len(open) == 1 && !open[0].ToMe && len(open[0].ToNames) > 0:
		return joinNames(open[0].ToNames) + "'s answer"
	}
	return "your answer"
}

// statusPose is the moorhen that leads the status line: cheering a done task, waiting on a person, a machine or the
// agent's start, down on a failed one, at rest for a stopped one, else at work.
func (v runView) statusPose() CharacterPose {
	switch {
	case v.Asking, v.Live && (v.WaitsFor != nil || !v.AgentRuns):
		return PoseWaiting
	case v.Live:
		return PoseWorking
	case v.Row.Group == domain.GroupDone:
		return PoseCheer
	case v.Row.Group == domain.GroupFailed:
		return PoseFailed
	}
	return PoseRest
}

// bareAddress is a web address written in the text, its trailing punctuation left out, whatever the host.
var bareAddress = regexp.MustCompile(`https?://[^\s<>"']*[^\s<>"'.,;:!?)\]]`)

// agentMarkdown draws what an agent says: summaries' rules, so no raw HTML and links in a new tab, a bare address as a
// link, and a line break where the agent broke the line.
var agentMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.NewLinkify(extension.WithLinkifyURLRegexp(bareAddress))),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(newTabLinks{}, 100), util.Prioritized(noRules{}, 200))),
	goldmark.WithRendererOptions(gmhtml.WithHardWraps()),
)

// noRules drops the horizontal rules of an agent's message.
type noRules struct{}

func (noRules) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	var rules []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if _, ok := n.(*ast.ThematicBreak); ok && entering {
			rules = append(rules, n)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range rules {
		n.Parent().RemoveChild(n.Parent(), n)
	}
}

// agentHTML draws an agent's message from markdown.
func agentHTML(md string) string {
	var out bytes.Buffer
	if err := agentMarkdown.Convert([]byte(md), &out); err != nil {
		return "<p>" + html.EscapeString(md) + "</p>"
	}
	return out.String()
}
