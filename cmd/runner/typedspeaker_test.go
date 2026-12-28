package main

import (
	"encoding/json"
	"testing"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/wire"
)

// logTells has the log's next read tell a person's line of text under the log's own id, then the agent's reply.
func logTells(log *batches, text, uuid string) {
	log.mu.Lock()
	log.list = append(log.list, []domain.TranscriptRow{
		row(domain.KindMessage, domain.MessageData{Role: domain.RolePerson, Text: text, Source: domain.SourceTranscript, ID: uuid}),
		row(domain.KindMessage, domain.MessageData{Role: domain.RoleAgent, Text: "On it.", Source: domain.SourceTranscript, ID: uuid + "-reply"}),
	})
	log.mu.Unlock()
}

// copyIn has the agent take a turn whose log tells a person's line of text, and gives the row the runner told of it.
func copyIn(t *testing.T, g *rig, lines <-chan wire.TaskWatchLine, log *batches, text, uuid string) domain.MessageData {
	t.Helper()
	logTells(log, text, uuid)
	core := g.desks.core("t1")
	core.SetStatus(sessionName, "working", "")
	await(t, g.ctx, lines, "the agent working", sessionIs("t1", "working"))
	core.SetStatus(sessionName, wire.SessionDone, "")
	return told(t, g, lines, uuid)
}

// told awaits the row the runner told of the log's row uuid.
func told(t *testing.T, g *rig, lines <-chan wire.TaskWatchLine, uuid string) domain.MessageData {
	t.Helper()
	var got domain.MessageData
	await(t, g.ctx, lines, "the log's row "+uuid, func(l wire.TaskWatchLine) bool {
		if l.Part != wire.TranscriptPart || l.Transcript == nil {
			return false
		}
		for _, it := range l.Transcript.Items {
			var d domain.MessageData
			if json.Unmarshal(it.Data, &d) == nil && d.ID == uuid {
				got = d
				return true
			}
		}
		return false
	})
	return got
}

func TestTheLogsCopyOfATypedLineIsMarkedWithItsWriterOnce(t *testing.T) {
	g := newRig(t)
	log := &batches{}
	g.host.tail = log
	s, stop := g.startFake()
	defer stop()
	lines := watch(t, g.ctx, s)
	m := startMsg("t1", 1, 1)
	m.Harness = "claude"
	if err := call(g.ctx, s, wire.KindTaskStart, m, nil); err != nil {
		t.Fatal(err)
	}
	await(t, g.ctx, lines, "the session live", sessionIs("t1", "live"))
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: domain.SlotBackLine, ID: "slot-1", By: string(domain.TypistMoor)}, nil); err != nil {
		t.Fatal(err)
	}
	if got := copyIn(t, g, lines, log, domain.SlotBackLine, "u1"); got.Typed == nil || *got.Typed != (domain.Typed{ID: "slot-1", By: domain.TypistMoor}) {
		t.Fatalf("moor's line came back marked %+v, want slot-1 by moor", got.Typed)
	}
	if got := copyIn(t, g, lines, log, domain.SlotBackLine, "u2"); got.Typed != nil {
		t.Fatalf("the same words a person typed in the terminal after came back marked %+v", got.Typed)
	}
	core := g.desks.core("t1")
	core.SetStatus(sessionName, wire.SessionBlocked, "dialog open")
	await(t, g.ctx, lines, "the agent blocked", sessionIs("t1", wire.SessionBlocked))
	var held wire.TermSendReply
	if err := call(g.ctx, s, wire.KindTermSend, wire.TermSend{Task: "t1", Text: "review your result", ID: "line-b", By: string(domain.TypistPerson)}, &held); err != nil || !held.Held {
		t.Fatalf("a person's line for a blocked agent: %+v %v", held, err)
	}
	logTells(log, "review your result", "u3")
	core.SetStatus(sessionName, wire.SessionIdle, "")
	if got := told(t, g, lines, "u3"); got.Typed == nil || *got.Typed != (domain.Typed{ID: "line-b", By: domain.TypistPerson}) {
		t.Fatalf("a person's held line came back marked %+v, want line-b by person", got.Typed)
	}
}
