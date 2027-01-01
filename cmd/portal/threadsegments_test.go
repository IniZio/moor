package main

import (
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

// ran is the log's rows of one call of a tool other than the reply tool, which completed.
func (g *threadRig) ran(name string) {
	g.t.Helper()
	id := "toolu_" + g.next()
	g.logged(domain.KindTool, domain.ToolData{ID: id, Name: name, Status: domain.ToolInProgress})
	g.logged(domain.KindTool, domain.ToolData{ID: id, Name: name, Status: domain.ToolCompleted})
}

// The reviewer's first case: the agent replies "On it.", runs five commands and writes the real answer with no second
// reply call. The thread gets both.
func TestAnEarlyReplyLeavesTheFinalAnswerItsOwnPost(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("why is CI red?")
	g.reply("On it.")
	g.replyCall(domain.ToolCompleted)
	for range 5 {
		g.ran("Bash")
	}
	g.agentSaid("The lint step fails on main.go.")
	g.turnEnds(2)
	g.wantThread("Changed the copy.", "On it.", "The lint step fails on main.go.")
}

// The reviewer's second case: mia sends two lines in a row, and turn 3's line and first words reach the log before turn
// 2's note. Every answer is posted once, in order, and turn 3's first words are an extra line.
func TestTwoLinesInARowLeaveEachTheirAnswer(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("one?")
	g.agentSaid("One done.")
	g.transcribed("two?")
	g.agentSaid("Looking at two.")
	g.turnEnds(2)
	g.agentSaid("Two done.")
	g.turnEnds(3)
	g.wantThread("Changed the copy.", "One done.", "Looking at two.", "Two done.")
}

// The reviewer's third case: the turn's final words reach the log after its note. The next note posts them, and the
// earlier line the turn posted is an extra.
func TestFinalWordsAfterTheNoteArePostedAtTheNextNote(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("status?")
	g.agentSaid("Let me look.")
	g.turnEnds(2)
	g.agentSaid("All green.")
	g.transcribed("thanks")
	g.agentSaid("Any time.")
	g.turnEnds(3)
	g.wantThread("Changed the copy.", "Let me look.", "All green.", "Any time.")
}

// A reply as the turn's last tool call, then a closing line: the agent already said it, so only the reply is posted.
func TestAReplyThenAClosingLineLeavesOnlyTheReply(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("status?")
	g.ran("Bash")
	g.reply("All green.")
	g.replyCall(domain.ToolCompleted)
	g.agentSaid("Done.")
	g.turnEnds(2)
	g.wantThread("Changed the copy.", "All green.")
}

// The agent writes its answer, then calls the reply tool with it: the reply is the one post.
func TestAWordsThenReplyPostsOnce(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("status?")
	g.agentSaid("All green.")
	g.reply("All green.")
	g.replyCall(domain.ToolCompleted)
	g.turnEnds(2)
	g.wantThread("Changed the copy.", "All green.")
}

// A turn of tool calls only says nothing, so its end posts nothing.
func TestATurnOfToolCallsOnlyPostsNothing(t *testing.T) {
	t.Parallel()
	g := newThreadRig(t)
	g.answered()
	g.transcribed("rerun the build")
	g.ran("Bash")
	g.ran("Read")
	g.turnEnds(2)
	g.wantThread("Changed the copy.")
}
