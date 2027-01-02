package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

func (g *personRig) toolRow(t *testing.T, d domain.ToolData) int64 {
	t.Helper()
	data, _ := json.Marshal(d)
	if _, err := g.svc.RecordTranscript(context.Background(), "11", []domain.TranscriptRow{{Kind: domain.KindTool, Data: data}}); err != nil {
		t.Fatal(err)
	}
	return lastSeqOf(g, "11")
}

func TestTaskReadShowsAToolCallOnceAndOnlyTheNewestOfARunOfSetupRows(t *testing.T) {
	g := newPersonRig()
	g.preload(t, "11", shopWeb, "github.com/mia")
	call := domain.ToolData{ID: "t1", Name: "Bash", Title: "make test", Status: domain.ToolInProgress, Started: epoch}
	began := g.toolRow(t, call)
	g.note(t, "11", domain.NoteText(domain.PhaseSetupRunning, "make setup\none"))
	g.note(t, "11", domain.NoteText(domain.PhaseSetupRunning, "make setup\none\ntwo"))
	call.Status, call.Ended = domain.ToolCompleted, epoch.Add(83*time.Second)
	ended := g.toolRow(t, call)
	g.note(t, "11", domain.NoteText(domain.PhaseSetupRunning, "make setup\nthree"))
	g.note(t, "11", domain.NoteText(domain.PhaseSetup, "make setup\nfour"))
	g.note(t, "11", domain.NoteText(domain.PhaseSetupRunning, "make again"))
	srv := g.toolPortal(t, nil)
	read := func(args map[string]any) string {
		args["task"] = "11"
		text, isErr := asPerson(t, srv, "mia.session", "task_read", args)
		if isErr {
			t.Fatalf("%v: %q", args, text)
		}
		return text
	}
	all := read(map[string]any{})
	textHas(t, "all rows", all, "row "+itoa(ended)+"\ttool\tBash completed after 1m23s\n> make test\n", "> three\n", "> four\n", "make again\n", "last row: "+itoa(lastSeqOf(g, "11"))+"\n")
	textLacks(t, "all rows", all, "in_progress", "> one\n", "> two\n")
	if n := strings.Count(all, "setup running"); n != 2 {
		t.Errorf("%d setup running rows, want the newest of each of 2 runs: %q", n, all)
	}
	textHas(t, "after the call began", read(map[string]any{"after": began, "limit": 1}), "Bash completed", "read again with after="+itoa(ended)+"\n")
	textLacks(t, "after the call ended", read(map[string]any{"after": ended}), "Bash")
	textHas(t, "a row a list leaves out", read(map[string]any{"row": began}), "Bash in_progress")
}
