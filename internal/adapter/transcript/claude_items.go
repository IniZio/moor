package transcript

import (
	"encoding/json"
	"fmt"
	"html"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// claudeParser reads the lines of one Claude Code session log. It keeps the tool calls whose result it waits for.
type claudeParser struct {
	tools map[string]domain.ToolData
}

func newClaudeParser() Parser { return &claudeParser{tools: map[string]domain.ToolData{}} }

type claudeEntry struct {
	Type        string `json:"type"`
	UUID        string `json:"uuid"`
	IsSidechain bool   `json:"isSidechain"`
	IsMeta      bool   `json:"isMeta"`
	Timestamp   string `json:"timestamp"`
	CWD         string `json:"cwd"`
	Message     struct {
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
}

// Line reads one line. A line of a subagent, a system or meta line, a thinking block and a line that does not parse,
// such as one half written, give nothing. Each text block of the model is one whole message.
func (p *claudeParser) Line(line []byte) []Item {
	var e claudeEntry
	if json.Unmarshal(line, &e) != nil || e.IsSidechain || e.IsMeta || e.UUID == "" || e.Message.Model == "<synthetic>" {
		return nil
	}
	var blocks []claudeBlock
	if json.Unmarshal(e.Message.Content, &blocks) != nil {
		var text string
		if json.Unmarshal(e.Message.Content, &text) != nil || e.Type != "user" {
			return nil
		}
		blocks = []claudeBlock{{Type: "text", Text: text}}
	}
	at, _ := time.Parse(time.RFC3339, e.Timestamp)
	var out []Item
	for i, b := range blocks {
		out = append(out, p.block(e, b, i, at)...)
	}
	return out
}

func (p *claudeParser) block(e claudeEntry, b claudeBlock, i int, at time.Time) []Item {
	switch {
	case b.Type == "text":
		return text(e, b.Text, i, at)
	case b.Type == "tool_use" && e.Type == "assistant":
		return p.use(b, e.CWD, at)
	case b.Type == "tool_result" && e.Type == "user":
		return p.result(b, at)
	}
	return nil
}

// text is the message a text block of a person's line or of the model's makes, none for an empty one or the wrapper of a command.
func text(e claudeEntry, raw string, i int, at time.Time) []Item {
	t := strings.TrimSpace(raw)
	role := domain.RoleAgent
	if e.Type == "user" {
		role = domain.RolePerson
	}
	if t == "" || (role == domain.RolePerson && (strings.HasPrefix(t, "<command-") || strings.HasPrefix(t, "<local-command-"))) {
		return nil
	}
	if role == domain.RolePerson && strings.HasPrefix(t, "<task-notification>") {
		return notification(t, e.UUID, i, at)
	}
	return []Item{message(role, t, e.UUID, i, at)}
}

var notifyField = regexp.MustCompile(`(?s)<(status|summary)>(.*?)</(?:status|summary)>`)

// notification is the line Claude Code types into its own session when a background command ends. Nobody wrote it, so
// it is a finished step that says what ended, as its summary words it, and never a person's line.
func notification(t, uuid string, block int, at time.Time) []Item {
	fields := map[string]string{}
	for _, m := range notifyField.FindAllStringSubmatch(t, -1) {
		fields[m[1]] = html.UnescapeString(strings.TrimSpace(m[2]))
	}
	id := "notify-" + uuid
	if block > 0 {
		id = fmt.Sprintf("%s/%d", id, block)
	}
	summary := cmpOr(fields["summary"], "A background command ended")
	d := domain.ToolData{ID: id, Name: "BackgroundTask", Title: shorten(summary), Detail: summary, Status: domain.ToolCompleted, Started: at, Ended: at}
	if s := fields["status"]; s != "" && s != "completed" {
		d.Status = domain.ToolFailed
	}
	return []Item{{domain.KindTool, d}}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func message(role, text, uuid string, block int, at time.Time) Item {
	id := uuid
	if block > 0 {
		id = fmt.Sprintf("%s/%d", uuid, block)
	}
	return Item{domain.KindMessage, domain.MessageData{Role: role, Text: text, Source: domain.SourceTranscript, ID: id, At: at}}
}

func (p *claudeParser) use(b claudeBlock, cwd string, at time.Time) []Item {
	if b.Name == "TodoWrite" {
		return planOf(b)
	}
	d := domain.ToolData{ID: b.ID, Name: b.Name, Title: claudeTitle(b.Name, b.Input, cwd), Detail: claudeDetail(b.Input), Status: domain.ToolInProgress, Started: at}
	p.tools[b.ID] = d
	return []Item{{domain.KindTool, d}}
}

func (p *claudeParser) result(b claudeBlock, at time.Time) []Item {
	d, ok := p.tools[b.ToolUseID]
	if !ok {
		return nil
	}
	delete(p.tools, b.ToolUseID)
	d.Status, d.Ended = domain.ToolCompleted, at
	if b.IsError {
		d.Status = domain.ToolFailed
	}
	return []Item{{domain.KindTool, d}}
}

func planOf(b claudeBlock) []Item {
	var in struct {
		Todos []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		} `json:"todos"`
	}
	if json.Unmarshal(b.Input, &in) != nil || b.ID == "" {
		return nil
	}
	plan := domain.PlanData{ID: b.ID, Entries: []domain.PlanEntry{}}
	for _, t := range in.Todos {
		plan.Entries = append(plan.Entries, domain.PlanEntry{Text: t.Content, Status: t.Status})
	}
	return []Item{{domain.KindPlan, plan}}
}

const titleMax = 120

// detailMax bounds the command a call shows in full.
const detailMax = 4000

// claudeDetail is the command a call ran, in full, or nothing for a call that ran none.
func claudeDetail(input json.RawMessage) string {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(input, &in) != nil {
		return ""
	}
	r := []rune(strings.TrimSpace(in.Command))
	if len(r) > detailMax {
		return string(r[:detailMax]) + "…"
	}
	return string(r)
}

// claudeTitle is the one line a tool call shows as: what it ran, read or searched for, or the name of a tool that
// has no such argument.
func claudeTitle(name string, input json.RawMessage, cwd string) string {
	var in struct {
		Command  string `json:"command"`
		FilePath string `json:"file_path"`
		Path     string `json:"path"`
		Notebook string `json:"notebook_path"`
		Pattern  string `json:"pattern"`
	}
	_ = json.Unmarshal(input, &in)
	file := relTo(cwd, in.FilePath+in.Path+in.Notebook)
	switch {
	case strings.HasPrefix(name, "mcp__"):
		server, tool, _ := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
		return server + "." + tool
	case name == "Bash" && in.Command != "":
		first, _, _ := strings.Cut(strings.TrimSpace(in.Command), "\n")
		return shorten("Ran " + first)
	case name == "Read" && file != "":
		return shorten("Read " + file)
	case (name == "Edit" || name == "MultiEdit" || name == "NotebookEdit") && file != "":
		return shorten("Edited " + file)
	case name == "Write" && file != "":
		return shorten("Wrote " + file)
	case name == "Grep" && in.Pattern != "":
		return shorten("Searched " + in.Pattern)
	case name == "Glob" && in.Pattern != "":
		return shorten("Listed " + in.Pattern)
	}
	return name
}

func relTo(cwd, p string) string {
	if cwd != "" && strings.HasPrefix(p, path.Clean(cwd)+"/") {
		return strings.TrimPrefix(p, path.Clean(cwd)+"/")
	}
	return p
}

func shorten(s string) string {
	if r := []rune(s); len(r) > titleMax {
		return string(r[:titleMax]) + "…"
	}
	return s
}
