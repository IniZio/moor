// Package transcript reads what a harness's session spent from the transcript files it writes in the desk. Each
// harness has its own reader; a harness with none reports nothing.
package transcript

import (
	"io"

	"github.com/IniZio/moor/internal/domain"
)

// Reader reads one harness's transcripts: the files below Dir, a path under the desk user's home, whose names end
// in Suffix, read one after another in no set order.
type Reader struct {
	Dir    string
	Suffix string
	Read   func(io.Reader) (domain.Usage, error)
	// Parser makes the parser of one session's lines, which keeps what it needs across them, such as the tool calls
	// still waiting for their result.
	Parser func() Parser
}

// Item is one row a harness's log tells: Kind is domain.KindMessage, KindTool or KindPlan, and Data its
// domain.MessageData, ToolData or PlanData. A tool call comes first as in progress, then again with its end.
type Item struct {
	Kind domain.EventKind
	Data any
}

// Parser turns the lines of a log, in order, into items.
type Parser interface {
	Line(line []byte) []Item
}

var readers = map[string]Reader{
	"claude": {Dir: ".claude/projects", Suffix: ".jsonl", Read: claudeUsage, Parser: newClaudeParser},
}

// For is the reader of the harness, false for one whose transcript none reads.
func For(harness string) (Reader, bool) {
	r, ok := readers[harness]
	return r, ok
}
