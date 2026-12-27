package web

import (
	"cmp"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// reopenLine is the person's line that reopened a task, and who wrote it as the page names them.
type reopenLine struct {
	at slot
	by string
}

// reopenedNote is the sentence under the line that reopened a task: the agent picks up its session saved at saved, or,
// with saved zero, gets the written summary.
func reopenedNote(by, agent string, saved time.Time) string {
	if saved.IsZero() {
		return "Reopened by " + by + ". " + agent + " gets a written summary of this conversation."
	}
	return "Reopened by " + by + ". " + agent + " picks up its saved session from " + saved.UTC().Format("2 Jan 15:04") + "."
}

// reopening notes the line d on item when it is the one that reopened the task, and gives who wrote it, empty when it is
// not.
func (b *threadBuilder) reopening(d domain.MessageData, item *threadItem) string {
	if !b.reopened {
		return ""
	}
	b.reopened = false
	by := cmp.Or(b.writer(d), b.names.label(d.By))
	item.Note = reopenedNote(by, agentOr(b.task.Harness, "The agent"), time.Time{})
	return by
}

// reopenedAt keeps the line s of by, if by is set, as the one a later note of the saved session changes.
func (b *threadBuilder) reopenedAt(by string, s slot) {
	if by != "" {
		b.reopen = &reopenLine{at: s, by: by}
	}
}

// sessionNote words the line that reopened the task by the note of its start's saved session: carried, with the time it
// was saved, or not put back.
func (b *threadBuilder) sessionNote(phase, detail string) {
	if b.reopen == nil {
		return
	}
	var saved time.Time
	if phase == domain.PhaseSessionResume {
		saved, _ = time.Parse(time.RFC3339, detail)
	}
	s := b.reopen.at
	s.tn.entries[s.i].item.Note = reopenedNote(b.reopen.by, agentOr(b.task.Harness, "The agent"), saved)
}
