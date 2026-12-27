package domain

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// Tool is a tool server a repository declares for its agent: a program that speaks MCP on its standard input and
// output. Run is one shell line, run in the task's main Box from the repository's work tree, never on the desk.
type Tool struct {
	Name string
	Run  string
}

// MaxTools is how many tool servers a repository may declare, and MaxToolRun the longest run line in bytes.
const (
	MaxTools   = 1
	MaxToolRun = 1000
)

// Desk variables that carry the declared tool to the harness launcher: its name and the whole line the Box runs.
// ToolBoxOnly marks a bash call the desk's wrapper must send to the Box with no desk route at all.
const (
	ToolEnv     = "MOOR_TOOL"
	ToolRunEnv  = "MOOR_TOOL_RUN"
	ToolBoxOnly = "MOOR_BOX_ONLY"
)

// ToolReach is what a person reads on a proposal that adds or changes the tools of a repository's settings.
const ToolReach = "Every task start on this repository runs this program with the agent. It runs in the Box and " +
	"reaches what the Box reaches, but it cannot see the agent's key or the task's token."

// terminalCodes are the colour and cursor codes a program writes to a terminal.
var terminalCodes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

var toolName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// CheckTool refuses a tool whose name or run line a launcher could not take as it is.
func CheckTool(t Tool) error {
	switch {
	case !toolName.MatchString(t.Name) || len(t.Name) > 40:
		return fmt.Errorf("%w: tool name %q is lower-case letters, digits and hyphens, at most 40", ErrBadSettings, t.Name)
	case t.Name == "moor":
		return fmt.Errorf("%w: tool name moor is moor's own tools", ErrBadSettings)
	case strings.TrimSpace(t.Run) == "":
		return fmt.Errorf("%w: tool %s needs a run line", ErrBadSettings, t.Name)
	case strings.ContainsAny(t.Run, "\r\n\x00"):
		return fmt.Errorf("%w: the run line of tool %s is one line", ErrBadSettings, t.Name)
	case len(t.Run) > MaxToolRun:
		return fmt.Errorf("%w: the run line of tool %s is over %d bytes", ErrBadSettings, t.Name, MaxToolRun)
	}
	return nil
}

// ToolLine is the line the Box's shell runs for tool t of a task whose work tree is dir below Workspace.
func ToolLine(dir string, t Tool) string {
	return "cd " + shellQuote(path.Join(Workspace, dir)) + " && " + t.Run
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ToolNotStarted is the note a task gets when its declared tool did not start, with the first line of why, a program's
// own words, cut to 300 characters with no terminal codes or control characters.
func ToolNotStarted(name, why string) string {
	why, _, _ = strings.Cut(strings.TrimSpace(why), "\n")
	why = terminalCodes.ReplaceAllString(why, "")
	why = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, why)
	if r := []rune(why); len(r) > 300 {
		why = string(r[:300])
	}
	return NoteText(PhaseToolNotStarted, fmt.Sprintf("The declared tool %s did not start: %s. The agent runs without it.", name, strings.TrimRight(why, ". ")))
}
